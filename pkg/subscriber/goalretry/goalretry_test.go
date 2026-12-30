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

package goalretry

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
)

const testNow = int64(1_000_000)

func newTestClient(t *testing.T) (*miniredis.Miniredis, redisv3.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	client, err := redisv3.NewClient(mr.Addr(), redisv3.WithRedisMode(redisv3.RedisModeStandalone))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	return mr, client
}

// storeInPartition stores n events in partition 0, perScore of them due at
// the same time.
func storeInPartition(t *testing.T, client redisv3.Client, n, perScore int) []Key {
	t.Helper()
	keys := make([]Key, 0, n)
	for i := range n {
		key := Key{partition: 0, member: fmt.Sprintf("env:event-%03d", i)}
		require.NoError(t, Store(context.Background(), client, key, []byte("{}"), testNow-int64((n-1-i)/perScore), time.Hour, time.Hour))
		keys = append(keys, key)
	}
	return keys
}

func TestNewKeyPartition(t *testing.T) {
	t.Parallel()
	// The pods of two versions share the events, so the partition of an ID
	// must not change.
	assert.Equal(t, "{goal_retry:05}:env:event-1", NewKey("env", "event-1").String())
	assert.Equal(t, "{goal_retry:05}:other-env:event-1", NewKey("other-env", "event-1").String())

	partitions := make(map[int]int)
	for i := range 1000 {
		partitions[NewKey("env", fmt.Sprintf("event-%d", i)).partition]++
	}
	assert.Len(t, partitions, PartitionCount)
	for partition := range partitions {
		assert.GreaterOrEqual(t, partition, 0)
		assert.Less(t, partition, PartitionCount)
	}
}

func TestKeysOfAPartitionAreInTheSameSlot(t *testing.T) {
	t.Parallel()
	slots := make(map[int]struct{})
	for i := range 200 {
		keys := NewKey(fmt.Sprintf("env-%d", i), fmt.Sprintf("event-%d", i)).redisKeys()
		assert.Equal(t, redisv3.HashSlot(keys[0]), redisv3.HashSlot(keys[1]))
		slots[redisv3.HashSlot(keys[0])] = struct{}{}
	}
	assert.Len(t, slots, PartitionCount)
}

func TestKeyIDs(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc   string
		member string
		env    string
		id     string
		ok     bool
	}{
		{desc: "environment and event", member: "env:id", env: "env", id: "id", ok: true},
		{desc: "empty environment", member: ":id", env: "", id: "id", ok: true},
		{desc: "split at the first colon", member: "env:a:b", env: "env", id: "a:b", ok: true},
		{desc: "malformed", member: "id", env: "id", id: "", ok: false},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			env, id, ok := Key{member: p.member}.IDs()
			assert.Equal(t, p.env, env)
			assert.Equal(t, p.id, id)
			assert.Equal(t, p.ok, ok)
		})
	}
}

func TestStoreAndDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mr, client := newTestClient(t)
	for _, env := range []string{"env", ""} {
		key := NewKey(env, "event-1")
		index := indexKey(key.partition)

		require.NoError(t, Store(ctx, client, key, []byte("v1"), 100, 2*time.Minute, time.Hour))
		value, err := mr.Get(key.String())
		require.NoError(t, err)
		assert.Equal(t, "v1", value)
		assert.Equal(t, 2*time.Minute, mr.TTL(key.String()))
		assert.Equal(t, time.Hour+indexTTLMargin, mr.TTL(index))

		// Storing it again updates both, and renews the TTL of the index
		mr.FastForward(time.Minute)
		require.NoError(t, Store(ctx, client, key, []byte("v2"), 200, time.Minute, time.Hour))
		value, err = mr.Get(key.String())
		require.NoError(t, err)
		assert.Equal(t, "v2", value)
		score, err := mr.ZScore(index, key.member)
		require.NoError(t, err)
		assert.Equal(t, float64(200), score)
		assert.Equal(t, time.Hour+indexTTLMargin, mr.TTL(index))

		require.NoError(t, Delete(ctx, client, key))
		assert.Empty(t, mr.Keys())
	}
}

// Another pod can have a longer retry period, for example while a new
// configuration is rolled out.
func TestStoreDoesNotShortenTheTTLOfTheIndex(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mr, client := newTestClient(t)
	long := Key{partition: 0, member: "env:long"}
	short := Key{partition: 0, member: "env:short"}
	require.NoError(t, Store(ctx, client, long, []byte("{}"), 1, 24*time.Hour, 24*time.Hour))
	require.NoError(t, Store(ctx, client, short, []byte("{}"), 1, time.Hour, time.Hour))
	assert.Equal(t, 24*time.Hour+indexTTLMargin, mr.TTL(indexKey(0)))
}

func TestStoreNeverSendsAnInvalidTTL(t *testing.T) {
	t.Parallel()
	mr, client := newTestClient(t)
	for _, ttl := range []time.Duration{-time.Second, 0, time.Microsecond, time.Millisecond} {
		key := NewKey("env", ttl.String())
		require.NoError(t, Store(context.Background(), client, key, []byte("{}"), 1, ttl, time.Hour))
		assert.Equal(t, time.Millisecond, mr.TTL(key.String()))
	}
}

func TestRemoveExpired(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mr, client := newTestClient(t)
	key := NewKey("env", "event-1")
	index := indexKey(key.partition)
	require.NoError(t, Store(ctx, client, key, []byte("{}"), 1, time.Second, time.Hour))
	mr.FastForward(2 * time.Second)
	require.False(t, mr.Exists(key.String()))
	require.True(t, mr.Exists(index))

	// The event is delivered again before its entry is removed
	require.NoError(t, Store(ctx, client, key, []byte("{}"), 1, time.Second, time.Hour))
	require.NoError(t, RemoveExpired(ctx, client, key))
	assert.True(t, mr.Exists(key.String()))
	assert.True(t, mr.Exists(index))

	mr.FastForward(2 * time.Second)
	require.NoError(t, RemoveExpired(ctx, client, key))
	assert.False(t, mr.Exists(index))
}

func TestForEachDue(t *testing.T) {
	t.Parallel()
	const pageSize = 10
	patterns := []struct {
		desc string
		// events is how many events are due
		events int
		// keep tells whether the event stays in the index after fn, as when
		// another pod holds its lock
		keep func(i int) bool
	}{
		{desc: "empty index", events: 0, keep: func(int) bool { return false }},
		{desc: "less than a page", events: 5, keep: func(int) bool { return false }},
		{desc: "exactly one page", events: pageSize, keep: func(int) bool { return true }},
		{desc: "every event is removed", events: 35, keep: func(int) bool { return false }},
		{desc: "every event stays", events: 35, keep: func(int) bool { return true }},
		{desc: "the whole first page stays", events: 35, keep: func(i int) bool { return i < pageSize }},
		{desc: "one of two events stays", events: 35, keep: func(i int) bool { return i%2 == 0 }},
	}
	for _, p := range patterns {
		// 1: every score is different, 15: more than a page has the same
		// score, 100: all of them have it
		for _, perScore := range []int{1, 4, 15, 100} {
			t.Run(fmt.Sprintf("%s, %d per score", p.desc, perScore), func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				_, client := newTestClient(t)
				keys := storeInPartition(t, client, p.events, perScore)
				notDue := Key{partition: 0, member: "env:not-due"}
				require.NoError(t, Store(ctx, client, notDue, []byte("{}"), testNow+1, time.Hour, time.Hour))

				var got []Key
				err := ForEachDue(ctx, client, 0, testNow, pageSize, func(key Key) error {
					i := len(got)
					got = append(got, key)
					if p.keep(i) {
						return nil
					}
					return Delete(ctx, client, key)
				})
				require.NoError(t, err)
				assert.ElementsMatch(t, keys, got)

				got = nil
				require.NoError(t, ForEach(ctx, client, 0, pageSize, func(key Key) error {
					got = append(got, key)
					return nil
				}))
				assert.Contains(t, got, notDue)
			})
		}
	}
}

// The first page is locked by another pod, which finishes it after this one
// has gone past it.
func TestForEachDueWhenAnotherPodRemovesEarlierEntries(t *testing.T) {
	t.Parallel()
	const pageSize = 10
	for _, perScore := range []int{1, 15, 100} {
		t.Run(fmt.Sprintf("%d per score", perScore), func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			_, client := newTestClient(t)
			keys := storeInPartition(t, client, 45, perScore)

			var got []Key
			require.NoError(t, ForEachDue(ctx, client, 0, testNow, pageSize, func(key Key) error {
				got = append(got, key)
				if len(got) == pageSize+1 {
					for _, k := range got[:pageSize] {
						require.NoError(t, Delete(ctx, client, k))
					}
				}
				return nil
			}))
			assert.ElementsMatch(t, keys, got)
		})
	}
}

// pageRecorder counts the entries that are read, and calls afterPage after
// each page.
type pageRecorder struct {
	redisv3.Client
	pages     int
	entries   int
	afterPage func(page int)
}

func (r *pageRecorder) ZRangeByScoreWithScores(
	ctx context.Context, key, min, max string, count int64,
) ([]goredis.Z, error) {
	page, err := r.Client.ZRangeByScoreWithScores(ctx, key, min, max, count)
	r.pages++
	r.entries += len(page)
	if r.afterPage != nil {
		r.afterPage(r.pages)
	}
	return page, err
}

// Another pod removes the first entries between any two pages.
func TestForEachDueWhenEntriesAreRemovedBetweenPages(t *testing.T) {
	t.Parallel()
	const pageSize = 10
	for _, perScore := range []int{1, 4, 15, 100} {
		for removeAfter := 1; removeAfter <= 6; removeAfter++ {
			t.Run(fmt.Sprintf("%d per score, after page %d", perScore, removeAfter), func(t *testing.T) {
				t.Parallel()
				ctx := context.Background()
				_, client := newTestClient(t)
				keys := storeInPartition(t, client, 45, perScore)
				var got []Key
				recorder := &pageRecorder{Client: client, afterPage: func(page int) {
					if page != removeAfter {
						return
					}
					for _, k := range keys[:pageSize] {
						assert.NoError(t, Delete(ctx, client, k))
					}
				}}
				require.NoError(t, ForEachDue(ctx, recorder, 0, testNow, pageSize, func(key Key) error {
					got = append(got, key)
					return nil
				}))
				assert.Subset(t, got, keys[pageSize:])
				assert.Len(t, uniqueKeys(got), len(got))
			})
		}
	}
}

func uniqueKeys(keys []Key) map[Key]struct{} {
	unique := make(map[Key]struct{}, len(keys))
	for _, key := range keys {
		unique[key] = struct{}{}
	}
	return unique
}

// The entries that stay in the index are not read again and again.
func TestForEachDueReadsRetainedEntriesInLinearWork(t *testing.T) {
	t.Parallel()
	const events = 1000
	for _, perScore := range []int{1, 15, events} {
		t.Run(fmt.Sprintf("%d per score", perScore), func(t *testing.T) {
			t.Parallel()
			_, client := newTestClient(t)
			storeInPartition(t, client, events, perScore)
			recorder := &pageRecorder{Client: client}
			calls := 0
			require.NoError(t, ForEachDue(context.Background(), recorder, 0, testNow, 10, func(Key) error {
				calls++
				return nil
			}))
			assert.Equal(t, events, calls)
			assert.LessOrEqual(t, recorder.entries, 4*events)
		})
	}
}

func TestForEachWithInvalidPageSize(t *testing.T) {
	t.Parallel()
	_, client := newTestClient(t)
	keys := storeInPartition(t, client, 7, 3)
	for _, pageSize := range []int64{-1, 0} {
		var got []Key
		require.NoError(t, ForEach(context.Background(), client, 0, pageSize, func(key Key) error {
			got = append(got, key)
			return nil
		}))
		assert.ElementsMatch(t, keys, got)
	}
}

func TestForEachDueStops(t *testing.T) {
	t.Parallel()
	_, client := newTestClient(t)
	storeInPartition(t, client, 5, 1)

	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	err := ForEachDue(ctx, client, 0, testNow, 10, func(Key) error {
		calls++
		cancel()
		return nil
	})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, calls)

	errFn := errors.New("fn failed")
	err = ForEachDue(context.Background(), client, 0, testNow, 10, func(Key) error { return errFn })
	assert.ErrorIs(t, err, errFn)
}
