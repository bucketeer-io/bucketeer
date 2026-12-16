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

package subscriber

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/puller"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
)

// switchProcessor is an OnDemandProcessor that the test turns on and off.
type switchProcessor struct {
	on     atomic.Bool
	checks atomic.Int64
	// If hold is set, Process signals stopping once the puller has stopped,
	// then returns only after hold is closed.
	stopping chan struct{}
	hold     chan struct{}
}

func (p *switchProcessor) Process(ctx context.Context, msgChan <-chan *puller.Message) error {
	for {
		select {
		case <-ctx.Done():
			if p.hold != nil {
				for range msgChan {
				}
				p.stopping <- struct{}{}
				<-p.hold
			}
			return nil
		case msg, ok := <-msgChan:
			if !ok {
				msgChan = nil // Wait for the cancellation.
				continue
			}
			msg.Ack()
		}
	}
}

func (p *switchProcessor) Switch(context.Context) (bool, error) {
	p.checks.Add(1)
	return p.on.Load(), nil
}

// waitChecks waits for n more switch checks.
func (p *switchProcessor) waitChecks(t *testing.T, n int64) {
	t.Helper()
	target := p.checks.Load() + n
	require.Eventually(t, func() bool { return p.checks.Load() >= target },
		onDemandTestTimeout, 10*time.Millisecond)
}

const (
	onDemandTestGroup   = "group"
	onDemandTestTimeout = 15 * time.Second
)

func newTestOnDemandSubscriber(mr *miniredis.Miniredis, processor OnDemandProcessor) *onDemandSubscriber {
	return NewOnDemandSubscriber("test", OnDemandConfiguration{
		Configuration: Configuration{
			PubSubType:   "redis-stream",
			Subscription: onDemandTestGroup,
			Topic:        "topic",
			MaxMPS:       100,
			WorkerNum:    1,
			RedisAddr:    mr.Addr(),
			RedisMode:    string(redisv3.RedisModeStandalone),
		},
		CheckInterval: 1,
	}, processor).(*onDemandSubscriber)
}

// consumerGroups returns a function that counts the consumer groups on partition 0.
func consumerGroups(t *testing.T, mr *miniredis.Miniredis) func() int {
	t.Helper()
	client, err := redisv3.NewClient(mr.Addr(), redisv3.WithRedisMode(redisv3.RedisModeStandalone))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return func() int {
		groups, err := client.XInfoGroups(context.Background(), "topic-0{stream}")
		if err != nil {
			return 0
		}
		return len(groups)
	}
}

// Switching off deletes the subscription. If the puller is still creating the
// consumer group, the delete must wait for it, or the group would reappear.
func TestOnDemandSubscriberDeletesSubscriptionAfterPullerStops(t *testing.T) {
	t.Parallel()
	mr := miniredis.RunT(t)

	// Hold the first group creation until the test releases it.
	creating := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	releaseCreate := func() { once.Do(func() { close(release) }) }
	t.Cleanup(releaseCreate)
	var creates, destroys atomic.Int64
	mr.Server().SetPreHook(func(_ *server.Peer, cmd string, args ...string) bool {
		if !strings.EqualFold(cmd, "XGROUP") || len(args) == 0 {
			return false
		}
		switch strings.ToUpper(args[0]) {
		case "CREATE":
			if creates.Add(1) == 1 {
				close(creating)
				<-release
			}
		case "DESTROY":
			destroys.Add(1)
		}
		return false
	})

	processor := &switchProcessor{}
	processor.on.Store(true)
	s := newTestOnDemandSubscriber(mr, processor)
	go s.Run(context.Background())

	select {
	case <-creating:
	case <-time.After(onDemandTestTimeout):
		t.Fatal("the puller did not create the consumer group")
	}

	// Switch off while the creation is in flight.
	processor.on.Store(false)
	// Stay below the 3s Redis read timeout, after which the client retries.
	processor.waitChecks(t, 2)
	assert.True(t, s.IsRunning())
	assert.Zero(t, destroys.Load(), "deleted the subscription while the puller was running")

	releaseCreate()
	require.Eventually(t, func() bool { return destroys.Load() > 0 }, onDemandTestTimeout, 10*time.Millisecond,
		"the subscription was never deleted")
	processor.waitChecks(t, 2)

	assert.True(t, mr.Exists("topic-0{stream}"), "the released creation never ran")
	assert.Zero(t, consumerGroups(t, mr)(), "the deleted consumer group reappeared")
	assert.False(t, s.IsRunning())
}

// The switch can go on and off again while the old puller is still stopping.
// No new puller starts in between, so the delete must stay pending.
func TestOnDemandSubscriberKeepsDeletePendingWhileStopping(t *testing.T) {
	t.Parallel()
	mr := miniredis.RunT(t)
	groups := consumerGroups(t, mr)
	processor := &switchProcessor{stopping: make(chan struct{}, 1), hold: make(chan struct{})}
	processor.on.Store(true)
	s := newTestOnDemandSubscriber(mr, processor)
	go s.Run(context.Background())
	require.Eventually(t, func() bool { return groups() == 1 }, onDemandTestTimeout, 10*time.Millisecond)

	processor.on.Store(false)
	select {
	case <-processor.stopping:
	case <-time.After(onDemandTestTimeout):
		t.Fatal("the puller did not stop")
	}
	// The worker is still busy, so an on check does not start a new puller.
	processor.on.Store(true)
	processor.waitChecks(t, 2)
	processor.on.Store(false)
	close(processor.hold)

	require.Eventually(t, func() bool { return groups() == 0 }, onDemandTestTimeout, 10*time.Millisecond,
		"the subscription was never deleted")
	assert.False(t, s.IsRunning())
}
