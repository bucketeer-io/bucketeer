// Copyright 2026 The Bucketeer Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package processor

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachemock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	ecdwh "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	ecdwhmock "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database/mock"
	ftdomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	ftstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	holdoutmock "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mock"
	redismock "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/goalretry"
	dwhstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/storage/dwhstorage/mock"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	epproto "github.com/bucketeer-io/bucketeer/v2/proto/eventpersisterdwh"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const (
	holdoutGoalID = "goal-1"
	// holdoutGoalAt is when the goal events of these tests are issued, and
	// holdoutExposedAt when their users were evaluated before that.
	holdoutGoalAt    = exposureDayStart + 100
	holdoutExposedAt = exposureDayStart + 50
	holdoutGoalEvent = "evt"
)

var holdoutGoalRetryKey = goalretry.NewKey(exposureEnvID, holdoutGoalEvent).String()

// The experiments of the evaluation tests, with a goal.
func goalFlagExperiment() *exproto.Experiment {
	e := exposureFlagExperiment()
	e.GoalIds = []string{holdoutGoalID}
	return e
}

func goalMeasurementExperiment() *exproto.Experiment {
	e := exposureMeasurementExperiment()
	e.GoalIds = []string{holdoutGoalID}
	e.CreatedAt = exposureGroupStartAt
	return e
}

func goalAnalysisExperiment() *exproto.Experiment {
	e := exposureAnalysisExperiment()
	e.GoalIds = []string{holdoutGoalID}
	e.CreatedAt = exposureAnalysisStartAt
	return e
}

// otherGoalMeasurementExperiment is the internal experiment of a group that
// measures another goal, so the goal events of these tests match the
// experiment of the flag only.
func otherGoalMeasurementExperiment() *exproto.Experiment {
	e := goalMeasurementExperiment()
	e.GoalIds = []string{"goal-other"}
	return e
}

// groupWithoutGoals is the serving snapshot of a group that has no goals: it
// has no internal experiment. It was last changed when it started.
func groupWithoutGoals(group *ftproto.HoldoutGroup) *ftproto.HoldoutGroup {
	group.ExperimentId = ""
	group.AnalysisExperimentId = ""
	group.UpdatedAt = exposureGroupStartAt
	return group
}

func holdoutGoal(userID string, timestamp int64) *eventproto.GoalEvent {
	return &eventproto.GoalEvent{
		GoalId:    holdoutGoalID,
		UserId:    userID,
		User:      &userproto.User{Id: userID, Data: map[string]string{"plan": "pro"}},
		Timestamp: timestamp,
		Tag:       "server",
		SourceId:  eventproto.SourceId_GO_SERVER,
		Value:     2,
	}
}

type userEvaluationQuery struct {
	userID         string
	featureID      string
	featureVersion int32
	startAt        int64
	stopAt         int64
	asOf           int64
}

// fakeUserEvaluations is the evaluation_event table as the linker reads it:
// the latest row of a user under a feature ID, at or before asOf.
type fakeUserEvaluations struct {
	mu      sync.Mutex
	rows    map[string][]*ecdwh.UserEvaluation
	errs    map[string]error
	queries []userEvaluationQuery
}

func (f *fakeUserEvaluations) key(featureID, userID string) string {
	return featureID + "/" + userID
}

// add stores a row of the user under the feature ID.
func (f *fakeUserEvaluations) add(featureID string, version int32, userID, variationID string, timestamp int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := f.key(featureID, userID)
	f.rows[key] = append(f.rows[key], &ecdwh.UserEvaluation{
		UserID:         userID,
		FeatureID:      featureID,
		FeatureVersion: version,
		VariationID:    variationID,
		Reason:         "DEFAULT",
		Timestamp:      timestamp,
	})
}

// addFlag stores the evaluation of the user for the flag experiment.
func (f *fakeUserEvaluations) addFlag(userID string) {
	f.add(exposureFlagID, exposureFlagVersion, userID, "variation-served", holdoutExposedAt)
}

// addExposure stores the row derived for the user under the group ID.
func (f *fakeUserEvaluations) addExposure(userID, variationID string) {
	f.add(exposureGroupID, holdoutdomain.InternalExperimentFeatureVersion, userID, variationID, holdoutExposedAt)
}

func (f *fakeUserEvaluations) queried(featureID string) []userEvaluationQuery {
	f.mu.Lock()
	defer f.mu.Unlock()
	var queries []userEvaluationQuery
	for _, q := range f.queries {
		if q.featureID == featureID {
			queries = append(queries, q)
		}
	}
	return queries
}

func (f *fakeUserEvaluations) attach(storage *ecdwhmock.MockEventStorage) {
	storage.EXPECT().QueryUserEvaluation(
		gomock.Any(), exposureEnvID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
	).DoAndReturn(
		func(
			_ context.Context,
			_, userID, featureID string,
			featureVersion int32,
			startAt, stopAt, asOf time.Time,
		) (*ecdwh.UserEvaluation, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.queries = append(f.queries, userEvaluationQuery{
				userID:         userID,
				featureID:      featureID,
				featureVersion: featureVersion,
				startAt:        startAt.Unix(),
				stopAt:         stopAt.Unix(),
				asOf:           asOf.Unix(),
			})
			if err, ok := f.errs[featureID]; ok {
				return nil, err
			}
			var latest *ecdwh.UserEvaluation
			for _, row := range f.rows[f.key(featureID, userID)] {
				if row.FeatureVersion != featureVersion || row.Timestamp > asOf.Unix() {
					continue
				}
				if latest == nil || row.Timestamp > latest.Timestamp {
					latest = row
				}
			}
			if latest == nil {
				return nil, ecdwh.ErrMySQLNoResultsFound
			}
			return latest, nil
		},
	).AnyTimes()
}

type goalWriterHarness struct {
	t                   *testing.T
	writer              *goalEvtWriter
	experimentsCache    *cachemock.MockExperimentsCache
	measuredGroupsCache *cachemock.MockHoldoutMeasuredGroupsCache
	servingCache        *cachemock.MockHoldoutGroupCache
	holdoutStorage      *holdoutmock.MockHoldoutStorage
	segmentUsers        *ftstoragemock.MockSegmentUserStorage
	redis               *redismock.MockClient
	dwh                 *dwhstoragemock.MockGoalEventWriter
	evaluations         *fakeUserEvaluations
	// appended are the rows of every AppendRows call, in call order.
	appended [][]*epproto.GoalEvent
	// stored are the retry messages written to Redis, and deleted the keys
	// deleted from it, in call order.
	stored  []*retryMessage
	deleted []string
}

// newGoalWriterHarness builds the writer on mocks. Nothing is expected of
// the measured groups cache, the serving group cache, the holdout storage,
// the segment user storage or Redis: a test that does not set an expectation
// on one of them fails when the writer calls it.
func newGoalWriterHarness(t *testing.T) *goalWriterHarness {
	t.Helper()
	controller := gomock.NewController(t)
	h := &goalWriterHarness{
		t:                   t,
		experimentsCache:    cachemock.NewMockExperimentsCache(controller),
		measuredGroupsCache: cachemock.NewMockHoldoutMeasuredGroupsCache(controller),
		servingCache:        cachemock.NewMockHoldoutGroupCache(controller),
		holdoutStorage:      holdoutmock.NewMockHoldoutStorage(controller),
		segmentUsers:        ftstoragemock.NewMockSegmentUserStorage(controller),
		redis:               redismock.NewMockClient(controller),
		dwh:                 dwhstoragemock.NewMockGoalEventWriter(controller),
		evaluations: &fakeUserEvaluations{
			rows: map[string][]*ecdwh.UserEvaluation{},
			errs: map[string]error{},
		},
	}
	eventStorage := ecdwhmock.NewMockEventStorage(controller)
	h.evaluations.attach(eventStorage)
	logger := zap.NewNop()
	h.writer = &goalEvtWriter{
		writer:                  h.dwh,
		eventStorage:            eventStorage,
		redisClient:             h.redis,
		cache:                   h.experimentsCache,
		holdoutGroupsReader:     newMeasuredHoldoutGroupsReader(h.holdoutStorage, h.measuredGroupsCache, logger),
		servingHoldoutCache:     h.servingCache,
		holdoutStorage:          h.holdoutStorage,
		segmentUserStorage:      h.segmentUsers,
		location:                time.UTC,
		logger:                  logger,
		maxRetryGoalEventPeriod: time.Hour,
		retryGoalEventInterval:  time.Minute,
		// The counters of each test have their own label.
		subscriberType: subscriberGoalEventDWH + ":" + t.Name(),
	}
	return h
}

// handled returns how many times the writer counted the code.
func (h *goalWriterHarness) handled(code string) float64 {
	return testutil.ToFloat64(subscriberHandledCounter.WithLabelValues(h.writer.subscriberType, code))
}

func (h *goalWriterHarness) withExperiments(experiments ...*exproto.Experiment) *goalWriterHarness {
	h.experimentsCache.EXPECT().Get(exposureEnvID).
		Return(&exproto.Experiments{Experiments: experiments}, nil).AnyTimes()
	return h
}

func (h *goalWriterHarness) withMeasuredGroups(groups ...*ftproto.HoldoutGroup) *goalWriterHarness {
	h.measuredGroupsCache.EXPECT().Get(exposureEnvID).
		Return(&ftproto.HoldoutGroups{HoldoutGroups: groups}, nil).AnyTimes()
	return h
}

func (h *goalWriterHarness) withServingGroup(group *ftproto.HoldoutGroup) *goalWriterHarness {
	h.servingCache.EXPECT().Get(exposureEnvID).Return(group, nil).AnyTimes()
	return h
}

// withAppend records the rows of every AppendRows call and answers with the
// given result.
func (h *goalWriterHarness) withAppend(fails map[string]bool, err error) *goalWriterHarness {
	h.dwh.EXPECT().AppendRows(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, rows []*epproto.GoalEvent) (map[string]bool, error) {
			h.appended = append(h.appended, rows)
			return fails, err
		},
	).AnyTimes()
	return h
}

// withRetryStore records the retry messages the writer stores and the keys
// it deletes.
func (h *goalWriterHarness) withRetryStore() *goalWriterHarness {
	h.redis.EXPECT().Eval(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, keys []string, args ...interface{}) *goredis.Cmd {
			// Only the script that stores an event has more than the member
			if len(args) == 1 {
				h.deleted = append(h.deleted, keys[1])
				return evalResult(nil)
			}
			var msg retryMessage
			require.NoError(h.t, json.Unmarshal(storedRetryData(h.t, args), &msg))
			require.Equal(h.t, goalretry.NewKey(exposureEnvID, msg.ID).String(), keys[1])
			h.stored = append(h.stored, &msg)
			return evalResult(nil)
		},
	).AnyTimes()
	return h
}

func (h *goalWriterHarness) write(events eventDWHMap) map[string]bool {
	return h.writer.Write(context.Background(), environmentEventDWHMap{exposureEnvID: events})
}

// retryMessage is a message of holdoutGoalEvent that has been tried once.
func (h *goalWriterHarness) retryMessage(event *eventproto.GoalEvent, pendingLinks ...string) *retryMessage {
	now := time.Now().Unix()
	return &retryMessage{
		GoalEvent:     event,
		EnvironmentID: exposureEnvID,
		RetryCount:    1,
		ID:            holdoutGoalEvent,
		FirstRetryAt:  now - 60,
		RetryAt:       now - 30,
		PendingLinks:  pendingLinks,
	}
}

func (h *goalWriterHarness) retry(msg *retryMessage) {
	h.writer.handleMessage(context.Background(), msg, goalretry.NewKey(exposureEnvID, holdoutGoalEvent))
}

// rows returns the feature ID of every appended row by row ID. It fails when
// a row ID is appended twice.
func (h *goalWriterHarness) rows() map[string]*epproto.GoalEvent {
	h.t.Helper()
	rows := make(map[string]*epproto.GoalEvent)
	for _, call := range h.appended {
		for _, row := range call {
			_, duplicated := rows[row.Id]
			require.False(h.t, duplicated, "row ID %s appended twice", row.Id)
			rows[row.Id] = row
		}
	}
	return rows
}

// pendingByEvent returns the pending links of the stored retry messages by
// event ID.
func (h *goalWriterHarness) pendingByEvent() map[string][]string {
	pending := make(map[string][]string)
	for _, msg := range h.stored {
		pending[msg.ID] = msg.PendingLinks
	}
	return pending
}

// A group without goals has no internal experiment, so the environment's
// experiments list has none of kind HOLDOUT. The harness expects no call of
// the measured groups cache, the holdout storage, the segment user storage
// and Redis unless the test allows it, so each subtest states everything a
// goal event costs.
func TestGoalEvtWriterGroupWithoutGoals(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)

	t.Run("a goal event that is linked reads nothing of the holdout group", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalFlagExperiment()).withAppend(nil, nil)
		for _, userID := range []string{users.heldOut, users.comparison, users.outside} {
			h.evaluations.addFlag(userID)
		}
		fails := h.write(eventDWHMap{
			"held-out":   holdoutGoal(users.heldOut, holdoutGoalAt),
			"comparison": holdoutGoal(users.comparison, holdoutGoalAt),
			"outside":    holdoutGoal(users.outside, holdoutGoalAt),
		})
		assert.Empty(t, fails)
		// One lookup per event, as without a group, and the only rows are
		// the ones of the flag experiment.
		assert.Len(t, h.evaluations.queries, 3)
		assert.Len(t, h.evaluations.queried(exposureFlagID), 3)
		rows := h.rows()
		require.Len(t, rows, 3)
		for _, id := range []string{"held-out", "comparison", "outside"} {
			require.Contains(t, rows, id)
			assert.Equal(t, exposureFlagID, rows[id].FeatureId)
			assert.Equal(t, exposureFlagVersion, rows[id].FeatureVersion)
		}
	})

	t.Run("a goal event that matches no experiment reads nothing", func(t *testing.T) {
		t.Parallel()
		other := goalFlagExperiment()
		other.GoalIds = []string{"goal-other"}
		h := newGoalWriterHarness(t).withExperiments(other).withAppend(nil, nil)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.heldOut, holdoutGoalAt)})
		assert.Empty(t, fails)
		assert.Empty(t, h.evaluations.queries)
		assert.Empty(t, h.rows())
	})

	t.Run("an environment without experiments reads nothing", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments().withAppend(nil, nil)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.heldOut, holdoutGoalAt)})
		assert.Empty(t, fails)
		assert.Empty(t, h.evaluations.queries)
		assert.Empty(t, h.rows())
	})

	t.Run("goal events without an evaluation read the serving group once for the batch", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalFlagExperiment()).withAppend(nil, nil).withRetryStore()
		h.servingCache.EXPECT().Get(exposureEnvID).
			Return(groupWithoutGoals(exposureHashGroup()), nil).Times(1)
		fails := h.write(eventDWHMap{
			"held-out":   holdoutGoal(users.heldOut, holdoutGoalAt),
			"comparison": holdoutGoal(users.comparison, holdoutGoalAt),
			"outside":    holdoutGoal(users.outside, holdoutGoalAt),
		})
		// The held-out user has no evaluation to wait for: the event is
		// acknowledged without a retry message. The other two are retried
		// as without a group.
		assert.Equal(t, map[string]bool{"comparison": false, "outside": false}, fails)
		assert.Equal(t, map[string][]string{
			"comparison": {"exp-flag"},
			"outside":    {"exp-flag"},
		}, h.pendingByEvent())
		assert.Empty(t, h.deleted)
		assert.Len(t, h.evaluations.queries, 3)
		assert.Empty(t, h.rows())
	})

	t.Run("a SEGMENT group reads the segment user once per user", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalFlagExperiment()).withAppend(nil, nil).withRetryStore()
		h.servingCache.EXPECT().Get(exposureEnvID).
			Return(groupWithoutGoals(exposureSegmentGroup()), nil).Times(1)
		h.segmentUsers.EXPECT().GetSegmentUser(
			gomock.Any(), "segment-1:member:INCLUDED", exposureEnvID,
		).Return(ftdomain.NewSegmentUser("segment-1", "member", ftproto.SegmentUser_INCLUDED, false), nil).Times(1)
		// The group is read once, for the user who is in the segment.
		h.holdoutStorage.EXPECT().GetHoldoutGroup(gomock.Any(), exposureGroupID, exposureEnvID).
			Return(&holdoutdomain.HoldoutGroup{HoldoutGroup: exposureSegmentGroup()}, nil).Times(1)
		h.segmentUsers.EXPECT().GetSegmentUser(
			gomock.Any(), "segment-1:stranger:INCLUDED", exposureEnvID,
		).Return(nil, v2fs.ErrSegmentUserNotFound).Times(1)
		fails := h.write(eventDWHMap{
			"member-1":   holdoutGoal("member", holdoutGoalAt),
			"member-2":   holdoutGoal("member", holdoutGoalAt+1),
			"stranger-1": holdoutGoal("stranger", holdoutGoalAt),
			"stranger-2": holdoutGoal("stranger", holdoutGoalAt+1),
		})
		assert.Equal(t, map[string]bool{"stranger-1": false, "stranger-2": false}, fails)
		assert.Equal(t, map[string][]string{
			"stranger-1": {"exp-flag"},
			"stranger-2": {"exp-flag"},
		}, h.pendingByEvent())
		assert.Empty(t, h.rows())
	})
}

func TestGoalEvtWriterLinksHoldoutGroup(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)

	t.Run("the users of the two variations are linked and a user of neither is left out", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).withAppend(nil, nil)
		// One read of the measured groups for the batch.
		h.measuredGroupsCache.EXPECT().Get(exposureEnvID).
			Return(&ftproto.HoldoutGroups{HoldoutGroups: []*ftproto.HoldoutGroup{exposureHashGroup()}}, nil).
			Times(1)
		h.evaluations.addExposure(users.heldOut, holdoutdomain.InHoldoutVariationID)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{
			"held-out":   holdoutGoal(users.heldOut, holdoutGoalAt),
			"comparison": holdoutGoal(users.comparison, holdoutGoalAt),
			"outside":    holdoutGoal(users.outside, holdoutGoalAt),
		})
		// The user of neither variation is acknowledged: no lookup, no row
		// and, with no expectation on Redis, no retry message.
		assert.Empty(t, fails)
		queries := h.evaluations.queries
		sort.Slice(queries, func(i, j int) bool { return queries[i].userID < queries[j].userID })
		expected := []userEvaluationQuery{
			{
				userID:         users.heldOut,
				featureID:      exposureGroupID,
				featureVersion: holdoutdomain.InternalExperimentFeatureVersion,
				startAt:        exposureGroupStartAt,
				stopAt:         exposureGroupStopAt,
				asOf:           holdoutGoalAt,
			},
			{
				userID:         users.comparison,
				featureID:      exposureGroupID,
				featureVersion: holdoutdomain.InternalExperimentFeatureVersion,
				startAt:        exposureGroupStartAt,
				stopAt:         exposureGroupStopAt,
				asOf:           holdoutGoalAt,
			},
		}
		sort.Slice(expected, func(i, j int) bool { return expected[i].userID < expected[j].userID })
		assert.Equal(t, expected, queries)

		rows := h.rows()
		require.Len(t, rows, 2)
		heldOut := rows["held-out:"+exposureGroupID]
		require.NotNil(t, heldOut)
		assert.Equal(t, &epproto.GoalEvent{
			Id:             "held-out:" + exposureGroupID,
			GoalId:         holdoutGoalID,
			Value:          2,
			UserData:       `{"plan":"pro"}`,
			UserId:         users.heldOut,
			Tag:            "server",
			SourceId:       eventproto.SourceId_GO_SERVER.String(),
			EnvironmentId:  exposureEnvID,
			Timestamp:      time.Unix(holdoutGoalAt, 0).UnixMicro(),
			FeatureId:      exposureGroupID,
			FeatureVersion: holdoutdomain.InternalExperimentFeatureVersion,
			VariationId:    holdoutdomain.InHoldoutVariationID,
			Reason:         "DEFAULT",
		}, heldOut)
		comparison := rows["comparison:"+exposureGroupID]
		require.NotNil(t, comparison)
		assert.Equal(t, exposureGroupID, comparison.FeatureId)
		assert.Equal(t, holdoutdomain.NotInHoldoutVariationID, comparison.VariationId)
	})

	t.Run("a user of a variation without a row yet is retried", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil).withRetryStore()
		fails := h.write(eventDWHMap{
			"held-out":   holdoutGoal(users.heldOut, holdoutGoalAt),
			"comparison": holdoutGoal(users.comparison, holdoutGoalAt),
		})
		assert.Equal(t, map[string]bool{"held-out": false, "comparison": false}, fails)
		assert.Equal(t, map[string][]string{
			"held-out":   {exposureGroupID},
			"comparison": {exposureGroupID},
		}, h.pendingByEvent())
		assert.Empty(t, h.rows())
	})

	t.Run("every user of a SEGMENT group is looked up", func(t *testing.T) {
		t.Parallel()
		// No expectation on the segment user storage or the holdout storage:
		// the variation of a user is in the row, not in the segment.
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).
			withMeasuredGroups(exposureSegmentGroup()).withAppend(nil, nil).withRetryStore()
		h.evaluations.addExposure("member", holdoutdomain.InHoldoutVariationID)
		h.evaluations.addExposure("stranger", holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{
			"member":      holdoutGoal("member", holdoutGoalAt),
			"stranger":    holdoutGoal("stranger", holdoutGoalAt),
			"not-exposed": holdoutGoal("not-exposed", holdoutGoalAt),
		})
		assert.Equal(t, map[string]bool{"not-exposed": false}, fails)
		assert.Equal(t, map[string][]string{"not-exposed": {exposureGroupID}}, h.pendingByEvent())
		rows := h.rows()
		require.Len(t, rows, 2)
		assert.Equal(t, holdoutdomain.InHoldoutVariationID, rows["member:"+exposureGroupID].VariationId)
		assert.Equal(t, holdoutdomain.NotInHoldoutVariationID, rows["stranger:"+exposureGroupID].VariationId)
	})

	t.Run("a goal event without a user ID is left out", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).withAppend(nil, nil)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal("", holdoutGoalAt)})
		assert.Empty(t, fails)
		assert.Empty(t, h.evaluations.queries)
		assert.Empty(t, h.rows())
	})

	t.Run("when the measured groups cannot be read the row is looked up", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).
			withAppend(nil, nil).withRetryStore()
		h.measuredGroupsCache.EXPECT().Get(exposureEnvID).Return(nil, errors.New("redis is down")).Times(1)
		h.holdoutStorage.EXPECT().ListMeasuredGroups(gomock.Any(), exposureEnvID, gomock.Any()).
			Return(nil, errors.New("mysql is down")).Times(1)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{
			"comparison": holdoutGoal(users.comparison, holdoutGoalAt),
			"outside":    holdoutGoal(users.outside, holdoutGoalAt),
		})
		// The goal events are not failed. The user of neither variation
		// cannot be told from one whose row is not written yet, so the event
		// is retried; the retry leaves it out once the groups can be read.
		assert.Equal(t, map[string]bool{"outside": false}, fails)
		assert.Equal(t, map[string][]string{"outside": {exposureGroupID}}, h.pendingByEvent())
		assert.Len(t, h.rows(), 1)
	})

	t.Run("the two internal experiments of a group give one lookup and one row", func(t *testing.T) {
		t.Parallel()
		// The goal event is in the window of both experiments.
		goalAt := exposureAnalysisStartAt + 100
		h := newGoalWriterHarness(t).
			withExperiments(goalAnalysisExperiment(), goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroupInAnalysis()).withAppend(nil, nil)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, goalAt)})
		assert.Empty(t, fails)
		assert.Equal(t, []userEvaluationQuery{{
			userID:         users.comparison,
			featureID:      exposureGroupID,
			featureVersion: holdoutdomain.InternalExperimentFeatureVersion,
			startAt:        exposureGroupStartAt,
			stopAt:         exposureGroupStopAt,
			asOf:           goalAt,
		}}, h.evaluations.queries)
		require.Len(t, h.appended, 1)
		require.Len(t, h.appended[0], 1)
		assert.Equal(t, holdoutGoalEvent+":"+exposureGroupID, h.appended[0][0].Id)
	})

	t.Run("a goal event before the analysis period is looked up in the first experiment only", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).
			withExperiments(goalAnalysisExperiment(), goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroupInAnalysis()).withAppend(nil, nil)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)})
		assert.Empty(t, fails)
		require.Len(t, h.evaluations.queries, 1)
		assert.Equal(t, exposureGroupStartAt, h.evaluations.queries[0].startAt)
		assert.Len(t, h.rows(), 1)
	})

	t.Run("a goal event issued before the row of the user is retried", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil).withRetryStore()
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutExposedAt-1)})
		assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, fails)
		assert.Empty(t, h.rows())
		assert.Equal(t, map[string][]string{holdoutGoalEvent: {exposureGroupID}}, h.pendingByEvent())
	})

	t.Run("a later exposure does not discard a goal issued after the earlier one", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		h.evaluations.add(
			exposureGroupID,
			holdoutdomain.InternalExperimentFeatureVersion,
			users.comparison,
			holdoutdomain.NotInHoldoutVariationID,
			holdoutGoalAt+50,
		)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)})
		assert.Empty(t, fails)
		require.Len(t, h.rows(), 1)
	})

	t.Run("a goal event in the last second of the internal experiment is linked", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, exposureGroupStopAt-1)})
		assert.Empty(t, fails)
		assert.Len(t, h.rows(), 1)
	})

	// The group does not serve at its stop_at and no row is derived for an
	// evaluation at that time, so the internal experiment ends before it.
	t.Run("a goal event at the stop of the internal experiment is not linked", func(t *testing.T) {
		t.Parallel()
		// No expectation on the measured groups or Redis: nothing is read
		// and nothing is stored.
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).withAppend(nil, nil)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, exposureGroupStopAt)})
		assert.Empty(t, fails)
		assert.Empty(t, h.evaluations.queries)
		assert.Empty(t, h.rows())
	})

	t.Run("a stored goal event at the stop of the internal experiment is dropped", func(t *testing.T) {
		t.Parallel()
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment()).withRetryStore()
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		h.retry(h.retryMessage(holdoutGoal(users.comparison, exposureGroupStopAt), exposureGroupID))
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
		assert.Empty(t, h.evaluations.queries)
	})
}

// An experiment of a flag and the internal experiment of a group have the
// same goal. Each is linked on its own.
func TestGoalEvtWriterLinksFlagExperimentAndHoldoutGroup(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	groupRowID := holdoutGoalEvent + ":" + exposureGroupID
	orders := map[string][]*exproto.Experiment{
		"internal experiment first": {goalMeasurementExperiment(), goalFlagExperiment()},
		"flag experiment first":     {goalFlagExperiment(), goalMeasurementExperiment()},
	}
	for name, experiments := range orders {
		newHarness := func(t *testing.T) *goalWriterHarness {
			return newGoalWriterHarness(t).withExperiments(experiments...).
				withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil)
		}

		t.Run("both are linked: "+name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.evaluations.addFlag(users.comparison)
			h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)})
			assert.Empty(t, fails)
			rows := h.rows()
			require.Len(t, rows, 2)
			require.Contains(t, rows, holdoutGoalEvent)
			assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
			assert.Equal(t, exposureFlagVersion, rows[holdoutGoalEvent].FeatureVersion)
			assert.Equal(t, "variation-served", rows[holdoutGoalEvent].VariationId)
			require.Contains(t, rows, groupRowID)
			assert.Equal(t, exposureGroupID, rows[groupRowID].FeatureId)
			assert.Equal(t, holdoutdomain.NotInHoldoutVariationID, rows[groupRowID].VariationId)
		})

		t.Run("the flag is linked and the group is retried: "+name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t).withRetryStore()
			h.evaluations.addFlag(users.comparison)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)})
			// The row of the flag is written now, and the event is stored
			// for the group only.
			assert.Empty(t, fails)
			rows := h.rows()
			require.Len(t, rows, 1)
			assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
			assert.Equal(t, map[string][]string{holdoutGoalEvent: {exposureGroupID}}, h.pendingByEvent())
		})

		t.Run("the group is linked and the flag is retried: "+name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t).withRetryStore()
			h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)})
			assert.Empty(t, fails)
			rows := h.rows()
			require.Len(t, rows, 1)
			assert.Equal(t, exposureGroupID, rows[groupRowID].FeatureId)
			assert.Equal(t, map[string][]string{holdoutGoalEvent: {"exp-flag"}}, h.pendingByEvent())
		})

		// The two experiments stop at the same time. The experiment of the
		// flag includes that time and the internal experiment does not.
		t.Run("at the stop of both, the flag is linked and the group is not: "+name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.evaluations.addFlag(users.comparison)
			h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, exposureGroupStopAt)})
			assert.Empty(t, fails)
			rows := h.rows()
			require.Len(t, rows, 1)
			assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
			assert.Empty(t, h.evaluations.queried(exposureGroupID))
		})

		t.Run("neither has an evaluation yet: "+name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t).withRetryStore()
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)})
			assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, fails)
			assert.Empty(t, h.rows())
			require.Len(t, h.stored, 1)
			assert.ElementsMatch(t, []string{"exp-flag", exposureGroupID}, h.stored[0].PendingLinks)
		})

		t.Run("a held-out user is linked to the group and not retried for the flag: "+name, func(t *testing.T) {
			t.Parallel()
			// No expectation on Redis: nothing is stored.
			h := newHarness(t)
			h.evaluations.addExposure(users.heldOut, holdoutdomain.InHoldoutVariationID)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.heldOut, holdoutGoalAt)})
			assert.Empty(t, fails)
			rows := h.rows()
			require.Len(t, rows, 1)
			assert.Equal(t, holdoutdomain.InHoldoutVariationID, rows[groupRowID].VariationId)
		})

		t.Run("a user of neither variation is linked to the flag only: "+name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.evaluations.addFlag(users.outside)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.outside, holdoutGoalAt)})
			assert.Empty(t, fails)
			rows := h.rows()
			require.Len(t, rows, 1)
			assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
			assert.Empty(t, h.evaluations.queried(exposureGroupID))
		})

		t.Run("an evaluation that cannot be read redelivers the event and writes nothing: "+name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			h.evaluations.addFlag(users.comparison)
			h.evaluations.errs[exposureGroupID] = errors.New("the data warehouse is down")
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)})
			assert.Equal(t, map[string]bool{holdoutGoalEvent: true}, fails)
			assert.Empty(t, h.rows())
		})
	}
}

// heldOutCase is a goal event that has no evaluation for the experiment of
// the flag. retried tells whether the event keeps its retry.
type heldOutCase struct {
	name string
	// experiments replaces the experiments list of the test when it is set.
	experiments []*exproto.Experiment
	setup       func(h *goalWriterHarness)
	userID      string
	timestamp   int64
	retried     bool
}

// runHeldOutCases runs every case as an event that was just received and as
// a stored event that the retry processor tries again.
func runHeldOutCases(t *testing.T, experiments []*exproto.Experiment, cases []heldOutCase) {
	t.Helper()
	for _, c := range cases {
		timestamp := c.timestamp
		if timestamp == 0 {
			timestamp = holdoutGoalAt
		}
		experiments := experiments
		if c.experiments != nil {
			experiments = c.experiments
		}
		t.Run("received: "+c.name, func(t *testing.T) {
			t.Parallel()
			h := newGoalWriterHarness(t).withExperiments(experiments...).withAppend(nil, nil).withRetryStore()
			c.setup(h)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(c.userID, timestamp)})
			assert.Empty(t, h.rows())
			assert.Empty(t, h.deleted)
			if !c.retried {
				// Acknowledged without a retry message.
				assert.Empty(t, fails)
				assert.Empty(t, h.stored)
				return
			}
			assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, fails)
			require.Len(t, h.stored, 1)
			assert.Equal(t, 0, h.stored[0].RetryCount)
			assert.Equal(t, []string{"exp-flag"}, h.stored[0].PendingLinks)
		})
		t.Run("retried: "+c.name, func(t *testing.T) {
			t.Parallel()
			h := newGoalWriterHarness(t).withExperiments(experiments...).withRetryStore()
			c.setup(h)
			h.retry(h.retryMessage(holdoutGoal(c.userID, timestamp), "exp-flag"))
			if !c.retried {
				// The retry key is deleted.
				assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
				assert.Empty(t, h.stored)
				return
			}
			assert.Empty(t, h.deleted)
			require.Len(t, h.stored, 1)
			assert.Equal(t, 2, h.stored[0].RetryCount)
			assert.Equal(t, []string{"exp-flag"}, h.stored[0].PendingLinks)
		})
	}
}

// The group has goals, so it is in the measured groups. The serving group
// cache is not read: the harness expects no call of it.
func TestGoalEvtWriterUserHeldOutOfFlagByMeasuredGroup(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	experiments := []*exproto.Experiment{goalFlagExperiment(), otherGoalMeasurementExperiment()}
	measured := func(change func(group *ftproto.HoldoutGroup)) func(h *goalWriterHarness) {
		return func(h *goalWriterHarness) {
			group := exposureHashGroup()
			change(group)
			h.withMeasuredGroups(group)
		}
	}
	segment := func(change func(h *goalWriterHarness, group *ftproto.HoldoutGroup)) func(h *goalWriterHarness) {
		return func(h *goalWriterHarness) {
			group := exposureSegmentGroup()
			change(h, group)
			h.withMeasuredGroups(group)
		}
	}
	stopped := func(group *ftproto.HoldoutGroup) {
		group.Status = ftproto.HoldoutGroup_STOPPED
		group.StoppedAt = exposureGroupStopAt
	}
	// inSegment makes the segment of the group have the user "member".
	inSegment := func(h *goalWriterHarness) {
		h.segmentUsers.EXPECT().GetSegmentUser(gomock.Any(), "segment-1:member:INCLUDED", exposureEnvID).
			Return(ftdomain.NewSegmentUser("segment-1", "member", ftproto.SegmentUser_INCLUDED, false), nil)
	}
	stoppedSegmentGroup := func() *holdoutdomain.HoldoutGroup {
		group := exposureSegmentGroup()
		stopped(group)
		return &holdoutdomain.HoldoutGroup{HoldoutGroup: group}
	}
	runHeldOutCases(t, experiments, []heldOutCase{
		{
			name:    "the group served, the flag was a target and the user was held out",
			setup:   measured(func(*ftproto.HoldoutGroup) {}),
			userID:  users.heldOut,
			retried: false,
		},
		{
			name:    "the user was in the comparison range",
			setup:   measured(func(*ftproto.HoldoutGroup) {}),
			userID:  users.comparison,
			retried: true,
		},
		{
			name:    "the user was in neither range",
			setup:   measured(func(*ftproto.HoldoutGroup) {}),
			userID:  users.outside,
			retried: true,
		},
		{
			name: "the flag was not a target of the group",
			setup: measured(func(group *ftproto.HoldoutGroup) {
				group.Features[0].FeatureId = "flag-other"
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the flag became a target after the goal event",
			setup: measured(func(group *ftproto.HoldoutGroup) {
				group.Features[0].AddedAt = holdoutGoalAt + 1
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the flag was removed from the targets before the goal event",
			setup: measured(func(group *ftproto.HoldoutGroup) {
				group.Features[0].RemovedAt = holdoutGoalAt
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the flag was removed from the targets after the goal event",
			setup: measured(func(group *ftproto.HoldoutGroup) {
				group.Features[0].RemovedAt = holdoutGoalAt + 1
			}),
			userID:  users.heldOut,
			retried: false,
		},
		{
			// The internal experiment was created when the group was
			// already serving, which is the earliest time the group is
			// known to have served.
			name: "the goal event is before the group is known to have served",
			experiments: func() []*exproto.Experiment {
				internal := otherGoalMeasurementExperiment()
				internal.CreatedAt = holdoutGoalAt + 1
				return []*exproto.Experiment{goalFlagExperiment(), internal}
			}(),
			setup:   measured(func(*ftproto.HoldoutGroup) {}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			// A scheduled group starts when the batch job runs, which is
			// after its start_at. The internal experiment is created then.
			// The user can have been evaluated for the experiment of the
			// flag before that, so the goal event waits for the evaluation.
			name: "the experiment of the flag started before the group is known to have served",
			experiments: func() []*exproto.Experiment {
				internal := otherGoalMeasurementExperiment()
				internal.CreatedAt = holdoutExposedAt
				return []*exproto.Experiment{goalFlagExperiment(), internal}
			}(),
			setup:   measured(func(*ftproto.HoldoutGroup) {}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the experiment of the flag started when the group is known to have served",
			experiments: func() []*exproto.Experiment {
				internal := otherGoalMeasurementExperiment()
				internal.CreatedAt = holdoutExposedAt
				flag := goalFlagExperiment()
				flag.StartAt = holdoutExposedAt
				return []*exproto.Experiment{flag, internal}
			}(),
			setup:   measured(func(*ftproto.HoldoutGroup) {}),
			userID:  users.heldOut,
			retried: false,
		},
		{
			// The user can have been evaluated for the experiment before
			// the flag became a target.
			name: "the flag became a target after the experiment of the flag started",
			setup: measured(func(group *ftproto.HoldoutGroup) {
				group.Features[0].AddedAt = holdoutExposedAt
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the flag was removed from the targets and added again before the goal event",
			setup: measured(func(group *ftproto.HoldoutGroup) {
				group.Features[0].RemovedAt = holdoutExposedAt
				group.Features = append(group.Features, &ftproto.HoldoutGroupFeature{
					Id:             "target-2",
					HoldoutGroupId: exposureGroupID,
					FeatureId:      exposureFlagID,
					AddedAt:        holdoutExposedAt + 10,
				})
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name:    "the group has stopped since, after the goal event",
			setup:   measured(stopped),
			userID:  users.heldOut,
			retried: false,
		},
		{
			name: "the group was stopped by hand before the goal event",
			setup: func(h *goalWriterHarness) {
				group := exposureHashGroup()
				group.Status = ftproto.HoldoutGroup_FORCE_STOPPED
				group.StoppedAt = holdoutGoalAt
				h.withMeasuredGroups(group)
				// No measured group is serving, so the serving group is
				// read: there is none.
				h.withServingGroup(&ftproto.HoldoutGroup{UpdatedAt: holdoutGoalAt})
			},
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the user is in the segment of a serving SEGMENT group",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				inSegment(h)
				h.holdoutStorage.EXPECT().GetHoldoutGroup(gomock.Any(), exposureGroupID, exposureEnvID).
					Return(&holdoutdomain.HoldoutGroup{HoldoutGroup: exposureSegmentGroup()}, nil)
			}),
			userID:  "member",
			retried: false,
		},
		{
			// The list says the group serves, and the group has stopped
			// since. The segment can have been changed after the stop, so
			// the user who is in it now is looked up in the snapshot.
			name: "the group stopped after it was listed and the user is in the segment and not in the snapshot",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				inSegment(h)
				h.holdoutStorage.EXPECT().GetHoldoutGroup(gomock.Any(), exposureGroupID, exposureEnvID).
					Return(stoppedSegmentGroup(), nil)
				h.holdoutStorage.EXPECT().
					IsInSegmentUserSnapshot(gomock.Any(), exposureGroupID, exposureEnvID, "member").
					Return(false, nil)
			}),
			userID:  "member",
			retried: true,
		},
		{
			name: "the group stopped after it was listed and the user is in the segment and in the snapshot",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				inSegment(h)
				h.holdoutStorage.EXPECT().GetHoldoutGroup(gomock.Any(), exposureGroupID, exposureEnvID).
					Return(stoppedSegmentGroup(), nil)
				h.holdoutStorage.EXPECT().
					IsInSegmentUserSnapshot(gomock.Any(), exposureGroupID, exposureEnvID, "member").
					Return(true, nil)
			}),
			userID:  "member",
			retried: false,
		},
		{
			name: "the user is in the segment and the group cannot be read",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				inSegment(h)
				h.holdoutStorage.EXPECT().GetHoldoutGroup(gomock.Any(), exposureGroupID, exposureEnvID).
					Return(nil, errors.New("mysql is down"))
			}),
			userID:  "member",
			retried: true,
		},
		{
			name: "the user is in the segment and the group is not found",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				inSegment(h)
				h.holdoutStorage.EXPECT().GetHoldoutGroup(gomock.Any(), exposureGroupID, exposureEnvID).
					Return(nil, v2hs.ErrHoldoutGroupNotFound)
			}),
			userID:  "member",
			retried: true,
		},
		{
			name: "the user is not in the segment of a serving SEGMENT group",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				h.segmentUsers.EXPECT().GetSegmentUser(gomock.Any(), "segment-1:stranger:INCLUDED", exposureEnvID).
					Return(nil, v2fs.ErrSegmentUserNotFound)
			}),
			userID:  "stranger",
			retried: true,
		},
		{
			name: "the segment has a user whose ID differs in case",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				h.segmentUsers.EXPECT().GetSegmentUser(gomock.Any(), "segment-1:member:INCLUDED", exposureEnvID).
					Return(ftdomain.NewSegmentUser("segment-1", "Member", ftproto.SegmentUser_INCLUDED, false), nil)
			}),
			userID:  "member",
			retried: true,
		},
		{
			name: "the segment user is deleted",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				h.segmentUsers.EXPECT().GetSegmentUser(gomock.Any(), "segment-1:member:INCLUDED", exposureEnvID).
					Return(ftdomain.NewSegmentUser("segment-1", "member", ftproto.SegmentUser_INCLUDED, true), nil)
			}),
			userID:  "member",
			retried: true,
		},
		{
			name: "the segment of a serving SEGMENT group cannot be read",
			setup: segment(func(h *goalWriterHarness, _ *ftproto.HoldoutGroup) {
				h.segmentUsers.EXPECT().GetSegmentUser(gomock.Any(), "segment-1:member:INCLUDED", exposureEnvID).
					Return(nil, errors.New("mysql is down"))
			}),
			userID:  "member",
			retried: true,
		},
		{
			// The segment can be changed after the stop, so it is not read.
			name: "the user is in the snapshot of a stopped SEGMENT group",
			setup: segment(func(h *goalWriterHarness, group *ftproto.HoldoutGroup) {
				stopped(group)
				h.holdoutStorage.EXPECT().
					IsInSegmentUserSnapshot(gomock.Any(), exposureGroupID, exposureEnvID, "member").
					Return(true, nil)
			}),
			userID:  "member",
			retried: false,
		},
		{
			name: "the snapshot of a stopped SEGMENT group does not have the user, or has no rows",
			setup: segment(func(h *goalWriterHarness, group *ftproto.HoldoutGroup) {
				stopped(group)
				h.holdoutStorage.EXPECT().
					IsInSegmentUserSnapshot(gomock.Any(), exposureGroupID, exposureEnvID, "member").
					Return(false, nil)
			}),
			userID:  "member",
			retried: true,
		},
		{
			name: "the snapshot of a stopped SEGMENT group cannot be read",
			setup: segment(func(h *goalWriterHarness, group *ftproto.HoldoutGroup) {
				stopped(group)
				h.holdoutStorage.EXPECT().
					IsInSegmentUserSnapshot(gomock.Any(), exposureGroupID, exposureEnvID, "member").
					Return(false, errors.New("mysql is down"))
			}),
			userID:  "member",
			retried: true,
		},
	})
}

// The group has no goals, so only the serving group cache has it. The
// experiments list has no internal experiment, and the harness expects no
// read of the measured groups.
func TestGoalEvtWriterUserHeldOutOfFlagByGroupWithoutGoals(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	serving := func(change func(group *ftproto.HoldoutGroup)) func(h *goalWriterHarness) {
		return func(h *goalWriterHarness) {
			group := groupWithoutGoals(exposureHashGroup())
			change(group)
			h.withServingGroup(group)
		}
	}
	runHeldOutCases(t, []*exproto.Experiment{goalFlagExperiment()}, []heldOutCase{
		{
			name:    "the group serves, the flag is a target and the user is held out",
			setup:   serving(func(*ftproto.HoldoutGroup) {}),
			userID:  users.heldOut,
			retried: false,
		},
		{
			name:    "the user is not held out",
			setup:   serving(func(*ftproto.HoldoutGroup) {}),
			userID:  users.comparison,
			retried: true,
		},
		{
			name: "the flag is not a target of the group",
			setup: serving(func(group *ftproto.HoldoutGroup) {
				group.Features[0].FeatureId = "flag-other"
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			// The group is known as it is now only since its last change:
			// when a scheduled group began to serve is not recorded, and a
			// target removed since is not in the cache.
			name: "the goal event is before the last change of the group",
			setup: serving(func(group *ftproto.HoldoutGroup) {
				group.UpdatedAt = holdoutGoalAt + 1
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			// The group is not known before its last change, and the user
			// can have been evaluated for the experiment then.
			name: "the experiment of the flag started before the last change of the group",
			setup: serving(func(group *ftproto.HoldoutGroup) {
				group.UpdatedAt = holdoutExposedAt
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the flag became a target after the experiment of the flag started",
			setup: serving(func(group *ftproto.HoldoutGroup) {
				group.Features[0].AddedAt = holdoutExposedAt
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name:      "the goal event is at the stop of the group",
			setup:     serving(func(*ftproto.HoldoutGroup) {}),
			userID:    users.heldOut,
			timestamp: exposureGroupStopAt,
			retried:   true,
		},
		{
			name: "the group has stopped",
			setup: serving(func(group *ftproto.HoldoutGroup) {
				group.Status = ftproto.HoldoutGroup_STOPPED
			}),
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "no group serves: the cache holds the cleared snapshot",
			setup: func(h *goalWriterHarness) {
				h.withServingGroup(&ftproto.HoldoutGroup{UpdatedAt: exposureGroupStartAt})
			},
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the cache has no entry",
			setup: func(h *goalWriterHarness) {
				h.servingCache.EXPECT().Get(exposureEnvID).Return(nil, cache.ErrNotFound)
			},
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the cache cannot be read",
			setup: func(h *goalWriterHarness) {
				h.servingCache.EXPECT().Get(exposureEnvID).Return(nil, errors.New("redis is down"))
			},
			userID:  users.heldOut,
			retried: true,
		},
	})
}

// The measured groups and the serving group are two sources. The serving
// group is read only when the measured groups do not decide.
func TestGoalEvtWriterUserHeldOutOfFlagSources(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	experiments := []*exproto.Experiment{goalFlagExperiment(), otherGoalMeasurementExperiment()}
	// next is a group without goals that started after the measured group
	// stopped by hand.
	nextStartAt := holdoutGoalAt - 10
	next := func() *ftproto.HoldoutGroup {
		group := groupWithoutGoals(exposureHashGroup())
		group.Id = "hg-2"
		group.StartAt = nextStartAt
		group.UpdatedAt = nextStartAt
		group.Features[0].AddedAt = nextStartAt
		return group
	}
	// startedWithNext are the experiments when the experiment of the flag
	// started with the next group.
	startedWithNext := func() []*exproto.Experiment {
		flag := goalFlagExperiment()
		flag.StartAt = nextStartAt
		return []*exproto.Experiment{flag, otherGoalMeasurementExperiment()}
	}
	runHeldOutCases(t, experiments, []heldOutCase{
		{
			name:        "the measured group stopped before the goal event and the next group holds the user out",
			experiments: startedWithNext(),
			setup: func(h *goalWriterHarness) {
				group := exposureHashGroup()
				group.Status = ftproto.HoldoutGroup_FORCE_STOPPED
				group.StoppedAt = nextStartAt - 10
				h.withMeasuredGroups(group).withServingGroup(next())
			},
			userID:  users.heldOut,
			retried: false,
		},
		{
			// The two groups have the same hash here, so the user is in
			// the holdout range of both. Each held the user out for a part
			// of the time only, and no group served in between.
			name: "the experiment of the flag started under the measured group and the next group holds the user out",
			setup: func(h *goalWriterHarness) {
				group := exposureHashGroup()
				group.Status = ftproto.HoldoutGroup_FORCE_STOPPED
				group.StoppedAt = nextStartAt - 10
				h.withMeasuredGroups(group).withServingGroup(next())
			},
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the measured group stopped before the goal event and no group serves",
			setup: func(h *goalWriterHarness) {
				group := exposureHashGroup()
				group.Status = ftproto.HoldoutGroup_FORCE_STOPPED
				group.StoppedAt = nextStartAt - 10
				h.withMeasuredGroups(group)
				h.servingCache.EXPECT().Get(exposureEnvID).Return(nil, cache.ErrNotFound)
			},
			userID:  users.heldOut,
			retried: true,
		},
		{
			name: "the measured groups cannot be read and the serving group holds the user out",
			setup: func(h *goalWriterHarness) {
				h.measuredGroupsCache.EXPECT().Get(exposureEnvID).Return(nil, errors.New("redis is down"))
				h.holdoutStorage.EXPECT().ListMeasuredGroups(gomock.Any(), exposureEnvID, gomock.Any()).
					Return(nil, errors.New("mysql is down"))
				group := exposureHashGroup()
				group.UpdatedAt = exposureGroupStartAt
				h.withServingGroup(group)
			},
			userID:  users.heldOut,
			retried: false,
		},
	})
}

// The user was evaluated for the experiment of the flag, and the flag
// became a target of the group after that and before the goal event. The
// goal event is linked with that evaluation, whichever of the two is
// processed first.
func TestGoalEvtWriterEvaluationBeforeTheUserWasHeldOut(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	experiments := []*exproto.Experiment{goalFlagExperiment(), otherGoalMeasurementExperiment()}
	// heldOutSince is when the flag became a target, after the evaluation
	// of the user at holdoutExposedAt.
	heldOutSince := holdoutExposedAt + 10
	sources := []struct {
		name  string
		setup func(h *goalWriterHarness)
	}{
		{
			name: "measured group",
			setup: func(h *goalWriterHarness) {
				group := exposureHashGroup()
				group.Features[0].AddedAt = heldOutSince
				h.withExperiments(experiments...).withMeasuredGroups(group)
			},
		},
		{
			name: "group without goals",
			setup: func(h *goalWriterHarness) {
				group := groupWithoutGoals(exposureHashGroup())
				group.Features[0].AddedAt = heldOutSince
				group.UpdatedAt = heldOutSince
				h.withExperiments(goalFlagExperiment()).withServingGroup(group)
			},
		},
	}
	for _, s := range sources {
		t.Run(s.name+": the evaluation is written before the goal event is received", func(t *testing.T) {
			t.Parallel()
			h := newGoalWriterHarness(t).withAppend(nil, nil)
			s.setup(h)
			h.evaluations.addFlag(users.heldOut)
			fails := h.write(eventDWHMap{holdoutGoalEvent: holdoutGoal(users.heldOut, holdoutGoalAt)})
			assert.Empty(t, fails)
			rows := h.rows()
			require.Len(t, rows, 1)
			require.Contains(t, rows, holdoutGoalEvent)
			assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
		})
		t.Run(s.name+": the evaluation is written after the goal event is received", func(t *testing.T) {
			t.Parallel()
			h := newGoalWriterHarness(t).withAppend(nil, nil).withRetryStore()
			s.setup(h)
			event := holdoutGoal(users.heldOut, holdoutGoalAt)
			// Received: the event is stored for the experiment of the flag.
			fails := h.write(eventDWHMap{holdoutGoalEvent: event})
			assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, fails)
			require.Len(t, h.stored, 1)
			assert.Equal(t, []string{"exp-flag"}, h.stored[0].PendingLinks)
			// Retried without the evaluation: the event is kept.
			h.retry(h.retryMessage(event, "exp-flag"))
			assert.Empty(t, h.deleted)
			require.Len(t, h.stored, 2)
			assert.Equal(t, []string{"exp-flag"}, h.stored[1].PendingLinks)
			assert.Empty(t, h.rows())
			// Retried with the evaluation: the event is linked.
			h.evaluations.addFlag(users.heldOut)
			h.retry(h.retryMessage(event, "exp-flag"))
			assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
			require.Len(t, h.stored, 2)
			rows := h.rows()
			require.Len(t, rows, 1)
			require.Contains(t, rows, holdoutGoalEvent)
			assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
			assert.Equal(t, "variation-served", rows[holdoutGoalEvent].VariationId)
		})
	}
}

func TestGoalEvtWriterAppendFailuresOfHoldoutRows(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	groupRowID := holdoutGoalEvent + ":" + exposureGroupID
	newHarness := func(t *testing.T, fails map[string]bool, err error) *goalWriterHarness {
		h := newGoalWriterHarness(t).withExperiments(goalFlagExperiment(), goalMeasurementExperiment()).
			withMeasuredGroups(exposureHashGroup()).withAppend(fails, err)
		h.evaluations.addFlag(users.comparison)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		return h
	}
	event := func() eventDWHMap {
		return eventDWHMap{holdoutGoalEvent: holdoutGoal(users.comparison, holdoutGoalAt)}
	}

	t.Run("a row of a group that can be written again redelivers its event", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, map[string]bool{groupRowID: true}, nil)
		assert.Equal(t, map[string]bool{holdoutGoalEvent: true}, h.write(event()))
	})

	t.Run("a row of a group that cannot be written is acknowledged with its event", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, map[string]bool{groupRowID: false}, nil)
		assert.Equal(t, map[string]bool{holdoutGoalEvent: false}, h.write(event()))
	})

	t.Run("the event is redelivered when one of its two rows can be written again", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, map[string]bool{holdoutGoalEvent: false, groupRowID: true}, nil)
		assert.Equal(t, map[string]bool{holdoutGoalEvent: true}, h.write(event()))
		h = newHarness(t, map[string]bool{holdoutGoalEvent: true, groupRowID: false}, nil)
		assert.Equal(t, map[string]bool{holdoutGoalEvent: true}, h.write(event()))
	})

	t.Run("a failed write of the batch redelivers the event", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, nil, errors.New("the data warehouse is down"))
		assert.Equal(t, map[string]bool{holdoutGoalEvent: true}, h.write(event()))
	})
}

// HoldoutGoalLinked counts the rows that were written for a group, so it is
// not counted for a row that was linked and not written.
func TestGoalEvtWriterCountsWrittenHoldoutRows(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	groupRowID := holdoutGoalEvent + ":" + exposureGroupID
	// The internal experiment is first, so the group is linked before the
	// experiment of the flag is looked up.
	newHarness := func(t *testing.T, fails map[string]bool, err error) *goalWriterHarness {
		h := newGoalWriterHarness(t).withExperiments(goalMeasurementExperiment(), goalFlagExperiment()).
			withMeasuredGroups(exposureHashGroup()).withAppend(fails, err)
		h.evaluations.addFlag(users.comparison)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		return h
	}
	event := func() *eventproto.GoalEvent { return holdoutGoal(users.comparison, holdoutGoalAt) }
	received := []struct {
		name     string
		fails    map[string]bool
		err      error
		flagErr  error
		expected float64
	}{
		{name: "the rows of the flag and of the group are written", expected: 1},
		{name: "the row of the group is not written", fails: map[string]bool{groupRowID: true}, expected: 0},
		{name: "the row of the group cannot be written", fails: map[string]bool{groupRowID: false}, expected: 0},
		{name: "the row of the flag is not written", fails: map[string]bool{holdoutGoalEvent: true}, expected: 1},
		{name: "the batch is not written", err: errors.New("the data warehouse is down"), expected: 0},
		{
			name:     "the evaluation of the flag cannot be read after the group was linked",
			flagErr:  errors.New("the data warehouse is down"),
			expected: 0,
		},
	}
	for _, c := range received {
		t.Run("received: "+c.name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t, c.fails, c.err)
			if c.flagErr != nil {
				h.evaluations.errs[exposureFlagID] = c.flagErr
			}
			h.write(eventDWHMap{holdoutGoalEvent: event()})
			assert.Equal(t, c.expected, h.handled(codeHoldoutGoalLinked))
		})
	}

	t.Run("retried: the row of the group is written", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, nil, nil).withRetryStore()
		h.retry(h.retryMessage(event(), exposureGroupID))
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Equal(t, float64(1), h.handled(codeHoldoutGoalLinked))
	})

	t.Run("retried: the row of the group is not written", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, map[string]bool{groupRowID: true}, nil).withRetryStore()
		h.retry(h.retryMessage(event(), exposureGroupID))
		require.Len(t, h.stored, 1)
		require.Len(t, h.stored[0].FailedEvents, 1)
		assert.Equal(t, float64(0), h.handled(codeHoldoutGoalLinked))
	})

	t.Run("retried: the evaluation of the flag cannot be read after the group was linked", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, nil, nil).withRetryStore()
		h.evaluations.errs[exposureFlagID] = errors.New("the data warehouse is down")
		h.retry(h.retryMessage(event()))
		assert.Empty(t, h.appended)
		assert.Equal(t, float64(0), h.handled(codeHoldoutGoalLinked))
	})

	failedRows := func() []*epproto.GoalEvent {
		return []*epproto.GoalEvent{{Id: holdoutGoalEvent}, {Id: groupRowID}}
	}

	t.Run("retried: the rows that failed are written", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, nil, nil).withRetryStore()
		msg := h.retryMessage(event())
		msg.FailedEvents = failedRows()
		h.retry(msg)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Equal(t, float64(1), h.handled(codeHoldoutGoalLinked))
	})

	t.Run("retried: the row of the group fails again", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, map[string]bool{groupRowID: true}, nil).withRetryStore()
		msg := h.retryMessage(event())
		msg.FailedEvents = failedRows()
		h.retry(msg)
		require.Len(t, h.stored, 1)
		assert.Equal(t, float64(0), h.handled(codeHoldoutGoalLinked))
	})
}

func TestGoalEvtWriterRetryOfPendingLinks(t *testing.T) {
	t.Parallel()
	users := exposureUsers(t)
	groupRowID := holdoutGoalEvent + ":" + exposureGroupID
	experiments := []*exproto.Experiment{goalFlagExperiment(), goalMeasurementExperiment()}
	newHarness := func(t *testing.T, experiments ...*exproto.Experiment) *goalWriterHarness {
		return newGoalWriterHarness(t).withExperiments(experiments...).withRetryStore()
	}
	event := func() *eventproto.GoalEvent { return holdoutGoal(users.comparison, holdoutGoalAt) }

	t.Run("only the pending link is looked up and written", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil)
		// The row of the flag was written when the event was received.
		h.evaluations.addFlag(users.comparison)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		h.retry(h.retryMessage(event(), exposureGroupID))
		assert.Empty(t, h.evaluations.queried(exposureFlagID))
		rows := h.rows()
		require.Len(t, rows, 1)
		assert.Equal(t, exposureGroupID, rows[groupRowID].FeatureId)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})

	t.Run("a link that is made leaves the message with the other link", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil)
		h.evaluations.addFlag(users.comparison)
		h.retry(h.retryMessage(event(), "exp-flag", exposureGroupID))
		rows := h.rows()
		require.Len(t, rows, 1)
		assert.Equal(t, exposureFlagID, rows[holdoutGoalEvent].FeatureId)
		assert.Empty(t, h.deleted)
		require.Len(t, h.stored, 1)
		assert.Equal(t, 2, h.stored[0].RetryCount)
		assert.Equal(t, []string{exposureGroupID}, h.stored[0].PendingLinks)
		assert.Empty(t, h.stored[0].FailedEvents)

		// The next attempt looks up the group only and writes its row only.
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		h.retry(h.stored[0])
		assert.Len(t, h.evaluations.queried(exposureFlagID), 1)
		rows = h.rows()
		require.Len(t, rows, 2)
		assert.Equal(t, exposureGroupID, rows[groupRowID].FeatureId)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
	})

	t.Run("a message without pending links is linked to everything that has the goal", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil)
		h.evaluations.addFlag(users.comparison)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		h.retry(h.retryMessage(event()))
		rows := h.rows()
		require.Len(t, rows, 2)
		assert.Contains(t, rows, holdoutGoalEvent)
		assert.Contains(t, rows, groupRowID)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})

	t.Run("a pending link whose experiment has left the list is dropped", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, goalFlagExperiment())
		h.retry(h.retryMessage(event(), exposureGroupID))
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})

	t.Run("an experiment that got the goal since is not linked by a message with pending links", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup()).withAppend(nil, nil)
		h.evaluations.addFlag(users.comparison)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		h.retry(h.retryMessage(event(), "exp-flag"))
		assert.Empty(t, h.evaluations.queried(exposureGroupID))
		assert.Len(t, h.rows(), 1)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
	})

	t.Run("a group stopped by hand before the goal event is dropped", func(t *testing.T) {
		t.Parallel()
		// The stop moved the stop_at of the internal experiment to the time
		// of the stop.
		internal := goalMeasurementExperiment()
		internal.Status = exproto.Experiment_STOPPED
		internal.StopAt = holdoutGoalAt - 1
		h := newHarness(t, goalFlagExperiment(), internal)
		h.retry(h.retryMessage(event(), exposureGroupID))
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})

	t.Run("a user of neither variation is dropped once the group can be read", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup())
		h.retry(h.retryMessage(holdoutGoal(users.outside, holdoutGoalAt), exposureGroupID))
		assert.Empty(t, h.evaluations.queries)
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
		assert.Empty(t, h.stored)
	})

	t.Run("a pending link that still has no evaluation is stored again", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup())
		h.retry(h.retryMessage(event(), exposureGroupID))
		assert.Empty(t, h.deleted)
		require.Len(t, h.stored, 1)
		assert.Equal(t, 2, h.stored[0].RetryCount)
		assert.Equal(t, []string{exposureGroupID}, h.stored[0].PendingLinks)
	})

	t.Run("an evaluation that cannot be read keeps the message as it is", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup())
		h.evaluations.addFlag(users.comparison)
		h.evaluations.errs[exposureGroupID] = errors.New("the data warehouse is down")
		h.retry(h.retryMessage(event(), "exp-flag", exposureGroupID))
		assert.Empty(t, h.deleted)
		require.Len(t, h.stored, 1)
		assert.Equal(t, 2, h.stored[0].RetryCount)
		assert.Equal(t, []string{"exp-flag", exposureGroupID}, h.stored[0].PendingLinks)
		assert.Empty(t, h.stored[0].FailedEvents)
	})

	t.Run("rows that are not written are kept with the links still pending", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup())
		h.dwh.EXPECT().AppendRows(gomock.Any(), gomock.Any()).Return(nil, errors.New("the data warehouse is down"))
		h.evaluations.addFlag(users.comparison)
		h.retry(h.retryMessage(event(), "exp-flag", exposureGroupID))
		assert.Empty(t, h.deleted)
		require.Len(t, h.stored, 1)
		stored := h.stored[0]
		assert.Equal(t, 2, stored.RetryCount)
		assert.Equal(t, []string{exposureGroupID}, stored.PendingLinks)
		require.Len(t, stored.FailedEvents, 1)
		assert.Equal(t, holdoutGoalEvent, stored.FailedEvents[0].Id)

		// The next attempt writes the kept row without linking again, and
		// keeps the message for the pending link.
		h.dwh.EXPECT().AppendRows(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, rows []*epproto.GoalEvent) (map[string]bool, error) {
				h.appended = append(h.appended, rows)
				return nil, nil
			},
		)
		queries := len(h.evaluations.queries)
		h.retry(stored)
		assert.Len(t, h.evaluations.queries, queries)
		assert.Len(t, h.rows(), 1)
		assert.Empty(t, h.deleted)
		require.Len(t, h.stored, 2)
		assert.Equal(t, 3, h.stored[1].RetryCount)
		assert.Equal(t, []string{exposureGroupID}, h.stored[1].PendingLinks)
		assert.Empty(t, h.stored[1].FailedEvents)
	})

	t.Run("a row of a group that is not written is written again by its row ID", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, experiments...).withMeasuredGroups(exposureHashGroup())
		h.dwh.EXPECT().AppendRows(gomock.Any(), gomock.Any()).Return(map[string]bool{groupRowID: true}, nil)
		h.evaluations.addExposure(users.comparison, holdoutdomain.NotInHoldoutVariationID)
		h.retry(h.retryMessage(event(), exposureGroupID))
		require.Len(t, h.stored, 1)
		require.Len(t, h.stored[0].FailedEvents, 1)
		assert.Equal(t, groupRowID, h.stored[0].FailedEvents[0].Id)
		assert.Empty(t, h.stored[0].PendingLinks)

		h.dwh.EXPECT().AppendRows(gomock.Any(), gomock.Any()).Return(nil, nil)
		h.retry(h.stored[0])
		assert.Equal(t, []string{holdoutGoalRetryKey}, h.deleted)
	})
}

// A retry message stored before pending links existed has none, and a
// message without pending links is stored without the field.
func TestRetryMessagePendingLinksEncoding(t *testing.T) {
	t.Parallel()
	var msg retryMessage
	require.NoError(t, json.Unmarshal(
		[]byte(`{"goalEvent":{"goalId":"goal-1"},"environmentId":"env-1","retryCount":3,"id":"evt",`+
			`"failedEvents":null,"firstRetryAt":10,"retryAt":20}`),
		&msg,
	))
	assert.Empty(t, msg.PendingLinks)
	assert.Equal(t, 3, msg.RetryCount)

	data, err := json.Marshal(&retryMessage{ID: "evt"})
	require.NoError(t, err)
	assert.NotContains(t, string(data), "pendingLinks")

	data, err = json.Marshal(&retryMessage{ID: "evt", PendingLinks: []string{"hg-1"}})
	require.NoError(t, err)
	assert.Contains(t, string(data), `"pendingLinks":["hg-1"]`)
}
