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

//go:generate mockgen -source=$GOFILE -package=mock -destination=./mock/puller.go
package redis

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/puller"
	v3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
)

const (
	// newGroupStartID is where a newly created consumer group starts reading.
	// "$" means "entries added from now on", matching Google Pub/Sub, where a
	// new subscription only receives messages published after it is created.
	// Starting at "0" would make every new group replay the whole retained
	// stream (e.g. moving a processor to a new subscription would re-deliver
	// every historical message).
	newGroupStartID = "$"

	// Default values
	defaultBatchSize = 10
	defaultBlockTime = 5 * time.Second
	defaultIdleTime  = 60 * time.Second
	defaultBackoff   = 1 * time.Second
	maxBackoff       = 30 * time.Second
)

// StreamPuller is a Redis Stream implementation of the Puller interface
type StreamPuller struct {
	redisClient    v3.Client
	subscription   string // Consumer group name
	topicBase      string // Base stream name
	partitionCount int    // Number of partitions
	consumer       string // Consumer name
	batchSize      int64
	blockTime      time.Duration
	idleTime       time.Duration
	closed         bool
	mutex          sync.Mutex
	done           chan struct{}
	logger         *zap.Logger
	messages       chan *puller.Message
	handler        func(context.Context, *puller.Message) // Store the handler function
	// groupPositions holds the last known position of the consumer group on each
	// stream, used to recreate a lost group. Only the Pull goroutine uses it.
	groupPositions map[string]string
}

type StreamPullerOption func(*StreamPuller)

// WithStreamPullerMetrics sets the metrics registerer for the puller
func WithStreamPullerMetrics(registerer metrics.Registerer) StreamPullerOption {
	return func(p *StreamPuller) {
		// Redis client metrics are already registered by the Redis client
	}
}

// WithStreamPullerLogger sets the logger for the puller
func WithStreamPullerLogger(logger *zap.Logger) StreamPullerOption {
	return func(p *StreamPuller) {
		p.logger = logger
	}
}

// WithStreamPullerBatchSize sets the batch size for reading from the stream
func WithStreamPullerBatchSize(size int64) StreamPullerOption {
	return func(p *StreamPuller) {
		p.batchSize = size
	}
}

// WithStreamPullerBlockTime sets the block time for reading from the stream
func WithStreamPullerBlockTime(d time.Duration) StreamPullerOption {
	return func(p *StreamPuller) {
		p.blockTime = d
	}
}

// WithStreamPullerIdleTime sets the idle time for detecting stale messages
func WithStreamPullerIdleTime(d time.Duration) StreamPullerOption {
	return func(p *StreamPuller) {
		p.idleTime = d
	}
}

// WithStreamPullerPartitionCount sets the number of partitions for the puller
func WithStreamPullerPartitionCount(count int) StreamPullerOption {
	return func(p *StreamPuller) {
		p.partitionCount = count
	}
}

// getStreamKey returns the partitioned stream name
func (p *StreamPuller) getStreamKey(partition int) string {
	return fmt.Sprintf("%s-%d{stream}", p.topicBase, partition)
}

// NewStreamPuller creates a new Redis Stream puller
func NewStreamPuller(
	client v3.Client,
	subscription string, // Consumer group name
	topic string, // Stream name
	opts ...StreamPullerOption,
) puller.Puller {
	p := &StreamPuller{
		redisClient:    client,
		subscription:   subscription,
		topicBase:      topic,
		partitionCount: defaultStreamPartitionCount,
		consumer:       fmt.Sprintf("%s-%s-%d", subscription, topic, time.Now().UnixNano()),
		batchSize:      defaultBatchSize,
		blockTime:      defaultBlockTime,
		idleTime:       defaultIdleTime,
		logger:         zap.NewNop(),
		done:           make(chan struct{}),
		messages:       make(chan *puller.Message),
		groupPositions: make(map[string]string),
	}

	for _, opt := range opts {
		opt(p)
	}

	p.logger = p.logger.Named("redis-stream-puller")

	return p
}

// Pull reads messages from the stream and calls the handler for each message
func (p *StreamPuller) Pull(ctx context.Context, handler func(context.Context, *puller.Message)) error {
	p.mutex.Lock()
	if p.closed {
		p.mutex.Unlock()
		return fmt.Errorf("redis stream puller is closed")
	}

	// Store the handler function for use in recoveryLoop
	p.handler = handler
	p.mutex.Unlock()

	// Failures are logged per partition. A read that finds a group missing retries.
	_, _ = p.createConsumerGroups(ctx)

	// Start a background goroutine to reclaim stale messages
	go p.recoveryLoop(ctx)

	// Setup mechanism to handle context cancellation
	ctxDone := ctx.Done()
	backoff := defaultBackoff

	// Process messages in the current goroutine to block until context is canceled
	for {
		select {
		case <-ctxDone:
			p.logger.Debug("Context canceled, stopping pull",
				zap.String("subscription", p.subscription),
				zap.String("topicBase", p.topicBase),
			)
			p.Close()
			return ctx.Err()

		case <-p.done:
			p.logger.Debug("Puller closed, stopping pull",
				zap.String("subscription", p.subscription),
				zap.String("topicBase", p.topicBase),
			)
			return nil

		default:
			// Build streams argument for XREADGROUP
			// It should alternate between stream keys and ">" for each partition
			streams := make([]string, 0, p.partitionCount*2)
			for partition := 0; partition < p.partitionCount; partition++ {
				streamKey := p.getStreamKey(partition)
				streams = append(streams, streamKey)
			}

			// Add the IDs matching each stream key (must have same number of IDs as keys)
			for partition := 0; partition < p.partitionCount; partition++ {
				streams = append(streams, ">") // ">" means only new messages
			}

			// Read from all partitions
			streamResults, err := p.redisClient.XReadGroup(
				ctx,
				p.subscription,
				p.consumer,
				streams,
				p.batchSize,
				p.blockTime,
			)

			if err != nil {
				if err == context.Canceled || err == context.DeadlineExceeded {
					// Context canceled or deadline exceeded
					return err
				}

				if err == goredis.Nil {
					// No messages available, try again
					continue
				}

				if goredis.HasErrorPrefix(err, "NOGROUP") {
					// On shutdown the subscription can be deleted while a read is in
					// flight. Do not recreate a group that was deleted on purpose.
					if ctx.Err() != nil {
						return ctx.Err()
					}
					if p.isClosed() {
						return nil
					}
					// The group is gone, e.g. Redis restarted without its data or failed
					// over to a node without the group. Reads cannot succeed until it exists.
					// If nothing was created the read is failing for another reason, so back off.
					if created, err := p.createConsumerGroups(ctx); err == nil && created > 0 {
						p.logger.Warn("Recreated missing consumer group",
							zap.String("subscription", p.subscription),
							zap.String("topicBase", p.topicBase),
							zap.Int("partitions", created),
						)
						backoff = defaultBackoff
						continue
					}
				}

				// Exponential backoff on error
				p.logger.Error("Failed to read from streams",
					zap.Error(err),
					zap.String("subscription", p.subscription),
					zap.String("topicBase", p.topicBase),
					zap.Duration("backoff", backoff),
				)

				select {
				case <-time.After(backoff):
					// Exponential backoff with maximum
					backoff = time.Duration(min(int64(backoff*2), int64(maxBackoff)))
				case <-ctxDone:
					return ctx.Err()
				case <-p.done:
					return nil
				}
				continue
			}

			// Reset backoff on success
			backoff = defaultBackoff

			// Process messages from all streams
			for _, streamResult := range streamResults {
				if n := len(streamResult.Messages); n > 0 {
					p.groupPositions[streamResult.Stream] = streamResult.Messages[n-1].ID
				}
				for _, msg := range streamResult.Messages {
					// Create ack and nack functions that will be called by the handler
					streamKey := streamResult.Stream
					ackFunc := func() {
						if err := p.redisClient.XAck(streamKey, p.subscription, msg.ID); err != nil {
							p.logger.Error("Failed to acknowledge message",
								zap.Error(err),
								zap.String("subscription", p.subscription),
								zap.String("stream", streamKey),
								zap.String("id", msg.ID),
							)
						}
					}

					nackFunc := func() {
						// For Redis Streams, not acknowledging a message is equivalent to a NACK
						// The message will remain in the pending entries list and will be redelivered
						p.logger.Debug("Message not acknowledged (NACK)",
							zap.String("subscription", p.subscription),
							zap.String("stream", streamKey),
							zap.String("id", msg.ID),
						)
					}

					// Extract data from the message
					// In Redis Streams, values are a map where the key is the field name and the value is the field value
					// We expect one field with the message ID as the key and the serialized message as the value
					var data []byte
					for _, value := range msg.Values {
						if s, ok := value.(string); ok {
							data = []byte(s)
							break
						} else if b, ok := value.([]byte); ok {
							data = b
							break
						}
					}

					// Create a message with Ack/Nack functions
					message := &puller.Message{
						ID:   msg.ID,
						Data: data,
						Attributes: map[string]string{
							"id":     msg.ID,
							"stream": streamKey,
						},
						Ack:  ackFunc,
						Nack: nackFunc,
					}

					// Handle message
					p.handler(ctx, message)
				}
			}
		}
	}
}

// createConsumerGroups creates the consumer group on every partition that lacks
// it and returns how many it created. It runs when Pull starts and again
// whenever a read finds the group missing.
func (p *StreamPuller) createConsumerGroups(ctx context.Context) (int, error) {
	var errs []error
	created := 0
	for partition := 0; partition < p.partitionCount; partition++ {
		streamKey := p.getStreamKey(partition)
		ok, err := p.createConsumerGroup(ctx, streamKey)
		if ok {
			created++
		}
		if err != nil {
			p.logger.Error("Failed to create consumer group",
				zap.Error(err),
				zap.String("subscription", p.subscription),
				zap.String("stream", streamKey),
			)
			// Continue with other partitions even if this one fails
			errs = append(errs, err)
		}
	}
	return created, errors.Join(errs...)
}

// createConsumerGroup creates the consumer group on streamKey if it does not
// exist, and records the group's position if none is known yet. It reports
// whether it created the group.
func (p *StreamPuller) createConsumerGroup(ctx context.Context, streamKey string) (bool, error) {
	group, err := p.consumerGroup(ctx, streamKey)
	if err != nil {
		// The group may exist, so creating it here could bring back a deleted one.
		return false, fmt.Errorf("check consumer group: %w", err)
	}
	created := false
	if group == nil {
		// The subscription can be deleted on shutdown while the lookup runs.
		if ctx.Err() != nil || p.isClosed() {
			return false, ctx.Err()
		}
		startID := p.groupStartID(streamKey)
		err := p.redisClient.XGroupCreateMkStream(streamKey, p.subscription, startID)
		if err != nil && !goredis.HasErrorPrefix(err, "BUSYGROUP") {
			return false, fmt.Errorf("start ID %s: %w", startID, err)
		}
		// BUSYGROUP means another consumer created the group first.
		created = err == nil
		if _, ok := p.groupPositions[streamKey]; ok {
			return created, nil
		}
		// Read back the position "$" resolved to.
		if group, err = p.consumerGroup(ctx, streamKey); err != nil {
			return created, fmt.Errorf("read back position: %w", err)
		}
	}
	if _, ok := p.groupPositions[streamKey]; !ok && group != nil {
		p.groupPositions[streamKey] = group.LastDeliveredID
	}
	return created, nil
}

// groupStartID returns where a (re)created consumer group starts reading.
// A lost group is recreated at its last known position: entries published
// while it was missing are delivered and the retained history is not replayed.
// Entries that were pending in the lost group are not redelivered.
// If no position is known, the group starts at the tail.
func (p *StreamPuller) groupStartID(streamKey string) string {
	if id, ok := p.groupPositions[streamKey]; ok {
		return id
	}
	return newGroupStartID
}

// consumerGroup returns the puller's consumer group on streamKey, or nil if
// the stream or the group does not exist.
func (p *StreamPuller) consumerGroup(ctx context.Context, streamKey string) (*goredis.XInfoGroup, error) {
	// Check if the stream exists first
	exists, err := p.redisClient.Exists(streamKey)
	if err != nil {
		return nil, fmt.Errorf("failed to check if stream exists: %w", err)
	}

	// If stream doesn't exist, the group doesn't exist either
	if exists == 0 {
		return nil, nil
	}

	// Stream exists, check if the group exists
	groups, err := p.redisClient.XInfoGroups(ctx, streamKey)
	if err != nil {
		// If we get a "no such key" or "stream doesn't exist" error, return nil
		if err.Error() == "ERR no such key" || err.Error() == "ERR stream does not exist" {
			return nil, nil
		}
		return nil, err
	}

	// Check if the group exists in the returned groups
	for i := range groups {
		if groups[i].Name == p.subscription {
			return &groups[i], nil
		}
	}

	return nil, nil
}

// recoveryLoop periodically checks for stale messages and reclaims them
func (p *StreamPuller) recoveryLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			p.logger.Debug("Context canceled, stopping recovery loop",
				zap.String("subscription", p.subscription),
				zap.String("topicBase", p.topicBase),
			)
			return
		case <-p.done:
			p.logger.Debug("Puller closed, stopping recovery loop",
				zap.String("subscription", p.subscription),
				zap.String("topicBase", p.topicBase),
			)
			return
		case <-ticker.C:
			// Skip processing if we don't have a handler
			if p.handler == nil {
				p.logger.Debug("No handler registered, skipping recovery",
					zap.String("subscription", p.subscription),
					zap.String("topicBase", p.topicBase),
				)
				continue
			}

			// Check each partition for stale messages
			for partition := 0; partition < p.partitionCount; partition++ {
				streamKey := p.getStreamKey(partition)

				// Retrieve pending messages that have been idle longer than idleTime
				pendingMessages, err := p.redisClient.XPendingExt(
					ctx,
					streamKey,
					p.subscription,
					"-", // Start
					"+", // End
					10,  // Count
					p.idleTime,
				)
				if err != nil {
					p.logger.Error("Failed to get pending messages",
						zap.Error(err),
						zap.String("subscription", p.subscription),
						zap.String("stream", streamKey),
					)
					continue // Continue with next partition
				}

				if len(pendingMessages) == 0 {
					// No stale messages to reclaim for this partition
					continue
				}

				p.logger.Info("Found stale messages to reclaim",
					zap.Int("count", len(pendingMessages)),
					zap.String("subscription", p.subscription),
					zap.String("stream", streamKey),
				)

				// Collect message IDs
				messageIDs := make([]string, len(pendingMessages))
				for i, pm := range pendingMessages {
					messageIDs[i] = pm.ID
					p.logger.Debug("Claiming stale message",
						zap.String("id", pm.ID),
						zap.String("previous_consumer", pm.Consumer),
						zap.String("subscription", p.subscription),
						zap.String("stream", streamKey),
					)
				}

				// Claim the messages for the current consumer
				claimed, err := p.redisClient.XClaim(
					ctx,
					streamKey,
					p.subscription,
					p.consumer,
					p.idleTime,
					messageIDs,
				)
				if err != nil {
					p.logger.Error("Failed to claim messages",
						zap.Error(err),
						zap.String("subscription", p.subscription),
						zap.String("stream", streamKey),
					)
					continue
				}

				p.logger.Info("Successfully claimed stale messages",
					zap.Int("claimed_count", len(claimed)),
					zap.Int("requested_count", len(messageIDs)),
					zap.String("subscription", p.subscription),
					zap.String("stream", streamKey),
				)

				// Reprocess the claimed messages
				p.reprocessClaimedMessages(ctx, claimed, streamKey)
			}
		}
	}
}

// reprocessClaimedMessages handles claimed messages and reprocesses them
func (p *StreamPuller) reprocessClaimedMessages(ctx context.Context, claimed []goredis.XMessage, streamKey string) {
	reprocessedCount := 0
	for _, msg := range claimed {
		p.logger.Debug("Reprocessing claimed message",
			zap.String("subscription", p.subscription),
			zap.String("stream", streamKey),
			zap.String("id", msg.ID),
		)

		// Create ack and nack functions just like in the Pull method
		ackFunc := func() {
			if err := p.redisClient.XAck(streamKey, p.subscription, msg.ID); err != nil {
				p.logger.Error("Failed to acknowledge claimed message",
					zap.Error(err),
					zap.String("subscription", p.subscription),
					zap.String("stream", streamKey),
					zap.String("id", msg.ID),
				)
			}
		}

		nackFunc := func() {
			// For Redis Streams, not acknowledging a message is equivalent to a NACK
			// The message will remain in the pending entries list and will be redelivered
			p.logger.Debug("Claimed message not acknowledged (NACK)",
				zap.String("subscription", p.subscription),
				zap.String("stream", streamKey),
				zap.String("id", msg.ID),
			)
		}

		// Extract data from the message
		var data []byte
		for _, value := range msg.Values {
			if s, ok := value.(string); ok {
				data = []byte(s)
				break
			} else if b, ok := value.([]byte); ok {
				data = b
				break
			}
		}

		// Create a message with Ack/Nack functions.
		// Note: "id" must be set so downstream processors don't silently ACK
		// the message (they treat an empty "id" attribute as a missing-ID error).
		message := &puller.Message{
			ID:   msg.ID,
			Data: data,
			Attributes: map[string]string{
				"id":      msg.ID,
				"stream":  streamKey,
				"claimed": "true",
			},
			Ack:  ackFunc,
			Nack: nackFunc,
		}

		// Process the message in a goroutine to avoid blocking the recovery loop
		// Create a new context with timeout for the handler
		handlerCtx, cancel := context.WithTimeout(ctx, 30*time.Second)

		go func(ctx context.Context, msg *puller.Message) {
			defer cancel() // Ensure the context is cancelled when the goroutine exits
			// Use the same handler that was passed to Pull
			p.handler(ctx, msg)
		}(handlerCtx, message)

		reprocessedCount++
	}

	p.logger.Info("Reprocessing claimed messages",
		zap.Int("reprocessed_count", reprocessedCount),
		zap.String("subscription", p.subscription),
		zap.String("stream", streamKey),
	)
}

// isClosed reports whether Close has been called
func (p *StreamPuller) isClosed() bool {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	return p.closed
}

// Close closes the puller
func (p *StreamPuller) Close() error {
	p.mutex.Lock()
	defer p.mutex.Unlock()

	if p.closed {
		return nil
	}

	p.closed = true
	close(p.done)

	return nil
}

// SubscriptionName returns the name of the subscription
func (p *StreamPuller) SubscriptionName() string {
	return fmt.Sprintf("%s:%s", p.subscription, p.topicBase)
}
