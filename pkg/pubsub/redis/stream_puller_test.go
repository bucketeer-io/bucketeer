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

package redis

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/puller"
	v3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	redismock "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3/mock"
	domaineventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

const (
	pullerTestTopic   = "topic"
	pullerTestGroup   = "group"
	pullerTestTimeout = 5 * time.Second
	// How long to wait to be confident that nothing else is delivered.
	pullerTestQuiet = 300 * time.Millisecond
)

// startPuller runs Pull in the background and returns a channel of received
// message IDs (the published event's ID, decoded from the payload).
// It blocks until the consumer group exists on partition 0 so the caller can
// publish "after group creation" deterministically.
func startPuller(
	ctx context.Context,
	t *testing.T,
	client v3.Client,
	subscription string,
	opts ...StreamPullerOption,
) (<-chan string, <-chan error) {
	t.Helper()
	received := make(chan string, 100)
	opts = append([]StreamPullerOption{
		WithStreamPullerPartitionCount(1),
		WithStreamPullerBlockTime(50 * time.Millisecond),
	}, opts...)
	p := NewStreamPuller(client, subscription, pullerTestTopic, opts...)
	errCh := make(chan error, 1)
	go func() {
		errCh <- p.Pull(ctx, func(_ context.Context, msg *puller.Message) {
			msg.Ack()
			event := &domaineventproto.Event{}
			if err := proto.Unmarshal(msg.Data, event); err != nil {
				received <- "unmarshal error: " + err.Error()
				return
			}
			received <- event.Id
		})
	}()
	require.Eventually(t, func() bool {
		groups, err := client.XInfoGroups(ctx, testStreamKey(pullerTestTopic, 0))
		if err != nil {
			return false
		}
		for _, g := range groups {
			if g.Name == subscription {
				return true
			}
		}
		return false
	}, pullerTestTimeout, 10*time.Millisecond, "consumer group was not created")
	return received, errCh
}

func collect(t *testing.T, received <-chan string, n int) []string {
	t.Helper()
	ids := make([]string, 0, n)
	deadline := time.After(pullerTestTimeout)
	for len(ids) < n {
		select {
		case id := <-received:
			ids = append(ids, id)
		case <-deadline:
			t.Fatalf("expected %d messages, got %d: %v", n, len(ids), ids)
		}
	}
	return ids
}

func assertQuiet(t *testing.T, received <-chan string) {
	t.Helper()
	select {
	case id := <-received:
		t.Fatalf("unexpected extra message delivered: %s", id)
	case <-time.After(pullerTestQuiet):
	}
}

// A new consumer group must start at the stream tail: messages published
// before the group existed are never delivered, messages published after it
// are. This is the Google Pub/Sub behaviour for a new subscription and is what
// stops a re-pointed processor from replaying the whole retained stream.
func TestStreamPullerNewGroupStartsAtTail(t *testing.T) {
	t.Parallel()
	_, client := newTestRedis(t)
	pub := NewStreamPublisher(client, pullerTestTopic, WithStreamPublisherPartitionCount(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	for i := 0; i < 3; i++ {
		require.NoError(t, pub.Publish(ctx, testEvent(fmt.Sprintf("old-%d", i))))
	}

	received, errCh := startPuller(ctx, t, client, pullerTestGroup)

	require.NoError(t, pub.Publish(ctx, testEvent("new-0")))
	require.NoError(t, pub.Publish(ctx, testEvent("new-1")))

	assert.ElementsMatch(t, []string{"new-0", "new-1"}, collect(t, received, 2))
	assertQuiet(t, received)

	cancel()
	select {
	case err := <-errCh:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(pullerTestTimeout):
		t.Fatal("Pull did not return after cancel")
	}
}

// An existing consumer group is left untouched, so an operator can pre-create
// a group at any position (for example "0" to replay, or "$" ahead of a
// deployment) and the puller will honour it.
func TestStreamPullerKeepsExistingGroup(t *testing.T) {
	t.Parallel()
	_, client := newTestRedis(t)
	pub := NewStreamPublisher(client, pullerTestTopic, WithStreamPublisherPartitionCount(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	for i := 0; i < 3; i++ {
		require.NoError(t, pub.Publish(ctx, testEvent(fmt.Sprintf("old-%d", i))))
	}
	// Pre-created at "0": the whole history is wanted.
	require.NoError(t, client.XGroupCreateMkStream(testStreamKey(pullerTestTopic, 0), pullerTestGroup, "0"))

	received, _ := startPuller(ctx, t, client, pullerTestGroup)
	require.NoError(t, pub.Publish(ctx, testEvent("new-0")))

	assert.ElementsMatch(t, []string{"old-0", "old-1", "old-2", "new-0"}, collect(t, received, 4))
	assertQuiet(t, received)
}

// Two independent groups on the same stream each start from their own
// creation point, so adding a second consumer never replays into it.
func TestStreamPullerSecondGroupDoesNotReplay(t *testing.T) {
	t.Parallel()
	_, client := newTestRedis(t)
	pub := NewStreamPublisher(client, pullerTestTopic, WithStreamPublisherPartitionCount(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	first, _ := startPuller(ctx, t, client, "first")
	for i := 0; i < 3; i++ {
		require.NoError(t, pub.Publish(ctx, testEvent(fmt.Sprintf("a-%d", i))))
	}
	assert.ElementsMatch(t, []string{"a-0", "a-1", "a-2"}, collect(t, first, 3))

	second, _ := startPuller(ctx, t, client, "second")
	require.NoError(t, pub.Publish(ctx, testEvent("b-0")))

	assert.Equal(t, []string{"b-0"}, collect(t, second, 1))
	assertQuiet(t, second)
	assert.Equal(t, []string{"b-0"}, collect(t, first, 1))
}

// The group is created with "$" on every partition, and not re-created when
// it already exists.
func TestStreamPullerCreatesGroupsAtTail(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	client := redismock.NewMockClient(ctrl)
	const partitions = 3
	for partition := 0; partition < partitions; partition++ {
		key := testStreamKey(pullerTestTopic, partition)
		if partition == 1 {
			// Existing group on this partition: must not be recreated.
			client.EXPECT().Exists(key).Return(int64(1), nil)
			client.EXPECT().XInfoGroups(gomock.Any(), key).
				Return([]goredis.XInfoGroup{{Name: pullerTestGroup}}, nil)
			continue
		}
		gomock.InOrder(
			client.EXPECT().Exists(key).Return(int64(0), nil),
			client.EXPECT().XGroupCreateMkStream(key, pullerTestGroup, "$").Return(nil),
			// Read back the created group's position.
			client.EXPECT().Exists(key).Return(int64(1), nil),
			client.EXPECT().XInfoGroups(gomock.Any(), key).
				Return([]goredis.XInfoGroup{{Name: pullerTestGroup, LastDeliveredID: "0-0"}}, nil),
		)
	}
	// Stop the read loop at the first read.
	client.EXPECT().XReadGroup(
		gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(nil, context.Canceled).AnyTimes()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := NewStreamPuller(client, pullerTestGroup, pullerTestTopic,
		WithStreamPullerPartitionCount(partitions),
	)
	err := p.Pull(ctx, func(context.Context, *puller.Message) {})
	assert.ErrorIs(t, err, context.Canceled)
}

// If Redis loses its data (for example it restarts empty), the consumer group
// is gone. The puller must recreate it and deliver what was published since,
// instead of retrying the failing read forever.
func TestStreamPullerRecreatesGroupAfterRedisDataLoss(t *testing.T) {
	t.Parallel()
	mr, client := newTestRedis(t)
	// Entry IDs come from the server clock. Move it forward across the restart
	// so the new entries sort after the ones read before it, as in production.
	now := time.Now()
	mr.SetTime(now)
	pub := NewStreamPublisher(client, pullerTestTopic, WithStreamPublisherPartitionCount(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	received, _ := startPuller(ctx, t, client, pullerTestGroup)
	require.NoError(t, pub.Publish(ctx, testEvent("before")))
	assert.Equal(t, []string{"before"}, collect(t, received, 1))

	mr.FlushAll()
	mr.SetTime(now.Add(time.Second))
	// Published while the group does not exist.
	require.NoError(t, pub.Publish(ctx, testEvent("during")))
	assert.Equal(t, []string{"during"}, collect(t, received, 1))

	require.NoError(t, pub.Publish(ctx, testEvent("after")))
	assert.Equal(t, []string{"after"}, collect(t, received, 1))
	assertQuiet(t, received)
}

// A partition the puller has never read from is recreated where the group was
// created, so entries published there while the group was missing are not lost.
func TestStreamPullerRecreatesUnreadPartition(t *testing.T) {
	t.Parallel()
	mr, client := newTestRedis(t)
	now := time.Now()
	mr.SetTime(now)
	const partitions = 2
	pub := NewStreamPublisher(client, pullerTestTopic, WithStreamPublisherPartitionCount(partitions))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	received, _ := startPuller(ctx, t, client, pullerTestGroup, WithStreamPullerPartitionCount(partitions))
	before := eventIDOnPartition(t, "before", 0, partitions)
	require.NoError(t, pub.Publish(ctx, testEvent(before)))
	assert.Equal(t, []string{before}, collect(t, received, 1))

	mr.FlushAll()
	mr.SetTime(now.Add(time.Second))
	// Partition 1 was never read before the data loss.
	during := eventIDOnPartition(t, "during", 1, partitions)
	require.NoError(t, pub.Publish(ctx, testEvent(during)))
	assert.Equal(t, []string{during}, collect(t, received, 1))
	assertQuiet(t, received)
}

// If only the group is lost and the stream keeps its entries (for example a
// failover to a node without the group), the recreated group resumes after the
// last entry read: nothing published meanwhile is lost and nothing is replayed.
func TestStreamPullerRecreatedGroupResumesAfterLastRead(t *testing.T) {
	t.Parallel()
	_, client := newTestRedis(t)
	pub := NewStreamPublisher(client, pullerTestTopic, WithStreamPublisherPartitionCount(1))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	received, _ := startPuller(ctx, t, client, pullerTestGroup)
	require.NoError(t, pub.Publish(ctx, testEvent("old-0")))
	require.NoError(t, pub.Publish(ctx, testEvent("old-1")))
	assert.ElementsMatch(t, []string{"old-0", "old-1"}, collect(t, received, 2))

	require.NoError(t, client.XGroupDestroy(ctx, testStreamKey(pullerTestTopic, 0), pullerTestGroup))
	require.NoError(t, pub.Publish(ctx, testEvent("during")))

	assert.Equal(t, []string{"during"}, collect(t, received, 1))
	assertQuiet(t, received)
}

// eventIDOnPartition returns an event ID with the given prefix that the
// publisher routes to the given partition.
func eventIDOnPartition(t *testing.T, prefix string, partition, partitions int) string {
	t.Helper()
	pub := NewStreamPublisher(nil, pullerTestTopic, WithStreamPublisherPartitionCount(partitions)).(*StreamPublisher)
	for i := 0; i < 1000; i++ {
		id := fmt.Sprintf("%s-%d", prefix, i)
		if pub.calculatePartition(id) == partition {
			return id
		}
	}
	t.Fatalf("no event ID with prefix %q routes to partition %d", prefix, partition)
	return ""
}

// redisError mimics an error reply from the Redis server.
type redisError string

func (e redisError) Error() string { return string(e) }
func (redisError) RedisError()     {}

func noGroupError(key string) error {
	return redisError("NOGROUP No such key '" + key + "' or consumer group '" + pullerTestGroup + "'")
}

// A NOGROUP read recreates the group at the position recorded when it was
// found, then reads again without waiting.
func TestStreamPullerRecreatesGroupOnNoGroup(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	client := redismock.NewMockClient(ctrl)
	key := testStreamKey(pullerTestTopic, 0)
	group := []goredis.XInfoGroup{{Name: pullerTestGroup, LastDeliveredID: "5-0"}}

	gomock.InOrder(
		// Pull start: the group exists.
		client.EXPECT().Exists(key).Return(int64(1), nil),
		client.EXPECT().XInfoGroups(gomock.Any(), key).Return(group, nil),
		// The group disappears.
		client.EXPECT().XReadGroup(
			gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, noGroupError(key)),
		client.EXPECT().Exists(key).Return(int64(0), nil),
		client.EXPECT().XGroupCreateMkStream(key, pullerTestGroup, "5-0").Return(nil),
		// Stop the read loop.
		client.EXPECT().XReadGroup(
			gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, context.Canceled),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := NewStreamPuller(client, pullerTestGroup, pullerTestTopic,
		WithStreamPullerPartitionCount(1),
	)
	err := p.Pull(ctx, func(context.Context, *puller.Message) {})
	assert.ErrorIs(t, err, context.Canceled)
}

// If the group exists but reads still fail with NOGROUP, nothing is recreated
// and the loop backs off instead of spinning.
func TestStreamPullerBacksOffWhenGroupExists(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	client := redismock.NewMockClient(ctrl)
	key := testStreamKey(pullerTestTopic, 0)
	group := []goredis.XInfoGroup{{Name: pullerTestGroup, LastDeliveredID: "5-0"}}
	var firstRead time.Time

	gomock.InOrder(
		client.EXPECT().Exists(key).Return(int64(1), nil),
		client.EXPECT().XInfoGroups(gomock.Any(), key).Return(group, nil),
		client.EXPECT().XReadGroup(
			gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).DoAndReturn(func(context.Context, string, string, []string, int64, time.Duration) ([]goredis.XStream, error) {
			firstRead = time.Now()
			return nil, noGroupError(key)
		}),
		client.EXPECT().Exists(key).Return(int64(1), nil),
		client.EXPECT().XInfoGroups(gomock.Any(), key).Return(group, nil),
		client.EXPECT().XReadGroup(
			gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).DoAndReturn(func(context.Context, string, string, []string, int64, time.Duration) ([]goredis.XStream, error) {
			assert.GreaterOrEqual(t, time.Since(firstRead), defaultBackoff)
			return nil, context.Canceled
		}),
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := NewStreamPuller(client, pullerTestGroup, pullerTestTopic,
		WithStreamPullerPartitionCount(1),
	)
	err := p.Pull(ctx, func(context.Context, *puller.Message) {})
	assert.ErrorIs(t, err, context.Canceled)
}

// On shutdown the subscription is deleted after the puller is cancelled, which
// can fail an in-flight read with NOGROUP. The group must not be recreated.
func TestStreamPullerDoesNotRecreateGroupAfterCancel(t *testing.T) {
	t.Parallel()
	ctrl := gomock.NewController(t)
	client := redismock.NewMockClient(ctrl)
	key := testStreamKey(pullerTestTopic, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client.EXPECT().Exists(key).Return(int64(1), nil)
	client.EXPECT().XInfoGroups(gomock.Any(), key).
		Return([]goredis.XInfoGroup{{Name: pullerTestGroup}}, nil)
	client.EXPECT().XReadGroup(
		gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
	).DoAndReturn(func(context.Context, string, string, []string, int64, time.Duration) ([]goredis.XStream, error) {
		cancel()
		return nil, noGroupError(key)
	})
	// No XGroupCreateMkStream is expected.

	p := NewStreamPuller(client, pullerTestGroup, pullerTestTopic,
		WithStreamPullerPartitionCount(1),
	)
	err := p.Pull(ctx, func(context.Context, *puller.Message) {})
	assert.ErrorIs(t, err, context.Canceled)
}

// A NOGROUP read must not create the group when the lookup cannot tell whether
// it exists, when Pull is cancelled during the lookup, or when another consumer
// created it first. With nothing created, the loop backs off.
func TestStreamPullerNoGroupWithoutRecreation(t *testing.T) {
	t.Parallel()
	key := testStreamKey(pullerTestTopic, 0)
	group := []goredis.XInfoGroup{{Name: pullerTestGroup, LastDeliveredID: "5-0"}}

	patterns := []struct {
		desc string
		// lookup sets the calls that follow the NOGROUP read.
		lookup      func(client *redismock.MockClient, cancel context.CancelFunc) []any
		wantBackoff bool
	}{
		{
			desc: "lookup fails",
			lookup: func(client *redismock.MockClient, _ context.CancelFunc) []any {
				return []any{
					client.EXPECT().Exists(key).Return(int64(1), nil),
					client.EXPECT().XInfoGroups(gomock.Any(), key).Return(nil, errors.New("i/o timeout")),
				}
			},
			wantBackoff: true,
		},
		{
			desc: "cancelled during lookup, lookup fails",
			lookup: func(client *redismock.MockClient, cancel context.CancelFunc) []any {
				return []any{
					client.EXPECT().Exists(key).Return(int64(1), nil),
					client.EXPECT().XInfoGroups(gomock.Any(), key).
						DoAndReturn(func(context.Context, string) ([]goredis.XInfoGroup, error) {
							cancel()
							return nil, context.Canceled
						}),
				}
			},
		},
		{
			desc: "cancelled during lookup, group is gone",
			lookup: func(client *redismock.MockClient, cancel context.CancelFunc) []any {
				return []any{
					client.EXPECT().Exists(key).Return(int64(1), nil),
					client.EXPECT().XInfoGroups(gomock.Any(), key).
						DoAndReturn(func(context.Context, string) ([]goredis.XInfoGroup, error) {
							cancel()
							return nil, nil
						}),
				}
			},
		},
		{
			desc: "another consumer created the group first",
			lookup: func(client *redismock.MockClient, _ context.CancelFunc) []any {
				return []any{
					client.EXPECT().Exists(key).Return(int64(0), nil),
					client.EXPECT().XGroupCreateMkStream(key, pullerTestGroup, "5-0").
						Return(redisError("BUSYGROUP Consumer Group name already exists")),
				}
			},
			wantBackoff: true,
		},
	}
	for _, pt := range patterns {
		t.Run(pt.desc, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			client := redismock.NewMockClient(ctrl)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var firstRead time.Time

			calls := []any{
				// Pull start: the group exists.
				client.EXPECT().Exists(key).Return(int64(1), nil),
				client.EXPECT().XInfoGroups(gomock.Any(), key).Return(group, nil),
				client.EXPECT().XReadGroup(
					gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).DoAndReturn(func(context.Context, string, string, []string, int64, time.Duration) ([]goredis.XStream, error) {
					firstRead = time.Now()
					return nil, noGroupError(key)
				}),
			}
			calls = append(calls, pt.lookup(client, cancel)...)
			if pt.wantBackoff {
				calls = append(calls, client.EXPECT().XReadGroup(
					gomock.Any(), pullerTestGroup, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).DoAndReturn(func(context.Context, string, string, []string, int64, time.Duration) ([]goredis.XStream, error) {
					assert.GreaterOrEqual(t, time.Since(firstRead), defaultBackoff)
					return nil, context.Canceled
				}))
			}
			gomock.InOrder(calls...)
			// No XGroupCreateMkStream is expected unless the pattern sets it.

			p := NewStreamPuller(client, pullerTestGroup, pullerTestTopic,
				WithStreamPullerPartitionCount(1),
			)
			err := p.Pull(ctx, func(context.Context, *puller.Message) {})
			assert.ErrorIs(t, err, context.Canceled)
		})
	}
}

// racingClient is a real Redis client where another consumer recreates the
// group between the puller's lookup and its create, once the race is armed.
type racingClient struct {
	v3.Client
	group string
	armed atomic.Bool
	mu    sync.Mutex
	reads []time.Time
	// lostAt and readsAtLoss record when the race fired.
	lostAt      time.Time
	readsAtLoss int
}

func (c *racingClient) Exists(key string) (int64, error) {
	if c.armed.CompareAndSwap(true, false) {
		// Report the stream as missing, then let the other consumer win.
		if err := c.Client.XGroupCreateMkStream(key, c.group, "0"); err != nil {
			return 0, err
		}
		c.mu.Lock()
		c.lostAt, c.readsAtLoss = time.Now(), len(c.reads)
		c.mu.Unlock()
		return 0, nil
	}
	return c.Client.Exists(key)
}

func (c *racingClient) XReadGroup(
	ctx context.Context,
	group, consumer string,
	streams []string,
	count int64,
	block time.Duration,
) ([]goredis.XStream, error) {
	c.mu.Lock()
	c.reads = append(c.reads, time.Now())
	c.mu.Unlock()
	return c.Client.XReadGroup(ctx, group, consumer, streams, count, block)
}

func (c *racingClient) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.reads)
}

// If another consumer recreates the group first, the puller created nothing,
// so it backs off before reading again. Runs through the real Redis wrapper,
// which must report BUSYGROUP for this to hold.
func TestStreamPullerBacksOffWhenAnotherConsumerRecreatesGroup(t *testing.T) {
	t.Parallel()
	_, base := newTestRedis(t)
	client := &racingClient{Client: base, group: pullerTestGroup}
	key := testStreamKey(pullerTestTopic, 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	_, errCh := startPuller(ctx, t, client, pullerTestGroup)
	// Let a read start so destroying the group fails the next one with NOGROUP.
	require.Eventually(t, func() bool { return client.readCount() > 0 }, pullerTestTimeout, 5*time.Millisecond)

	client.armed.Store(true)
	require.NoError(t, base.XGroupDestroy(ctx, key, pullerTestGroup))
	// nextRead returns how long after the lost race the puller read again.
	nextRead := func() (time.Duration, bool) {
		client.mu.Lock()
		defer client.mu.Unlock()
		if client.lostAt.IsZero() || len(client.reads) <= client.readsAtLoss {
			return 0, false
		}
		return client.reads[client.readsAtLoss].Sub(client.lostAt), true
	}
	require.Eventually(t, func() bool { _, ok := nextRead(); return ok },
		pullerTestTimeout, 10*time.Millisecond, "puller never read again")
	wait, _ := nextRead()
	assert.GreaterOrEqual(t, wait, defaultBackoff, "puller read again without backing off")

	cancel()
	select {
	case err := <-errCh:
		assert.ErrorIs(t, err, context.Canceled)
	case <-time.After(pullerTestTimeout):
		t.Fatal("Pull did not return after cancel")
	}
}

var _ publisher.Publisher = (*StreamPublisher)(nil)
