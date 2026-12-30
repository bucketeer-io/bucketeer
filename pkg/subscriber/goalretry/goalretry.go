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

// Package goalretry stores the goal events that wait for a retry in Redis.
//
// The events are split into partitions. Each partition has an index, so the
// events to retry are found without scanning the keyspace:
//
//	{goal_retry:09}:index                        sorted set of <environment ID>:<event ID>, scored by retry time
//	{goal_retry:09}:<environment ID>:<event ID>  the event, with a TTL
//
// The keys of a partition have the same hash tag, so in a Redis Cluster they
// are in the same slot and a script can change them together.
package goalretry

import (
	"context"
	"fmt"
	"hash/fnv"
	"strconv"
	"strings"
	"time"

	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
)

const (
	// PartitionCount is the number of partitions. It is safe to increase it:
	// an event stays in the partition it was read from until it is done.
	// Decreasing it loses events: the removed partitions are no longer read.
	PartitionCount = 16

	// indexTTLMargin is how much longer than its events an index lives.
	indexTTLMargin = time.Hour

	// The index is written first. If the script stops halfway, it leaves an
	// index entry without an event, which is removed later, and not an event
	// that is never read. The TTL of the index is only extended, because
	// other events in it can live longer than this one.
	storeScript = `
		redis.call("ZADD", KEYS[1], ARGV[2], ARGV[1])
		if redis.call("PTTL", KEYS[1]) < tonumber(ARGV[5]) then
			redis.call("PEXPIRE", KEYS[1], ARGV[5])
		end
		redis.call("SET", KEYS[2], ARGV[3], "PX", ARGV[4])
		return 1
	`

	deleteScript = `
		redis.call("DEL", KEYS[2])
		return redis.call("ZREM", KEYS[1], ARGV[1])
	`

	// The event is checked again because it can be stored between the read
	// that did not find it and this script.
	removeExpiredScript = `
		if redis.call("EXISTS", KEYS[2]) == 1 then
			return 0
		end
		return redis.call("ZREM", KEYS[1], ARGV[1])
	`
)

// Key identifies a stored event and the partition it is in.
type Key struct {
	partition int
	member    string
}

// NewKey returns the key of a new event. The partition depends only on the
// ID of the event.
func NewKey(environmentID, eventID string) Key {
	h := fnv.New32a()
	_, _ = h.Write([]byte(eventID))
	return Key{
		partition: int(h.Sum32() % PartitionCount),
		member:    environmentID + ":" + eventID,
	}
}

// IDs returns the environment ID, which can be empty, and the event ID.
// ok is false when the index entry is malformed.
func (k Key) IDs() (environmentID, eventID string, ok bool) {
	return strings.Cut(k.member, ":")
}

// String returns the Redis key of the event.
func (k Key) String() string {
	return partitionTag(k.partition) + ":" + k.member
}

func (k Key) redisKeys() []string {
	return []string{indexKey(k.partition), k.String()}
}

func partitionTag(partition int) string {
	return fmt.Sprintf("{goal_retry:%02d}", partition)
}

func indexKey(partition int) string {
	return partitionTag(partition) + ":index"
}

// Store writes the event and its index entry. ttl is how long the event
// lives, and maxTTL the longest that any event can live.
func Store(
	ctx context.Context,
	client redisv3.Client,
	key Key,
	data []byte,
	retryAt int64,
	ttl, maxTTL time.Duration,
) error {
	return client.Eval(
		ctx,
		storeScript,
		key.redisKeys(),
		key.member,
		retryAt,
		data,
		// Redis rejects a TTL of 0
		max(ttl.Milliseconds(), 1),
		(max(ttl, maxTTL) + indexTTLMargin).Milliseconds(),
	).Err()
}

// Delete deletes the event and its index entry.
func Delete(ctx context.Context, client redisv3.Client, key Key) error {
	return client.Eval(ctx, deleteScript, key.redisKeys(), key.member).Err()
}

// RemoveExpired deletes the index entry of an event that no longer exists.
// It does nothing when the event exists.
func RemoveExpired(ctx context.Context, client redisv3.Client, key Key) error {
	return client.Eval(ctx, removeExpiredScript, key.redisKeys(), key.member).Err()
}

// ForEachDue calls fn once for each event of the partition whose retry time
// is not after now. It stops when ctx is done.
func ForEachDue(
	ctx context.Context,
	client redisv3.Client,
	partition int,
	now, pageSize int64,
	fn func(key Key) error,
) error {
	return forEach(ctx, client, partition, strconv.FormatInt(now, 10), pageSize, fn)
}

// ForEach calls fn once for each event of the partition, due or not. It
// stops when ctx is done.
func ForEach(
	ctx context.Context,
	client redisv3.Client,
	partition int,
	pageSize int64,
	fn func(key Key) error,
) error {
	return forEach(ctx, client, partition, "+inf", pageSize, fn)
}

// forEach reads the index in pages while fn and other processes remove
// entries from it.
//
// The next page starts at the last score of the current one, so the entries
// that stay in the index are not read again. The offset is only used when a
// page has a single score. Removed entries move the next ones back, so the
// offset advances only over a page that has nothing new, and the score is
// read again from its first entry if something was found after it.
//
// The start only moves forward, and an entry is passed to fn once, so the
// loop ends.
func forEach(
	ctx context.Context,
	client redisv3.Client,
	partition int,
	maxScore string,
	pageSize int64,
	fn func(key Key) error,
) error {
	seen := make(map[string]struct{})
	minScore := "-inf"
	var offset int64
	foundInScore := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		page, err := client.ZRangeByScoreWithScores(ctx, indexKey(partition), minScore, maxScore, offset, pageSize)
		if err != nil {
			return err
		}
		foundInPage := false
		for _, entry := range page {
			member, ok := entry.Member.(string)
			if !ok {
				return fmt.Errorf("goalretry: unexpected member type %T", entry.Member)
			}
			if _, ok := seen[member]; ok {
				continue
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			seen[member] = struct{}{}
			foundInPage = true
			if err := fn(Key{partition: partition, member: member}); err != nil {
				return err
			}
		}
		foundInScore = foundInScore || foundInPage

		isLastPage := len(page) == 0 || int64(len(page)) < pageSize
		lastScore := minScore
		if len(page) > 0 {
			lastScore = strconv.FormatFloat(page[len(page)-1].Score, 'f', -1, 64)
		}
		switch {
		case !isLastPage && lastScore == minScore:
			if !foundInPage {
				offset += int64(len(page))
			}
		case offset > 0 && foundInScore:
			offset = 0
			foundInScore = false
		case isLastPage:
			return nil
		default:
			minScore = lastScore
			offset = 0
			foundInScore = false
		}
	}
}
