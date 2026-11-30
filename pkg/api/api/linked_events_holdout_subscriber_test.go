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

package api

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	autoopsclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client/mock"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	holdoutstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/puller"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/processor"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	epproto "github.com/bucketeer-io/bucketeer/v2/proto/eventpersisterdwh"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const (
	linkedGeneratedDay = int64(24 * 60 * 60)
	// The first generated group starts at linkedGeneratedBase.
	linkedGeneratedBase = int64(1_800_000_000)
)

// linkedGeneratedCaches is what the two caches hold in a generated scenario,
// compared with the experiment service and the holdout storage.
type linkedGeneratedCaches int

const (
	// Both caches hold what the services hold.
	linkedGeneratedCachesCurrent linkedGeneratedCaches = iota
	// The measured groups have no entry.
	linkedGeneratedGroupsMissing
	// The measured groups are the empty list written after a failed read.
	linkedGeneratedGroupsEmpty
	// The measured groups are from before the last group had an internal
	// experiment.
	linkedGeneratedGroupsOlder
	// The measured groups are from before the last group had an internal
	// experiment, and from before some targets of the other groups were
	// added.
	linkedGeneratedGroupsOlderWithoutTargets
	// The experiments are from before the analysis period of a group
	// started: they lack the internal experiment of that period.
	linkedGeneratedExperimentsOlder
	// The last group was stopped by hand, and the experiments still have its
	// internal experiments with the window up to the scheduled stop.
	linkedGeneratedExperimentsBeforeStop
	// The measured groups have no entry, and the experiments are from
	// before the last group had its stop moved later and started its
	// analysis period.
	linkedGeneratedGroupsMissingExperimentsOlder
	// Both lists are from before the last group had an internal experiment.
	// The measured groups also lack targets of the groups they have, and
	// the experiments lack the experiment of the analysis period of the
	// group before the last.
	linkedGeneratedBothOlder
	linkedGeneratedCachesCount
)

func (c linkedGeneratedCaches) String() string {
	return [...]string{
		"caches are current",
		"measured groups have no entry",
		"measured groups are the empty list",
		"measured groups are older than the experiments",
		"measured groups are older than the experiments and lack targets",
		"experiments are older than the measured groups",
		"experiments are from before the manual stop",
		"measured groups have no entry and experiments are older",
		"measured groups and experiments are older",
	}[c]
}

// linkedGeneratedScenario is an environment with its holdout groups, its
// experiments and evaluation events around every time at which a rule can
// change its answer.
type linkedGeneratedScenario struct {
	caches linkedGeneratedCaches
	// experiments and groups are what the experiment service and the holdout
	// storage hold.
	experiments []*experimentproto.Experiment
	groups      []*ftproto.HoldoutGroup
	// cachedExperiments and cachedGroups are what the caches hold.
	// cachedGroups is nil when the cache has no entry.
	cachedExperiments []*experimentproto.Experiment
	cachedGroups      *ftproto.HoldoutGroups
	events            map[string]*eventproto.EvaluationEvent
}

func newLinkedGeneratedScenario(rng *rand.Rand, caches linkedGeneratedCaches) *linkedGeneratedScenario {
	s := &linkedGeneratedScenario{caches: caches, events: make(map[string]*eventproto.EvaluationEvent)}
	flags := []string{"flag-0", "flag-1", "flag-2", "flag-3", "flag-4"}
	// timestamps holds every time at which a rule can change its answer.
	var timestamps []int64
	// Experiments of flags: one that ended while the groups ran, one that is
	// still running.
	s.experiments = append(s.experiments,
		&experimentproto.Experiment{
			Id: "exp-flag-0", FeatureId: flags[0], FeatureVersion: 1,
			StartAt: linkedGeneratedBase - linkedGeneratedDay, StopAt: linkedGeneratedBase + 5*linkedGeneratedDay,
		},
		&experimentproto.Experiment{
			Id: "exp-flag-1", FeatureId: flags[1], FeatureVersion: 2,
			StartAt: linkedGeneratedBase - linkedGeneratedDay, StopAt: linkedGeneratedBase + 100*linkedGeneratedDay,
		},
	)
	s.cachedExperiments = append(s.cachedExperiments, s.experiments...)
	timestamps = append(timestamps, s.experiments[0].StopAt)

	groups := 1 + rng.Intn(3)
	if caches == linkedGeneratedGroupsOlderWithoutTargets || caches == linkedGeneratedBothOlder {
		// A group besides the one the measured groups lack.
		groups = 2 + rng.Intn(2)
	}
	for i := range groups {
		last := i == groups-1
		// The group whose analysis period the experiments are older than.
		analysisNotListed := i == groups-2 && caches == linkedGeneratedBothOlder
		startAt := linkedGeneratedBase + int64(i)*10*linkedGeneratedDay
		group := &ftproto.HoldoutGroup{
			Id:            fmt.Sprintf("hg-%d", i),
			EnvironmentId: linkedTestEnvID,
			GoalIds:       []string{"goal-holdout"},
			StartAt:       startAt,
			StopAt:        startAt + 8*linkedGeneratedDay,
		}
		if rng.Intn(4) == 0 {
			group.AssignmentType = ftproto.HoldoutGroup_SEGMENT
			group.SegmentId = "segment-1"
		} else {
			group.AssignmentType = ftproto.HoldoutGroup_HASH
			group.SamplingSeed = "seed"
			// Both are on the grid of the stored decimals, and the range can
			// wrap past 100.
			group.BucketStart = float64(rng.Intn(100000)) / 1000
			group.Percentage = float64(1+rng.Intn(50000)) / 1000
		}
		statuses := []ftproto.HoldoutGroup_Status{ftproto.HoldoutGroup_STOPPED, ftproto.HoldoutGroup_FORCE_STOPPED}
		if last {
			statuses = append(statuses, ftproto.HoldoutGroup_RUNNING, ftproto.HoldoutGroup_ANALYSIS)
		}
		group.Status = statuses[rng.Intn(len(statuses))]
		switch {
		case last && caches == linkedGeneratedExperimentsBeforeStop:
			group.Status = ftproto.HoldoutGroup_FORCE_STOPPED
		case last && caches == linkedGeneratedExperimentsOlder,
			last && caches == linkedGeneratedGroupsMissingExperimentsOlder:
			group.Status = ftproto.HoldoutGroup_ANALYSIS
		}
		if group.Status == ftproto.HoldoutGroup_ANALYSIS || analysisNotListed || rng.Intn(2) == 0 {
			group.AnalysisStartedAt = startAt + linkedGeneratedDay + rng.Int63n(3*linkedGeneratedDay)
		}
		switch group.Status {
		case ftproto.HoldoutGroup_FORCE_STOPPED:
			group.StoppedAt = max(startAt, group.AnalysisStartedAt) + 1 + rng.Int63n(3*linkedGeneratedDay)
		case ftproto.HoldoutGroup_STOPPED:
			// The job stops the group some time after stop_at.
			group.StoppedAt = group.StopAt + rng.Int63n(1800)
		}
		stopAt := holdoutdomain.InternalExperimentStopAt(group)
		// The stop of the group before it was moved later.
		earlierStopAt := group.StopAt - 2*linkedGeneratedDay
		timestamps = append(timestamps, group.StartAt, group.StopAt, stopAt, earlierStopAt)

		// The internal experiments. One that was created after its period
		// began starts later than the period.
		newExperiment := func(id string, periodStartAt int64) *experimentproto.Experiment {
			e := &experimentproto.Experiment{
				Id:             id,
				Kind:           experimentproto.Experiment_HOLDOUT,
				FeatureId:      group.Id,
				FeatureVersion: holdoutdomain.InternalExperimentFeatureVersion,
				GoalIds:        group.GoalIds,
				StartAt:        periodStartAt,
				StopAt:         stopAt,
			}
			if rng.Intn(3) == 0 {
				e.StartAt += 1 + rng.Int63n(stopAt-periodStartAt-1)
			}
			timestamps = append(timestamps, e.StartAt)
			return e
		}
		// A group that got its first goals in its analysis period has only
		// the experiment of that period.
		olderExperiments := last && caches == linkedGeneratedGroupsMissingExperimentsOlder
		notListed := last && caches == linkedGeneratedBothOlder
		if group.AnalysisStartedAt == 0 || olderExperiments || analysisNotListed || rng.Intn(5) != 0 {
			group.ExperimentId = group.Id + "-experiment"
			e := newExperiment(group.ExperimentId, group.StartAt)
			s.experiments = append(s.experiments, e)
			cached := proto.Clone(e).(*experimentproto.Experiment)
			switch {
			case last && caches == linkedGeneratedExperimentsBeforeStop:
				cached.StopAt = group.StopAt
			case olderExperiments:
				cached.StopAt = max(cached.StartAt+1, earlierStopAt)
			}
			if !notListed {
				s.cachedExperiments = append(s.cachedExperiments, cached)
			}
		}
		if group.AnalysisStartedAt != 0 {
			group.AnalysisExperimentId = group.Id + "-analysis-experiment"
			e := newExperiment(group.AnalysisExperimentId, group.AnalysisStartedAt)
			s.experiments = append(s.experiments, e)
			cached := proto.Clone(e).(*experimentproto.Experiment)
			switch {
			case last && caches == linkedGeneratedExperimentsOlder, olderExperiments, analysisNotListed, notListed:
				cached = nil
			case last && caches == linkedGeneratedExperimentsBeforeStop:
				cached.StopAt = group.StopAt
			}
			if cached != nil {
				s.cachedExperiments = append(s.cachedExperiments, cached)
			}
		}

		// The target flags, with the periods in which each was one.
		for _, flag := range flags {
			if rng.Intn(2) == 0 {
				continue
			}
			addedAt := startAt - rng.Int63n(linkedGeneratedDay)
			if rng.Intn(2) == 0 {
				addedAt = startAt + rng.Int63n(2*linkedGeneratedDay)
			}
			for period := 0; period < 2; period++ {
				f := &ftproto.HoldoutGroupFeature{
					Id:             fmt.Sprintf("%s-%s-%d", group.Id, flag, period),
					HoldoutGroupId: group.Id,
					FeatureId:      flag,
					AddedAt:        addedAt,
				}
				group.Features = append(group.Features, f)
				timestamps = append(timestamps, f.AddedAt)
				if rng.Intn(2) == 0 {
					break
				}
				f.RemovedAt = addedAt + 1 + rng.Int63n(2*linkedGeneratedDay)
				timestamps = append(timestamps, f.RemovedAt)
				addedAt = f.RemovedAt + 1 + rng.Int63n(linkedGeneratedDay)
			}
		}
		s.groups = append(s.groups, group)
	}

	switch caches {
	case linkedGeneratedGroupsMissing, linkedGeneratedGroupsMissingExperimentsOlder:
	case linkedGeneratedGroupsEmpty:
		s.cachedGroups = &ftproto.HoldoutGroups{}
	case linkedGeneratedGroupsOlder:
		s.cachedGroups = &ftproto.HoldoutGroups{HoldoutGroups: s.groups[:len(s.groups)-1]}
	case linkedGeneratedGroupsOlderWithoutTargets, linkedGeneratedBothOlder:
		s.cachedGroups = &ftproto.HoldoutGroups{}
		for _, group := range s.groups[:len(s.groups)-1] {
			older := proto.Clone(group).(*ftproto.HoldoutGroup)
			older.Features = nil
			for _, f := range group.Features {
				if rng.Intn(2) == 0 {
					older.Features = append(older.Features, f)
				}
			}
			s.cachedGroups.HoldoutGroups = append(s.cachedGroups.HoldoutGroups, older)
		}
	default:
		s.cachedGroups = &ftproto.HoldoutGroups{HoldoutGroups: s.groups}
	}

	lastStopAt := s.groups[len(s.groups)-1].StopAt
	reasons := []ftproto.Reason_Type{
		ftproto.Reason_TARGET, ftproto.Reason_RULE, ftproto.Reason_DEFAULT, ftproto.Reason_OFF_VARIATION,
	}
	for i := range 400 {
		e := &eventproto.EvaluationEvent{
			FeatureId:      append(flags, "flag-unknown")[rng.Intn(len(flags)+1)],
			FeatureVersion: int32(1 + rng.Intn(2)),
			VariationId:    "variation-a",
			User:           &userproto.User{},
		}
		if rng.Intn(10) < 7 {
			e.Timestamp = timestamps[rng.Intn(len(timestamps))] + int64(rng.Intn(3)-1)
		} else {
			from := linkedGeneratedBase - 2*linkedGeneratedDay
			e.Timestamp = from + rng.Int63n(lastStopAt+2*linkedGeneratedDay-from)
		}
		// The user ID is in both fields, in the user only, or missing.
		userID := fmt.Sprintf("user-%d", rng.Intn(500))
		switch rng.Intn(10) {
		case 0:
			e.User.Id = userID
		case 1:
		default:
			e.UserId, e.User.Id = userID, userID
		}
		// The reason is not tied to where the user hashes: an event can name
		// a group that does not hold its user out, another group, or none.
		switch n := rng.Intn(10); {
		case n < 5:
			e.Reason = &ftproto.Reason{Type: reasons[rng.Intn(len(reasons))]}
		case n < 8:
			e.Reason = linkedHoldoutReason(s.groups[rng.Intn(len(s.groups))].Id)
		case n < 9:
			e.Reason = linkedHoldoutReason("hg-unknown")
		default:
			e.Reason = linkedHoldoutReason("")
		}
		s.events[fmt.Sprintf("e-%d", i)] = e
	}
	return s
}

// messages returns the events as the gateway and the subscriber receive
// them.
func (s *linkedGeneratedScenario) messages(t *testing.T) map[string]*eventproto.Event {
	t.Helper()
	messages := make(map[string]*eventproto.Event, len(s.events))
	for id, e := range s.events {
		event, err := anypb.New(e)
		require.NoError(t, err)
		messages[id] = &eventproto.Event{Id: id, Event: event, EnvironmentId: linkedTestEnvID}
	}
	return messages
}

// linkedGeneratedRows is the evaluation event table of the data warehouse.
type linkedGeneratedRows struct {
	rows []*epproto.EvaluationEvent
}

func (r *linkedGeneratedRows) AppendRows(
	_ context.Context,
	events []*epproto.EvaluationEvent,
) (map[string]bool, error) {
	r.rows = append(r.rows, events...)
	return nil, nil
}

func newLinkedGeneratedRedis(t *testing.T) (*miniredis.Miniredis, redisv3.Client) {
	t.Helper()
	server := miniredis.RunT(t)
	client, err := redisv3.NewClient(
		server.Addr(),
		redisv3.WithRedisMode(redisv3.RedisModeStandalone),
		redisv3.WithLogger(zap.NewNop()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return server, client
}

// publishedByGateway returns the IDs of the events that the gateway
// publishes to the dedicated evaluation topic of the experiments.
func (s *linkedGeneratedScenario) publishedByGateway(
	t *testing.T,
	ctrl *gomock.Controller,
	redisClient redisv3.Client,
) map[string]struct{} {
	t.Helper()
	published := make(map[string]struct{})
	topic := publishermock.NewMockPublisher(ctrl)
	topic.EXPECT().PublishMulti(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, messages []publisher.Message) map[string]error {
			for _, m := range messages {
				published[m.GetId()] = struct{}{}
			}
			return nil
		},
	).AnyTimes()
	lp := NewLinkedEventPublisher(
		LinkedEventTopics{EvaluationDWH: topic},
		cachev3.NewRedisCache(redisClient),
		experimentclientmock.NewMockClient(ctrl),
		autoopsclientmock.NewMockClient(ctrl),
		zap.NewNop(),
	)
	evaluations := make([]publisher.Message, 0, len(s.events))
	for _, m := range s.messages(t) {
		evaluations = append(evaluations, m)
	}
	require.Empty(t, lp.Publish(context.Background(), linkedTestEnvID, nil, evaluations))
	return published
}

// writtenBySubscriber returns the rows that the evaluation event persister
// of the subscriber writes, by the ID of the event each was written for. It
// runs the persister itself, with the experiments and the measured groups
// read from the same Redis as the gateway.
//
// Every event is its own batch, and the keys that keep a derived row unique
// are deleted after each, so the answer for an event does not depend on the
// events before it.
func (s *linkedGeneratedScenario) writtenBySubscriber(
	t *testing.T,
	ctrl *gomock.Controller,
	redisClient redisv3.Client,
) map[string][]*epproto.EvaluationEvent {
	t.Helper()
	lockServer, lockClient := newLinkedGeneratedRedis(t)
	storage := holdoutstoragemock.NewMockHoldoutStorage(ctrl)
	stored := make([]*holdoutdomain.HoldoutGroup, 0, len(s.groups))
	for _, group := range s.groups {
		stored = append(stored, &holdoutdomain.HoldoutGroup{HoldoutGroup: group})
	}
	storage.EXPECT().ListMeasuredGroups(gomock.Any(), linkedTestEnvID, gomock.Any()).Return(stored, nil).AnyTimes()
	experimentClient := experimentclientmock.NewMockClient(ctrl)
	experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
		&experimentproto.ListExperimentsResponse{Experiments: s.experiments}, nil,
	).AnyTimes()
	table := &linkedGeneratedRows{}
	persister, err := processor.NewEventsDWHPersister(
		context.Background(),
		map[string]interface{}{"flushInterval": 3600, "flushTimeout": 10, "flushSize": 1},
		table,
		nil,
		nil,
		nil,
		storage,
		nil,
		time.UTC,
		redisClient,
		lockClient,
		experimentClient,
		nil,
		processor.EvaluationEventDWHPersisterName,
		zap.NewNop(),
	)
	require.NoError(t, err)
	messages := s.messages(t)
	queue := make(chan *puller.Message, len(messages))
	acked := 0
	for id, m := range messages {
		data, err := proto.Marshal(m)
		require.NoError(t, err)
		queue <- &puller.Message{
			ID:         id,
			Data:       data,
			Attributes: map[string]string{"id": id},
			Ack: func() {
				acked++
				lockServer.FlushAll()
			},
			Nack: func() { t.Errorf("event %s was not acknowledged", id) },
		}
	}
	close(queue)
	require.NoError(t, persister.Process(context.Background(), queue))
	require.Equal(t, len(messages), acked)
	written := make(map[string][]*epproto.EvaluationEvent)
	for _, row := range table.rows {
		// The row of a flag experiment has the ID of its event, and a
		// derived row has "<event ID>:<group ID>".
		eventID, _, _ := strings.Cut(row.Id, ":")
		written[eventID] = append(written[eventID], row)
	}
	return written
}

// The gateway may keep an event off the dedicated topic only when the
// subscriber writes no row for it. The test generates environments and
// events, gives the events to the gateway and to the evaluation event
// persister of the subscriber, and compares the two: every event the
// persister writes a row for is one the gateway published.
func TestLinkedEventPublisherPublishesEveryEventTheSubscriberWrites(t *testing.T) {
	t.Parallel()
	type result struct {
		caches                               linkedGeneratedCaches
		events, published, written           int
		flagRows, inHoldout, notInHoldout    int
		inHoldoutOutsideRange, bothRowsEvent int
	}
	const seeds = 54
	results := make([]result, seeds)
	t.Run("scenarios", func(t *testing.T) {
		for seed := range seeds {
			caches := linkedGeneratedCaches(seed % int(linkedGeneratedCachesCount))
			t.Run(fmt.Sprintf("seed %d: %s", seed, caches), func(t *testing.T) {
				t.Parallel()
				s := newLinkedGeneratedScenario(rand.New(rand.NewSource(int64(seed))), caches)
				ctrl := gomock.NewController(t)
				_, redisClient := newLinkedGeneratedRedis(t)
				redisCache := cachev3.NewRedisCache(redisClient)
				require.NoError(t, cachev3.NewExperimentsCache(redisCache).Put(
					&experimentproto.Experiments{Experiments: s.cachedExperiments}, linkedTestEnvID,
				))
				if s.cachedGroups != nil {
					accepted, err := cachev3.NewHoldoutMeasuredGroupsCache(redisCache).PutIfNewer(
						s.cachedGroups, linkedTestEnvID, 1,
					)
					require.NoError(t, err)
					require.True(t, accepted)
				}
				// The gateway reads the caches first. The subscriber then
				// replaces a list of measured groups it cannot use with the
				// one of the storage.
				published := s.publishedByGateway(t, ctrl, redisClient)
				written := s.writtenBySubscriber(t, ctrl, redisClient)

				groups := make(map[string]*ftproto.HoldoutGroup)
				for _, group := range s.groups {
					groups[group.Id] = group
				}
				r := result{caches: caches, events: len(s.events), published: len(published), written: len(written)}
				for id, rows := range written {
					e := s.events[id]
					if _, ok := published[id]; !ok {
						t.Errorf("the subscriber writes %d row(s) for event %s, which the gateway did not publish\nevent: %s\nrows: %v",
							len(rows), id, protojson.Format(e), rows)
					}
					if len(rows) == 2 {
						r.bothRowsEvent++
					}
					for _, row := range rows {
						group, derived := groups[row.FeatureId]
						switch {
						case !derived:
							r.flagRows++
						case row.VariationId == holdoutdomain.NotInHoldoutVariationID:
							r.notInHoldout++
						default:
							r.inHoldout++
							userID := e.UserId
							if userID == "" {
								userID = e.User.Id
							}
							if group.AssignmentType == ftproto.HoldoutGroup_HASH &&
								!evaluation.IsHeldOut(group, &userproto.User{Id: userID}, nil) {
								r.inHoldoutOutsideRange++
							}
						}
					}
				}
				results[seed] = r
			})
		}
	})
	// The comparison says nothing when the generated events never reach a
	// case, so every kind of row has to be there, and the gateway has to
	// keep events off the topic where it knows the groups.
	var total result
	notPublished := 0
	for _, r := range results {
		total.written += r.written
		total.flagRows += r.flagRows
		total.inHoldout += r.inHoldout
		total.notInHoldout += r.notInHoldout
		total.inHoldoutOutsideRange += r.inHoldoutOutsideRange
		total.bothRowsEvent += r.bothRowsEvent
		if r.caches == linkedGeneratedCachesCurrent {
			notPublished += r.events - r.published
		}
	}
	t.Logf("events with a row: %d, flag experiment rows: %d, in_holdout: %d (%d of users outside the holdout range), "+
		"not_in_holdout: %d, events with both rows: %d, events not published with current caches: %d",
		total.written, total.flagRows, total.inHoldout, total.inHoldoutOutsideRange,
		total.notInHoldout, total.bothRowsEvent, notPublished)
	assert.Positive(t, total.flagRows)
	assert.Positive(t, total.inHoldout)
	assert.Positive(t, total.inHoldoutOutsideRange)
	assert.Positive(t, total.notInHoldout)
	assert.Positive(t, total.bothRowsEvent)
	assert.Positive(t, notPublished)
}
