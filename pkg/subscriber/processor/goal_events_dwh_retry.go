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
	"math"
	"math/rand/v2"
	"time"

	"github.com/cenkalti/backoff/v4"
	"go.uber.org/zap"

	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/goalretry"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	epproto "github.com/bucketeer-io/bucketeer/v2/proto/eventpersisterdwh"
)

const (
	// retryPageSize is how many events are read from an index at a time
	retryPageSize = 100
	// Lock acquisition timeout - how long to wait to acquire the lock
	// Increased to handle server load and contention
	lockTimeout = 10 * time.Second
)

type retryMessage struct {
	GoalEvent     *eventproto.GoalEvent `json:"goalEvent"`
	EnvironmentID string                `json:"environmentId"`
	RetryCount    int                   `json:"retryCount"`
	ID            string                `json:"id"`
	FailedEvents  []*epproto.GoalEvent  `json:"failedEvents"`
	FirstRetryAt  int64                 `json:"firstRetryAt"`
	RetryAt       int64                 `json:"retryAt"`
	// PendingLinks are the links of the goal event that have no evaluation
	// yet: the ID of the experiment of a flag, or the ID of a holdout group
	// (goalLink.key). The retry links the event to these only, so a row that
	// is already written for another link is not written again. When it is
	// empty, the retry links the event to everything that has its goal.
	PendingLinks []string `json:"pendingLinks,omitempty"`
}

func (m *retryMessage) GetID() string { return m.ID }

// isHoldoutRow reports whether a row of the goal event of the message was
// written for a holdout group: the row of the experiment of a flag has the
// ID of the event.
func (m *retryMessage) isHoldoutRow(row *epproto.GoalEvent) bool {
	return row.Id != m.ID
}

// StartRetryProcessor kicks off a ticker to process the goal events that are due for a retry.
func (w *goalEvtWriter) StartRetryProcessor(ctx context.Context) {
	w.logger.Debug("Starting goal event retry processor",
		zap.Duration("interval", w.retryGoalEventInterval))
	go func() {
		ticker := time.NewTicker(w.retryGoalEventInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				w.logger.Debug("Goal event retry processor stopped")
				return
			case <-ticker.C:
				w.processDueRetries(ctx, rand.IntN(goalretry.PartitionCount))
			}
		}
	}()
}

// processDueRetries runs one round over all the partitions, from startPartition.
// The caller picks a random one, so that the pods do not compete for the
// same events.
func (w *goalEvtWriter) processDueRetries(ctx context.Context, startPartition int) {
	now := time.Now().Unix()
	for i := range goalretry.PartitionCount {
		partition := (startPartition + i) % goalretry.PartitionCount
		err := goalretry.ForEachDue(ctx, w.redisClient, partition, now, retryPageSize, func(key goalretry.Key) error {
			w.processRetryKey(ctx, key)
			return nil
		})
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			logRetryError(ctx, w.logger, "Failed to read the goal retry index", err, zap.Int("partition", partition))
		}
	}
}

// logRetryError logs an error, unless it is caused by the shutdown: the
// context is canceled and the Redis client is closed.
func logRetryError(ctx context.Context, lg *zap.Logger, msg string, err error, fields ...zap.Field) {
	if ctx.Err() != nil || errors.Is(err, redisv3.ErrClosed) {
		return
	}
	lg.Error(msg, append(fields, zap.Error(err))...)
}

func (w *goalEvtWriter) processRetryKey(ctx context.Context, key goalretry.Key) {
	environmentID, eventID, ok := key.IDs()
	if !ok {
		w.logger.Error("Invalid goal retry index entry", zap.Stringer("key", key))
		w.removeExpiredKey(ctx, key)
		return
	}
	acquired, lockVal, err := w.lockGoalEventRetryLock(ctx, environmentID, eventID)
	if err != nil {
		logRetryError(ctx, w.logger, "Failed to acquire lock", err, zap.Stringer("key", key))
		return
	}
	if !acquired {
		return
	}
	defer w.unlockGoalEventRetryLock(ctx, environmentID, eventID, lockVal)

	data, err := w.redisClient.Get(key.String())
	if errors.Is(err, redisv3.ErrNil) {
		// The event expired, or another pod finished it after the index was read
		w.removeExpiredKey(ctx, key)
		return
	}
	if err != nil {
		logRetryError(ctx, w.logger, "Redis GET failed", err, zap.Stringer("key", key))
		return
	}

	var msg retryMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		w.logger.Error("JSON unmarshal failed", zap.Error(err), zap.Stringer("key", key))
		w.deleteKey(ctx, key)
		return
	}

	// Another pod may have rescheduled the event after the index was read
	now := time.Now().Unix()
	if now < msg.RetryAt {
		w.logger.Debug("Not time for retry",
			zap.String("retryAt", time.Unix(msg.RetryAt, 0).Format(time.RFC3339)),
			zap.Stringer("key", key),
		)
		return
	}

	w.handleMessage(ctx, &msg, key)
}

func (w *goalEvtWriter) handleMessage(ctx context.Context, msg *retryMessage, key goalretry.Key) {
	lg := w.logger.With(
		zap.String("environmentId", msg.EnvironmentID),
		zap.String("goalId", msg.GoalEvent.GoalId),
		zap.Int("retryCount", msg.RetryCount),
	)
	if len(msg.FailedEvents) > 0 {
		w.handleFailedBatch(ctx, msg, key, lg)
	} else {
		w.handleNewRetry(ctx, msg, key, lg)
	}
}

// handleFailedBatch writes again the rows of a goal event that could not be
// written. When they are written and the event still has pending links, the
// message is kept for them.
func (w *goalEvtWriter) handleFailedBatch(ctx context.Context, msg *retryMessage, key goalretry.Key, lg *zap.Logger) {
	failures, err := w.writer.AppendRows(ctx, msg.FailedEvents)
	if err != nil {
		lg.Error("Append failed batch", zap.Error(err))
		msg.RetryCount++
		if err := w.storeRetryMessage(ctx, key, msg); err != nil {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToStoreRetryMessage).Inc()
			logRetryError(ctx, lg, "Failed to store retry message", err)
		}
		return
	}

	w.countWrittenHoldoutRows(msg.FailedEvents, failures, msg.isHoldoutRow)
	// filter out successful ones
	var still []*epproto.GoalEvent
	for id, failed := range failures {
		if failed {
			for _, ev := range msg.FailedEvents {
				if ev.Id == id {
					still = append(still, ev)
				}
			}
		}
	}
	if len(still) == 0 && len(msg.PendingLinks) == 0 {
		w.deleteKey(ctx, key)
		return
	}
	msg.RetryCount++
	msg.FailedEvents = still
	if err := w.storeRetryMessage(ctx, key, msg); err != nil {
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToStoreRetryMessage).Inc()
		logRetryError(ctx, lg, "Failed to store retry message", err)
	}
}

// handleNewRetry links a stored goal event again and writes the rows of the
// links that have an evaluation now.
//
// The experiments and the holdout groups are read again, so the retry
// follows what they are now. A pending link whose experiment has left the
// experiments list, or whose window no longer contains the goal event, is
// dropped. An experiment that got the goal after the event was stored is
// linked only when the message names no pending link.
func (w *goalEvtWriter) handleNewRetry(ctx context.Context, msg *retryMessage, key goalretry.Key, lg *zap.Logger) {
	experiments, err := w.listExperiments(ctx, msg.EnvironmentID)
	if err != nil {
		lg.Error("List experiments failed", zap.Error(err))
		msg.RetryCount++
		if err := w.storeRetryMessage(ctx, key, msg); err != nil {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToStoreRetryMessage).Inc()
			logRetryError(ctx, lg, "Failed to store retry message", err)
		}
		return
	}
	if len(experiments) == 0 {
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeRetryMessageNoExperiments).Inc()
		w.deleteKey(ctx, key)
		return
	}

	result, err := w.linkGoalEventByExperiment(
		ctx,
		msg.GoalEvent,
		msg.EnvironmentID,
		experimentdomain.FlattenIterationsAsExperiments(experiments, time.Now()),
		w.newGoalHoldoutGroups(msg.EnvironmentID, experiments),
		msg.PendingLinks,
	)
	if err != nil {
		if errors.Is(err, ErrExperimentNotFound) {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeExperimentNotFound).Inc()
			lg.Error("Experiment not found, deleting retry message")
			w.deleteKey(ctx, key)
		} else {
			if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				lg.Error("Linking failed", zap.Error(err))
			}
			msg.RetryCount++
			if err := w.storeRetryMessage(ctx, key, msg); err != nil {
				subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToStoreRetryMessage).Inc()
				logRetryError(ctx, lg, "Failed to store retry message", err)
			}
		}
		return
	}

	events, err := w.convToGoalEvents(msg.GoalEvent, result.linked, msg.ID, msg.EnvironmentID)
	if err != nil {
		// The event cannot be converted, now or later.
		lg.Error("Failed to convert to goal event, deleting retry message", zap.Error(err))
		w.deleteKey(ctx, key)
		return
	}
	if len(events) == 0 {
		if len(result.pending) == 0 {
			// Nothing was linked and nothing is left to wait for: every link
			// that was pending can never be made.
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeRetryMessageNoGoalEvents).Inc()
			w.deleteKey(ctx, key)
			return
		}
		// A missing evaluation is the normal reason to retry
		lg.Debug("Evaluation not found yet, retrying later")
		msg.RetryCount++
		msg.PendingLinks = result.pending
		if err := w.storeRetryMessage(ctx, key, msg); err != nil {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToStoreRetryMessage).Inc()
			logRetryError(ctx, lg, "Failed to store retry message", err)
		}
		return
	}

	fs, err := w.writer.AppendRows(ctx, events)
	if err != nil {
		lg.Error("AppendRows failed", zap.Error(err))
		w.finishRetry(ctx, msg, key, events, result.pending, lg)
		return
	}
	w.countWrittenHoldoutRows(events, fs, msg.isHoldoutRow)
	var failed []*epproto.GoalEvent
	for id, f := range fs {
		if f {
			for _, ev := range events {
				if ev.Id == id {
					failed = append(failed, ev)
				}
			}
		}
	}
	w.finishRetry(ctx, msg, key, failed, result.pending, lg)
}

// finishRetry ends one attempt of the retry processor after it tried to
// write rows. The message is stored again while it has something left to do:
// failed are the rows to write again, and pending are the links that have no
// evaluation yet. Otherwise the key is deleted.
func (w *goalEvtWriter) finishRetry(
	ctx context.Context,
	msg *retryMessage,
	key goalretry.Key,
	failed []*epproto.GoalEvent,
	pending []string,
	lg *zap.Logger,
) {
	if len(failed) == 0 && len(pending) == 0 {
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeRetryMessageAppendSuccess).Inc()
		w.deleteKey(ctx, key)
		return
	}
	if len(failed) == 0 {
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeRetryMessageStillPending).Inc()
	}
	msg.RetryCount++
	msg.FailedEvents = failed
	msg.PendingLinks = pending
	if err := w.storeRetryMessage(ctx, key, msg); err != nil {
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToStoreRetryMessage).Inc()
		logRetryError(ctx, lg, "Failed to store retry message", err)
	}
}

func (w *goalEvtWriter) deleteKey(ctx context.Context, key goalretry.Key) {
	if err := goalretry.Delete(ctx, w.redisClient, key); err != nil {
		logRetryError(ctx, w.logger, "Failed to delete key", err, zap.Stringer("key", key))
	}
}

func (w *goalEvtWriter) removeExpiredKey(ctx context.Context, key goalretry.Key) {
	if err := goalretry.RemoveExpired(ctx, w.redisClient, key); err != nil {
		logRetryError(ctx, w.logger, "Failed to remove expired key from the index", err, zap.Stringer("key", key))
	}
}

func (w *goalEvtWriter) lockGoalEventRetryLock(
	ctx context.Context,
	environmentID, eventID string,
) (bool, string, error) {
	lockCtx, cancel := context.WithTimeout(ctx, lockTimeout)
	defer cancel()
	return w.locker.Lock(lockCtx, environmentID, eventID)
}

func (w *goalEvtWriter) unlockGoalEventRetryLock(ctx context.Context, environmentID, eventID, value string) {
	unlocked, err := w.locker.Unlock(ctx, environmentID, eventID, value)
	if err != nil {
		logRetryError(ctx, w.logger, "Failed to release lock", err,
			zap.String("environmentId", environmentID),
			zap.String("eventId", eventID),
			zap.String("value", value),
		)
		return
	}
	if !unlocked {
		w.logger.Warn("Lock was not released, possibly expired",
			zap.String("environmentId", environmentID),
			zap.String("eventId", eventID),
			zap.String("value", value),
		)
	}
}

// computeBackoffAndTTL calculates the next retry interval and TTL for a retry message.
// It handles exponential backoff with dynamic caps based on the max retry period.
func (w *goalEvtWriter) computeBackoffAndTTL(
	retryCount int,
	firstRetryAt int64,
	initialInterval time.Duration,
	maxRetryPeriod time.Duration,
) (nextInterval time.Duration, ttl time.Duration, err error) {
	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = initialInterval
	bo.Multiplier = 2.0
	// dynamic cap so we never back off past the max period
	ratio := float64(maxRetryPeriod) / float64(initialInterval)
	maxExp := int(math.Floor(math.Log2(ratio)))
	bo.MaxInterval = time.Duration(1<<uint(maxExp)) * initialInterval
	bo.MaxElapsedTime = maxRetryPeriod
	bo.Reset()

	// Advance the backoff state retryCount times to get the correct interval
	for i := 0; i <= retryCount; i++ {
		nextInterval = bo.NextBackOff()
	}
	if nextInterval == backoff.Stop {
		return 0, 0, fmt.Errorf("retry period exceeded %v", maxRetryPeriod)
	}

	// Compute TTL: either the full period (first retry) or remaining time
	ttl = maxRetryPeriod
	if firstRetryAt != 0 {
		elapsed := time.Since(time.Unix(firstRetryAt, 0))
		remaining := maxRetryPeriod - elapsed
		if remaining <= 0 {
			return 0, 0, fmt.Errorf("retry period exceeded %v since first retry", maxRetryPeriod)
		}
		ttl = remaining
	}

	return nextInterval, ttl, nil
}

func (w *goalEvtWriter) storeRetryMessage(ctx context.Context, key goalretry.Key, msg *retryMessage) error {
	now := time.Now().Unix()

	nextInterval, ttl, err := w.computeBackoffAndTTL(
		msg.RetryCount,
		msg.FirstRetryAt,
		w.retryGoalEventInterval,
		w.maxRetryGoalEventPeriod,
	)
	if err != nil {
		return err
	}

	msg.RetryAt = now + int64(nextInterval.Seconds())
	if msg.FirstRetryAt == 0 {
		msg.FirstRetryAt = now
	}

	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	w.logger.Debug("Storing retry message",
		zap.Stringer("key", key),
		zap.Duration("ttl", ttl),
		zap.Int64("retryAt", msg.RetryAt),
	)
	return goalretry.Store(ctx, w.redisClient, key, data, msg.RetryAt, ttl, w.maxRetryGoalEventPeriod)
}
