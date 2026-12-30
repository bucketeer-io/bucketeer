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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachemock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	ecdwh "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	ecdwhmock "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database/mock"
	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	redismock "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3/mock"
	dwhstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/storage/dwhstorage/mock"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	testEnvironmentID = "env-1"
	testGoalID        = "goal-1"
	testUserID        = "user-1"
	testFeatureID     = "feature-1"
	testEventID       = "event-1"
)

func newTestGoalEvtWriter(
	eventStorage *ecdwhmock.MockEventStorage,
	redisClient *redismock.MockClient,
	experimentsCache *cachemock.MockExperimentsCache,
) *goalEvtWriter {
	return &goalEvtWriter{
		eventStorage:            eventStorage,
		redisClient:             redisClient,
		cache:                   experimentsCache,
		location:                time.UTC,
		logger:                  zap.NewNop(),
		maxRetryGoalEventPeriod: time.Hour,
		retryGoalEventInterval:  time.Minute,
		subscriberType:          subscriberDedicatedGoalEventDWH,
	}
}

func newTestExperiment(now int64) *exproto.Experiment {
	return &exproto.Experiment{
		Id:             "experiment-1",
		GoalIds:        []string{testGoalID},
		FeatureId:      testFeatureID,
		FeatureVersion: 1,
		StartAt:        now - 3600,
		StopAt:         now + 3600,
	}
}

func newTestGoalEvent(timestamp int64) *eventproto.GoalEvent {
	return &eventproto.GoalEvent{
		GoalId:    testGoalID,
		UserId:    testUserID,
		Timestamp: timestamp,
		Tag:       "tag",
		Value:     1.0,
	}
}

func TestLinkGoalEventByExperimentLinksWhenEvaluationIsOlder(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Unix()
	eventStorage := ecdwhmock.NewMockEventStorage(ctrl)
	redisClient := redismock.NewMockClient(ctrl)
	w := newTestGoalEvtWriter(eventStorage, redisClient, nil)

	// The user was evaluated before the goal event was created: the event must link.
	eventStorage.EXPECT().QueryUserEvaluation(
		gomock.Any(), testEnvironmentID, testUserID, testFeatureID, int32(1), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(&ecdwh.UserEvaluation{
		UserID:         testUserID,
		FeatureID:      testFeatureID,
		FeatureVersion: 1,
		VariationID:    "variation-a",
		Reason:         "TARGET",
		Timestamp:      now - 60,
	}, nil)

	experiments := []*exproto.Experiment{newTestExperiment(now)}
	result, err := w.linkGoalEventByExperiment(
		context.Background(),
		newTestGoalEvent(now),
		testEnvironmentID,
		experiments,
		w.newGoalHoldoutGroups(testEnvironmentID, experiments),
		nil,
	)
	require.NoError(t, err)
	assert.Empty(t, result.pending)
	require.Len(t, result.linked, 1)
	assert.Equal(t, "variation-a", result.linked[0].evaluation.VariationID)
	assert.Equal(t, testEventID, result.linked[0].link.rowID(testEventID))
}

func TestGoalLinksOfIterations(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	w := newTestGoalEvtWriter(nil, nil, nil)
	exp := newTestExperiment(now)
	exp.FeatureVersion = 2
	exp.Iterations = []*exproto.ExperimentIteration{
		{Sequence: 1, FeatureVersion: 1, Status: exproto.Experiment_FORCE_STOPPED, StartAt: now - 3600, StopAt: now + 3600, StoppedAt: now - 600},
		{Sequence: 2, FeatureVersion: 2, Status: exproto.Experiment_RUNNING, StartAt: now - 600, StopAt: now + 3600},
	}
	iterationExperiments := experimentdomain.FlattenIterationsAsExperiments([]*exproto.Experiment{exp}, time.Now())
	patterns := []struct {
		desc      string
		timestamp int64
		version   int32
	}{
		{desc: "a late event of the first iteration", timestamp: now - 1200, version: 1},
		{desc: "an event of the running iteration", timestamp: now - 60, version: 2},
		{desc: "an event at the boundary links once, to the newest", timestamp: now - 600, version: 2},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			links := w.goalLinks(newTestGoalEvent(p.timestamp), iterationExperiments, nil)
			require.Len(t, links, 1)
			assert.Equal(t, exp.Id, links[0].key)
			assert.Equal(t, p.version, links[0].featureVersion)
		})
	}
}

func TestLinkGoalEventByExperimentLinksWhenLaterEvaluationExists(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Unix()
	eventStorage := ecdwhmock.NewMockEventStorage(ctrl)
	redisClient := redismock.NewMockClient(ctrl)
	w := newTestGoalEvtWriter(eventStorage, redisClient, nil)

	goalAt := time.Unix(now, 0)
	experiment := newTestExperiment(now)
	// A later evaluation must not hide the evaluation that was current when
	// the goal was issued. The lookup is asked for the latest row at or
	// before the goal timestamp.
	eventStorage.EXPECT().QueryUserEvaluation(
		gomock.Any(),
		testEnvironmentID,
		testUserID,
		testFeatureID,
		int32(1),
		time.Unix(experiment.StartAt, 0),
		time.Unix(experiment.StopAt, 0),
		goalAt,
	).Return(&ecdwh.UserEvaluation{
		UserID:         testUserID,
		FeatureID:      testFeatureID,
		FeatureVersion: 1,
		VariationID:    "variation-a",
		Reason:         "TARGET",
		Timestamp:      now - 60,
	}, nil)

	experiments := []*exproto.Experiment{experiment}
	result, err := w.linkGoalEventByExperiment(
		context.Background(),
		newTestGoalEvent(now),
		testEnvironmentID,
		experiments,
		w.newGoalHoldoutGroups(testEnvironmentID, experiments),
		nil,
	)
	require.NoError(t, err)
	assert.Empty(t, result.pending)
	require.Len(t, result.linked, 1)
	assert.Equal(t, "variation-a", result.linked[0].evaluation.VariationID)
	assert.Equal(t, now-60, result.linked[0].evaluation.Timestamp)
}

// The linker reports a missing evaluation as a pending link and stores
// nothing: the fresh path and the retry processor each store their own retry
// message. No expectations are set on the Redis client.
func TestLinkGoalEventByExperimentReportsPendingLinkWhenEvaluationNotFound(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Unix()
	eventStorage := ecdwhmock.NewMockEventStorage(ctrl)
	redisClient := redismock.NewMockClient(ctrl)
	servingCache := cachemock.NewMockHoldoutGroupCache(ctrl)
	w := newTestGoalEvtWriter(eventStorage, redisClient, nil)
	w.servingHoldoutCache = servingCache

	eventStorage.EXPECT().QueryUserEvaluation(
		gomock.Any(), testEnvironmentID, testUserID, testFeatureID, int32(1), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(nil, ecdwh.ErrBQNoResultsFound)
	// No holdout group is serving.
	servingCache.EXPECT().Get(testEnvironmentID).Return(nil, cache.ErrNotFound)

	experiments := []*exproto.Experiment{newTestExperiment(now)}
	result, err := w.linkGoalEventByExperiment(
		context.Background(),
		newTestGoalEvent(now),
		testEnvironmentID,
		experiments,
		w.newGoalHoldoutGroups(testEnvironmentID, experiments),
		nil,
	)
	require.NoError(t, err)
	assert.Empty(t, result.linked)
	assert.Equal(t, []string{"experiment-1"}, result.pending)
}

// A goal event that was just received and has no evaluation yet (for example
// Pub/Sub delivered the goal event first) is stored for the retry processor
// once and acknowledged.
func TestWriteStoresRetryMessageWhenEvaluationNotFound(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Unix()
	eventStorage := ecdwhmock.NewMockEventStorage(ctrl)
	redisClient := redismock.NewMockClient(ctrl)
	experimentsCache := cachemock.NewMockExperimentsCache(ctrl)
	servingCache := cachemock.NewMockHoldoutGroupCache(ctrl)
	goalWriter := dwhstoragemock.NewMockGoalEventWriter(ctrl)
	w := newTestGoalEvtWriter(eventStorage, redisClient, experimentsCache)
	w.servingHoldoutCache = servingCache
	w.writer = goalWriter

	experimentsCache.EXPECT().Get(testEnvironmentID).Return(&exproto.Experiments{
		Experiments: []*exproto.Experiment{newTestExperiment(now)},
	}, nil)
	eventStorage.EXPECT().QueryUserEvaluation(
		gomock.Any(), testEnvironmentID, testUserID, testFeatureID, int32(1), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(nil, ecdwh.ErrBQNoResultsFound)
	servingCache.EXPECT().Get(testEnvironmentID).Return(nil, cache.ErrNotFound)
	key := testEnvironmentID + ":" + retryGoalEventKeyKind + ":" + testEventID
	redisClient.EXPECT().Set(key, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ string, value interface{}, _ time.Duration) error {
			var msg retryMessage
			require.NoError(t, json.Unmarshal(value.([]byte), &msg))
			assert.Equal(t, 0, msg.RetryCount)
			assert.Equal(t, []string{"experiment-1"}, msg.PendingLinks)
			assert.Empty(t, msg.FailedEvents)
			return nil
		},
	).Times(1)
	goalWriter.EXPECT().AppendRows(gomock.Any(), gomock.Len(0)).Return(nil, nil)

	fails := w.Write(context.Background(), environmentEventDWHMap{
		testEnvironmentID: eventDWHMap{testEventID: newTestGoalEvent(now)},
	})
	// The retry processor has the event, so the message is acknowledged.
	assert.Equal(t, map[string]bool{testEventID: false}, fails)
}

// When the retry message cannot be stored, the event is delivered again.
func TestWriteRedeliversWhenRetryMessageIsNotStored(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Unix()
	eventStorage := ecdwhmock.NewMockEventStorage(ctrl)
	redisClient := redismock.NewMockClient(ctrl)
	experimentsCache := cachemock.NewMockExperimentsCache(ctrl)
	servingCache := cachemock.NewMockHoldoutGroupCache(ctrl)
	goalWriter := dwhstoragemock.NewMockGoalEventWriter(ctrl)
	w := newTestGoalEvtWriter(eventStorage, redisClient, experimentsCache)
	w.servingHoldoutCache = servingCache
	w.writer = goalWriter

	experimentsCache.EXPECT().Get(testEnvironmentID).Return(&exproto.Experiments{
		Experiments: []*exproto.Experiment{newTestExperiment(now)},
	}, nil)
	eventStorage.EXPECT().QueryUserEvaluation(
		gomock.Any(), testEnvironmentID, testUserID, testFeatureID, int32(1), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(nil, ecdwh.ErrBQNoResultsFound)
	servingCache.EXPECT().Get(testEnvironmentID).Return(nil, cache.ErrNotFound)
	redisClient.EXPECT().Set(gomock.Any(), gomock.Any(), gomock.Any()).Return(errors.New("redis is down"))
	goalWriter.EXPECT().AppendRows(gomock.Any(), gomock.Len(0)).Return(nil, nil)

	fails := w.Write(context.Background(), environmentEventDWHMap{
		testEnvironmentID: eventDWHMap{testEventID: newTestGoalEvent(now)},
	})
	assert.Equal(t, map[string]bool{testEventID: true}, fails)
}

func TestHandleNewRetryLinksWhenEvaluationAtOrBeforeGoalExists(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Unix()
	eventStorage := ecdwhmock.NewMockEventStorage(ctrl)
	redisClient := redismock.NewMockClient(ctrl)
	experimentsCache := cachemock.NewMockExperimentsCache(ctrl)
	goalWriter := dwhstoragemock.NewMockGoalEventWriter(ctrl)
	w := newTestGoalEvtWriter(eventStorage, redisClient, experimentsCache)
	w.writer = goalWriter

	experimentsCache.EXPECT().Get(testEnvironmentID).Return(&exproto.Experiments{
		Experiments: []*exproto.Experiment{newTestExperiment(now)},
	}, nil)
	eventStorage.EXPECT().QueryUserEvaluation(
		gomock.Any(), testEnvironmentID, testUserID, testFeatureID, int32(1), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(&ecdwh.UserEvaluation{
		UserID:         testUserID,
		FeatureID:      testFeatureID,
		FeatureVersion: 1,
		VariationID:    "variation-a",
		Reason:         "TARGET",
		Timestamp:      now - 60,
	}, nil)
	goalWriter.EXPECT().AppendRows(gomock.Any(), gomock.Len(1)).Return(nil, nil)
	key := testEnvironmentID + ":" + retryGoalEventKeyKind + ":" + testEventID
	redisClient.EXPECT().Del(key).Return(nil).Times(1)

	msg := &retryMessage{
		GoalEvent:     newTestGoalEvent(now),
		EnvironmentID: testEnvironmentID,
		RetryCount:    1,
		ID:            testEventID,
		FirstRetryAt:  now - 60,
		RetryAt:       now - 30,
	}
	w.handleNewRetry(context.Background(), msg, key, w.logger)
}

func TestHandleNewRetryRequeuesWhenEvaluationNotFound(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	defer ctrl.Finish()

	now := time.Now().Unix()
	eventStorage := ecdwhmock.NewMockEventStorage(ctrl)
	redisClient := redismock.NewMockClient(ctrl)
	experimentsCache := cachemock.NewMockExperimentsCache(ctrl)
	servingCache := cachemock.NewMockHoldoutGroupCache(ctrl)
	w := newTestGoalEvtWriter(eventStorage, redisClient, experimentsCache)
	w.servingHoldoutCache = servingCache

	experimentsCache.EXPECT().Get(testEnvironmentID).Return(&exproto.Experiments{
		Experiments: []*exproto.Experiment{newTestExperiment(now)},
	}, nil)
	eventStorage.EXPECT().QueryUserEvaluation(
		gomock.Any(), testEnvironmentID, testUserID, testFeatureID, int32(1), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(nil, ecdwh.ErrBQNoResultsFound)
	servingCache.EXPECT().Get(testEnvironmentID).Return(nil, cache.ErrNotFound)
	// The evaluation may still land later, so the retry message must be
	// re-stored exactly once with the incremented retry count.
	key := testEnvironmentID + ":" + retryGoalEventKeyKind + ":" + testEventID
	redisClient.EXPECT().Set(key, gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ string, value interface{}, _ time.Duration) error {
			data, ok := value.([]byte)
			if !ok {
				return errors.New("unexpected value type")
			}
			assert.Contains(t, string(data), `"retryCount":2`)
			assert.Contains(t, string(data), `"pendingLinks":["experiment-1"]`)
			return nil
		},
	).Times(1)

	msg := &retryMessage{
		GoalEvent:     newTestGoalEvent(now),
		EnvironmentID: testEnvironmentID,
		RetryCount:    1,
		ID:            testEventID,
		FirstRetryAt:  now - 60,
		RetryAt:       now - 30,
	}
	w.handleNewRetry(context.Background(), msg, key, w.logger)
}

func TestScanAndProcessVisitsKeysFromEveryScanPage(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	redisClient := redismock.NewMockClient(ctrl)
	w := newTestGoalEvtWriter(nil, redisClient, nil)
	w.locker = NewGoalEventLocker(redisClient, time.Minute)

	redisClient.EXPECT().ScanAll("*:goal_event_retry:*", int64(scanBatchSize), gomock.Any()).DoAndReturn(
		func(_ string, _ int64, fn func([]string) error) error {
			// One page per cluster master.
			if err := fn([]string{testEnvironmentID + ":goal_event_retry:event-1"}); err != nil {
				return err
			}
			return fn([]string{testEnvironmentID + ":goal_event_retry:event-2"})
		})
	// Each key reaches processing; the lock is not acquired, so it stops there.
	redisClient.EXPECT().SetNX(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(false, nil).Times(2)

	w.scanAndProcess(context.Background())
}

func TestScanAndProcessScanError(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	redisClient := redismock.NewMockClient(ctrl)
	w := newTestGoalEvtWriter(nil, redisClient, nil)

	redisClient.EXPECT().ScanAll(gomock.Any(), gomock.Any(), gomock.Any()).Return(errors.New("scan failed"))

	w.scanAndProcess(context.Background())
}
