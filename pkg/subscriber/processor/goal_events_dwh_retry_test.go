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
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachemock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	ecdwh "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	ecdwhmock "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database/mock"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/goalretry"
	epproto "github.com/bucketeer-io/bucketeer/v2/proto/eventpersisterdwh"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

// evalResult is the result of a mocked script.
func evalResult(err error) *goredis.Cmd {
	cmd := goredis.NewCmd(context.Background())
	if err != nil {
		cmd.SetErr(err)
		return cmd
	}
	cmd.SetVal(int64(1))
	return cmd
}

// storedRetryData returns the event from the arguments of the script that
// stores it: member, retry time, event, TTL and TTL of the index.
func storedRetryData(t *testing.T, args []interface{}) []byte {
	t.Helper()
	require.Len(t, args, 5)
	data, ok := args[2].([]byte)
	require.True(t, ok)
	return data
}

// fakeGoalRows is a goal_event table that records the rows appended to it.
type fakeGoalRows struct {
	mu       sync.Mutex
	ids      []string
	onAppend func()
}

func (f *fakeGoalRows) AppendRows(_ context.Context, rows []*epproto.GoalEvent) (map[string]bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, row := range rows {
		f.ids = append(f.ids, row.Id)
	}
	if f.onAppend != nil {
		f.onAppend()
	}
	return nil, nil
}

// failingRedis fails the commands of the given keys. When onlyEnv is set, the
// events of the other environments look locked by another pod.
type failingRedis struct {
	redisv3.Client
	close     func()
	failIndex string
	failGet   string
	onlyEnv   string
	mu        sync.Mutex
	indexes   []string
}

var errRedis = errors.New("redis is down")

func (f *failingRedis) ZRangeByScoreWithScores(
	ctx context.Context, key, min, max string, count int64,
) ([]goredis.Z, error) {
	f.mu.Lock()
	f.indexes = append(f.indexes, key)
	f.mu.Unlock()
	if key == f.failIndex {
		return nil, errRedis
	}
	return f.Client.ZRangeByScoreWithScores(ctx, key, min, max, count)
}

func (f *failingRedis) Get(key string) ([]byte, error) {
	if key == f.failGet {
		return nil, errRedis
	}
	return f.Client.Get(key)
}

func (f *failingRedis) SetNX(
	ctx context.Context, key string, value interface{}, expiration time.Duration,
) (bool, error) {
	if f.onlyEnv != "" && !strings.HasPrefix(key, f.onlyEnv+":") {
		return false, nil
	}
	return f.Client.SetNX(ctx, key, value, expiration)
}

func retryIndexKey(partition int) string {
	return fmt.Sprintf("{goal_retry:%02d}:index", partition)
}

func indexKeyOf(key goalretry.Key) string {
	return key.String()[:len("{goal_retry:00}")] + ":index"
}

// retryPod is one pod that runs the retry processor.
type retryPod struct {
	*goalEvtWriter
	redis *failingRedis
	rows  *fakeGoalRows
	logs  *observer.ObservedLogs
}

func newRetryPod(t *testing.T, addr string, mode redisv3.RedisMode, rows *fakeGoalRows) *retryPod {
	t.Helper()
	client, err := redisv3.NewClient(addr, redisv3.WithRedisMode(mode))
	require.NoError(t, err)
	// The client can only be closed once
	redis := &failingRedis{Client: client, close: sync.OnceFunc(func() { _ = client.Close() })}
	t.Cleanup(redis.close)
	core, logs := observer.New(zapcore.WarnLevel)
	w := newTestGoalEvtWriter(nil, nil, nil)
	w.redisClient = redis
	w.locker = NewGoalEventLocker(redis, time.Minute)
	w.writer = rows
	w.logger = zap.New(core)
	return &retryPod{goalEvtWriter: w, redis: redis, rows: rows, logs: logs}
}

func newMiniredisPod(t *testing.T) (*miniredis.Miniredis, *retryPod) {
	t.Helper()
	mr := miniredis.RunT(t)
	return mr, newRetryPod(t, mr.Addr(), redisv3.RedisModeStandalone, &fakeGoalRows{})
}

// withoutEvaluation makes the pod find an experiment but no evaluation, so
// an event is scheduled again.
func (p *retryPod) withoutEvaluation(t *testing.T) {
	t.Helper()
	ctrl := gomock.NewController(t)
	experiments := cachemock.NewMockExperimentsCache(ctrl)
	experiments.EXPECT().Get(gomock.Any()).Return(&exproto.Experiments{
		Experiments: []*exproto.Experiment{newTestExperiment(time.Now().Unix())},
	}, nil).AnyTimes()
	serving := cachemock.NewMockHoldoutGroupCache(ctrl)
	serving.EXPECT().Get(gomock.Any()).Return(nil, cache.ErrNotFound).AnyTimes()
	storage := ecdwhmock.NewMockEventStorage(ctrl)
	storage.EXPECT().QueryUserEvaluation(
		gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(nil, ecdwh.ErrBQNoResultsFound).AnyTimes()
	p.cache = experiments
	p.servingHoldoutCache = serving
	p.eventStorage = storage
}

// failedBatch is a message with one row to write again: it is done after one
// attempt.
func failedBatch(environmentID, eventID string, retryAt int64) *retryMessage {
	now := time.Now().Unix()
	return &retryMessage{
		GoalEvent:     newTestGoalEvent(now),
		EnvironmentID: environmentID,
		ID:            eventID,
		FirstRetryAt:  now - 60,
		RetryAt:       retryAt,
		FailedEvents:  []*epproto.GoalEvent{{Id: eventID}},
	}
}

func pendingRetry(environmentID, eventID string, retryAt int64) *retryMessage {
	msg := failedBatch(environmentID, eventID, retryAt)
	msg.FailedEvents = nil
	msg.PendingLinks = []string{"experiment-1"}
	return msg
}

func (p *retryPod) store(t *testing.T, msg *retryMessage, ttl time.Duration) goalretry.Key {
	t.Helper()
	key := goalretry.NewKey(msg.EnvironmentID, msg.ID)
	data, err := json.Marshal(msg)
	require.NoError(t, err)
	require.NoError(t, goalretry.Store(context.Background(), p.redisClient, key, data, msg.RetryAt, ttl, time.Hour))
	return key
}

func (p *retryPod) message(t *testing.T, key string) *retryMessage {
	t.Helper()
	data, err := p.redisClient.Get(key)
	require.NoError(t, err)
	msg := &retryMessage{}
	require.NoError(t, json.Unmarshal(data, msg))
	return msg
}

func TestProcessDueRetriesReadsEveryPartitionFromAnyStart(t *testing.T) {
	t.Parallel()
	for start := range goalretry.PartitionCount {
		_, pod := newMiniredisPod(t)
		pod.processDueRetries(context.Background(), start)
		var want []string
		for i := range goalretry.PartitionCount {
			want = append(want, retryIndexKey((start+i)%goalretry.PartitionCount))
		}
		assert.Equal(t, want, pod.redis.indexes)
	}
}

func TestProcessDueRetriesProcessesOnlyDueEvents(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	now := time.Now().Unix()
	pod.store(t, failedBatch("env", "due", now-1), time.Hour)
	pod.store(t, failedBatch("", "empty-env", now-1), time.Hour)
	later := pod.store(t, failedBatch("env", "later", now+600), time.Hour)

	pod.processDueRetries(context.Background(), 0)

	assert.ElementsMatch(t, []string{"due", "empty-env"}, pod.rows.ids)
	// The events that are done leave nothing behind, not even their locks
	assert.ElementsMatch(t, []string{later.String(), indexKeyOf(later)}, mr.Keys())
	assert.Empty(t, pod.logs.All())
}

func TestProcessDueRetriesWithMoreEventsThanAPage(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	now := time.Now().Unix()
	// All the events are in one partition. The first page is locked by
	// another pod.
	var ids []string
	partition := indexKeyOf(goalretry.NewKey("env", "event-0"))
	for i := 0; len(ids) < 2*retryPageSize+50; i++ {
		id := fmt.Sprintf("event-%d", i)
		if indexKeyOf(goalretry.NewKey("env", id)) == partition {
			ids = append(ids, id)
		}
	}
	for i, id := range ids {
		pod.store(t, failedBatch("env", id, now-1000+int64(i)), time.Hour)
		if i < retryPageSize {
			require.NoError(t, mr.Set("env:goal_event_lock:"+id, "another-pod"))
		}
	}

	pod.processDueRetries(context.Background(), 0)

	assert.ElementsMatch(t, ids[retryPageSize:], pod.rows.ids)
	members, err := mr.ZMembers(partition)
	require.NoError(t, err)
	assert.Len(t, members, retryPageSize)
}

func TestProcessDueRetriesConcurrentPods(t *testing.T) {
	t.Parallel()
	mr := miniredis.RunT(t)
	rows := &fakeGoalRows{}
	pods := []*retryPod{
		newRetryPod(t, mr.Addr(), redisv3.RedisModeStandalone, rows),
		newRetryPod(t, mr.Addr(), redisv3.RedisModeStandalone, rows),
	}
	var ids []string
	for i := range 300 {
		id := fmt.Sprintf("event-%d", i)
		ids = append(ids, id)
		pods[0].store(t, failedBatch("env", id, time.Now().Unix()-1), time.Hour)
	}

	var wg sync.WaitGroup
	for _, pod := range pods {
		wg.Go(func() { pod.processDueRetries(context.Background(), 0) })
	}
	wg.Wait()

	assert.ElementsMatch(t, ids, rows.ids)
	assert.Empty(t, mr.Keys())
}

func TestProcessRetryKeyRescheduledByAnotherPod(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	// The index was read before another pod scheduled the event again
	key := pod.store(t, failedBatch("env", "event-1", time.Now().Unix()+600), time.Hour)
	before := mr.Dump()

	pod.processRetryKey(context.Background(), key)

	assert.Empty(t, pod.rows.ids)
	assert.Equal(t, before, mr.Dump())
}

func TestProcessDueRetriesReschedules(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	pod.withoutEvaluation(t)
	now := time.Now().Unix()
	key := pod.store(t, pendingRetry("env", "event-1", now-1), time.Hour)

	pod.processDueRetries(context.Background(), 0)

	msg := pod.message(t, key.String())
	assert.Equal(t, 1, msg.RetryCount)
	assert.Greater(t, msg.RetryAt, now)
	score, err := mr.ZScore(indexKeyOf(key), "env:event-1")
	require.NoError(t, err)
	assert.Equal(t, float64(msg.RetryAt), score)
	// The event does not live longer because of the retry
	assert.LessOrEqual(t, mr.TTL(key.String()), time.Hour-time.Minute)
}

// The event is in the partition that its ID had before the number of
// partitions was increased.
func TestProcessDueRetriesKeepsTheEventInItsPartition(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	pod.withoutEvaluation(t)
	now := time.Now().Unix()
	current := goalretry.NewKey("env", "event-1").String()
	old := 0
	if current == "{goal_retry:00}:env:event-1" {
		old = 1
	}
	oldKey := fmt.Sprintf("{goal_retry:%02d}:env:event-1", old)
	data, err := json.Marshal(pendingRetry("env", "event-1", now-1))
	require.NoError(t, err)
	require.NoError(t, mr.Set(oldKey, string(data)))
	_, err = mr.ZAdd(retryIndexKey(old), float64(now-1), "env:event-1")
	require.NoError(t, err)

	pod.processDueRetries(context.Background(), 0)

	assert.Equal(t, 1, pod.message(t, oldKey).RetryCount)
	assert.False(t, mr.Exists(current))
}

func TestProcessDueRetriesRemovesExpiredEventFromIndex(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	pod.store(t, failedBatch("env", "event-1", time.Now().Unix()-1), time.Second)
	mr.FastForward(2 * time.Second)

	pod.processDueRetries(context.Background(), 0)

	assert.Empty(t, pod.rows.ids)
	assert.Empty(t, mr.Keys())
	assert.Empty(t, pod.logs.All())
}

func TestProcessDueRetriesRemovesMalformedIndexEntry(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	_, err := mr.ZAdd(retryIndexKey(3), 1, "malformed")
	require.NoError(t, err)

	pod.processDueRetries(context.Background(), 0)

	assert.Empty(t, mr.Keys())
	assert.Equal(t, 1, pod.logs.Len())
}

func TestProcessDueRetriesKeepsTheEventWhenGetFails(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	key := pod.store(t, failedBatch("env", "event-1", time.Now().Unix()-1), time.Hour)
	pod.redis.failGet = key.String()

	pod.processDueRetries(context.Background(), 0)

	assert.Empty(t, pod.rows.ids)
	assert.ElementsMatch(t, []string{key.String(), indexKeyOf(key)}, mr.Keys())
	assert.Equal(t, 1, pod.logs.FilterMessage("Redis GET failed").Len())
}

func TestProcessDueRetriesWhenAPartitionFails(t *testing.T) {
	t.Parallel()
	_, pod := newMiniredisPod(t)
	var want []string
	failed := indexKeyOf(goalretry.NewKey("env", "event-0"))
	for i := range 100 {
		id := fmt.Sprintf("event-%d", i)
		key := pod.store(t, failedBatch("env", id, time.Now().Unix()-1), time.Hour)
		if indexKeyOf(key) != failed {
			want = append(want, id)
		}
	}
	pod.redis.failIndex = failed

	// The partition that fails is also tried first
	for partition := range goalretry.PartitionCount {
		if retryIndexKey(partition) == failed {
			pod.processDueRetries(context.Background(), partition)
		}
	}

	assert.ElementsMatch(t, want, pod.rows.ids)
	assert.Equal(t, 1, pod.logs.FilterMessage("Failed to read the goal retry index").Len())
}

func TestProcessDueRetriesOnShutdown(t *testing.T) {
	t.Parallel()
	t.Run("stops after the event in progress", func(t *testing.T) {
		t.Parallel()
		_, pod := newMiniredisPod(t)
		for i := range 50 {
			pod.store(t, failedBatch("env", fmt.Sprintf("event-%d", i), time.Now().Unix()-1), time.Hour)
		}
		ctx, cancel := context.WithCancel(context.Background())
		pod.rows.onAppend = cancel

		pod.processDueRetries(ctx, 0)

		require.Len(t, pod.rows.ids, 1)
		// The event in progress is finished
		_, err := pod.redisClient.Get(goalretry.NewKey("env", pod.rows.ids[0]).String())
		assert.ErrorIs(t, err, redisv3.ErrNil)
		assert.Empty(t, pod.logs.All())
	})
	t.Run("does not log an error when the client is closed", func(t *testing.T) {
		t.Parallel()
		_, pod := newMiniredisPod(t)
		key := pod.store(t, failedBatch("env", "event-1", time.Now().Unix()-1), time.Hour)
		pod.redis.close()

		pod.processDueRetries(context.Background(), 0)
		pod.processRetryKey(context.Background(), key)

		assert.Empty(t, pod.logs.All())
	})
}

func TestStoreRetryMessageWithLittleTimeLeft(t *testing.T) {
	t.Parallel()
	mr, pod := newMiniredisPod(t)
	msg := pendingRetry("env", "event-1", 0)
	// Less than a second of the retry period is left
	msg.FirstRetryAt = time.Now().Unix() - 60
	pod.maxRetryGoalEventPeriod = time.Since(time.Unix(msg.FirstRetryAt, 0)) + 500*time.Millisecond
	pod.retryGoalEventInterval = time.Second
	key := goalretry.NewKey("env", "event-1")

	require.NoError(t, pod.storeRetryMessage(context.Background(), key, msg))

	ttl := mr.TTL(key.String())
	assert.Positive(t, ttl)
	assert.LessOrEqual(t, ttl, 500*time.Millisecond)
	assert.Greater(t, mr.TTL(indexKeyOf(key)), pod.maxRetryGoalEventPeriod)
}

// TestClusterGoalRetryIntegration stores, reads, reschedules, removes and
// expires retries in a real Redis cluster. miniredis accepts a script whose
// keys are in different slots, and a cluster rejects it.
//
// Skipped unless REDIS_CLUSTER_ADDR points at a cluster node, e.g.:
//
//	docker run -d --rm --name bkt-redis-cluster -e IP=0.0.0.0 \
//	  -p 7000-7005:7000-7005 grokzen/redis-cluster:7.0.10
//	REDIS_CLUSTER_ADDR=localhost:7000 go test ./pkg/subscriber/processor/ \
//	  -run TestClusterGoalRetryIntegration -v -count=1
func TestClusterGoalRetryIntegration(t *testing.T) {
	addr := os.Getenv("REDIS_CLUSTER_ADDR")
	if addr == "" {
		t.Skip("REDIS_CLUSTER_ADDR not set; skipping real-cluster integration test")
	}
	ctx := context.Background()
	rows := &fakeGoalRows{}
	pods := []*retryPod{
		newRetryPod(t, addr, redisv3.RedisModeCluster, rows),
		newRetryPod(t, addr, redisv3.RedisModeCluster, rows),
	}
	pod := pods[0]
	environmentID := fmt.Sprintf("goal-retry-it-%d", time.Now().UnixNano())
	// The cluster can have retries of other runs, which must stay untouched
	for _, p := range pods {
		p.redis.onlyEnv = environmentID
	}
	other := pod.store(t, failedBatch(environmentID+"-other", "event-1", time.Now().Unix()-1), time.Hour)
	t.Cleanup(func() { _ = goalretry.Delete(ctx, pod.redisClient, other) })
	// indexed returns the events of this run that are in an index.
	indexed := func() []goalretry.Key {
		var keys []goalretry.Key
		for partition := range goalretry.PartitionCount {
			require.NoError(t, goalretry.ForEach(ctx, pod.redisClient, partition, 100, func(key goalretry.Key) error {
				if env, _, _ := key.IDs(); env == environmentID {
					keys = append(keys, key)
				}
				return nil
			}))
		}
		return keys
	}
	t.Cleanup(func() {
		for _, key := range indexed() {
			_ = goalretry.Delete(ctx, pod.redisClient, key)
		}
	})
	now := time.Now().Unix()

	// Enough events to use every partition, so every master
	var ids []string
	for i := range 200 {
		id := fmt.Sprintf("event-%d", i)
		ids = append(ids, id)
		pod.store(t, failedBatch(environmentID, id, now-1), time.Hour)
	}
	require.Len(t, indexed(), len(ids))
	masters := make(map[int]struct{})
	for _, key := range indexed() {
		// The slots are split evenly between the 3 masters of the image
		masters[redisv3.HashSlot(key.String())*3/redisv3.RedisClusterSlots] = struct{}{}
	}
	assert.Len(t, masters, 3)

	// Read and remove, with two pods
	var wg sync.WaitGroup
	for i, p := range pods {
		wg.Go(func() { p.processDueRetries(ctx, i) })
	}
	wg.Wait()
	slices.Sort(ids)
	slices.Sort(rows.ids)
	assert.Equal(t, ids, rows.ids)
	assert.Empty(t, indexed())

	// Reschedule
	pod.withoutEvaluation(t)
	key := pod.store(t, pendingRetry(environmentID, "pending", now-1), time.Hour)
	pod.processDueRetries(ctx, 0)
	msg := pod.message(t, key.String())
	assert.Equal(t, 1, msg.RetryCount)
	assert.Greater(t, msg.RetryAt, now)
	assert.Equal(t, []goalretry.Key{key}, indexed())
	require.NoError(t, goalretry.Delete(ctx, pod.redisClient, key))
	assert.Empty(t, indexed())

	// Expire
	key = pod.store(t, failedBatch(environmentID, "expired", now-1), 50*time.Millisecond)
	require.Eventually(t, func() bool {
		_, err := pod.redisClient.Get(key.String())
		return errors.Is(err, redisv3.ErrNil)
	}, 5*time.Second, 20*time.Millisecond)
	assert.Equal(t, []goalretry.Key{key}, indexed())
	pod.processDueRetries(ctx, 0)
	assert.Empty(t, indexed())
	assert.NotContains(t, rows.ids, "expired")
	assert.Zero(t, pod.message(t, other.String()).RetryCount)

	for _, p := range pods {
		assert.Empty(t, p.logs.All())
	}
}
