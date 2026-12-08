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

package holdout

import (
	"context"
	"errors"
	"time"

	"go.uber.org/zap"

	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs"
	"github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
)

// segmentSnapshotDeleteBatchSize is the number of users one statement
// deletes. Each statement is its own transaction, so this bounds what one
// transaction locks and writes, whatever the size of the snapshot.
const segmentSnapshotDeleteBatchSize int64 = 1000

// segmentSnapshotDeleter deletes the users copied for a SEGMENT group once
// the group has been stopped for domain.SegmentUserSnapshotRetention.
//
// A run walks the groups that have rows in holdout_group_segment_user, not
// the groups that ever stopped: the rows of a group are gone after the run
// that deletes them, so later runs do not meet that group again, and a HASH
// group, which has no rows, is never met. Nothing is kept between runs. A
// run that is cut off leaves the rows it did not reach, and the next run
// finds them the same way.
type segmentSnapshotDeleter struct {
	holdoutStorage v2hs.HoldoutStorage
	batchSize      int64
	opts           *jobs.Options
	logger         *zap.Logger
	now            func() time.Time
}

func NewHoldoutSegmentSnapshotDeleter(
	holdoutStorage v2hs.HoldoutStorage,
	opts ...jobs.Option,
) jobs.Job {
	dopts := &jobs.Options{
		Timeout: 5 * time.Minute,
		Logger:  zap.NewNop(),
	}
	for _, opt := range opts {
		opt(dopts)
	}
	return &segmentSnapshotDeleter{
		holdoutStorage: holdoutStorage,
		batchSize:      segmentSnapshotDeleteBatchSize,
		opts:           dopts,
		logger:         dopts.Logger.Named("holdout-segment-snapshot-deleter"),
		now:            time.Now,
	}
}

func (d *segmentSnapshotDeleter) Run(ctx context.Context) (lastErr error) {
	startTime := time.Now()
	defer func() {
		jobs.RecordJob(jobs.JobHoldoutSegmentSnapshotDeleter, lastErr, time.Since(startTime))
	}()

	ctx, cancel := context.WithTimeout(ctx, d.opts.Timeout)
	defer cancel()
	// The clock is read once, so every group is judged against the same time.
	now := d.now()
	var snapshots, deletedSnapshots int
	var deletedUsers int64
	after := v2hs.SegmentUserSnapshot{}
	for {
		// When the run is out of time this read fails, which ends the walk.
		next, err := d.holdoutStorage.NextSegmentUserSnapshot(ctx, after)
		if err != nil {
			d.logger.Error("Failed to find the next holdout group that has segment users",
				zap.Error(err),
				zap.String("afterEnvironmentId", after.EnvironmentID),
				zap.String("afterId", after.GroupID),
			)
			lastErr = err
			break
		}
		if next == nil {
			break
		}
		after = *next
		snapshots++
		expired, err := d.expired(ctx, *next, now)
		if err != nil {
			lastErr = err
			continue
		}
		if !expired {
			continue
		}
		deleted, err := d.delete(ctx, *next)
		deletedUsers += deleted
		if err != nil {
			lastErr = err
			continue
		}
		deletedSnapshots++
	}

	fields := []zap.Field{
		zap.Duration("elapsedTime", time.Since(startTime)),
		zap.Int("snapshots", snapshots),
		zap.Int("deletedSnapshots", deletedSnapshots),
		zap.Int64("deletedUsers", deletedUsers),
	}
	if lastErr != nil {
		d.logger.Error("Finished deleting the segment users of stopped holdout groups with errors",
			append(fields, zap.Error(lastErr))...,
		)
		return lastErr
	}
	d.logger.Info("Finished deleting the segment users of stopped holdout groups", fields...)
	return nil
}

// expired reports whether the rows of the snapshot can be deleted. Rows
// whose group cannot be read, because it is deleted or has no row at all,
// can: every reader of the rows starts from a group it has read.
func (d *segmentSnapshotDeleter) expired(
	ctx context.Context,
	snapshot v2hs.SegmentUserSnapshot,
	now time.Time,
) (bool, error) {
	group, err := d.holdoutStorage.GetHoldoutGroup(ctx, snapshot.GroupID, snapshot.EnvironmentID)
	if err != nil {
		if errors.Is(err, v2hs.ErrHoldoutGroupNotFound) {
			d.logger.Warn("Found segment users of a holdout group that does not exist",
				zap.String("environmentId", snapshot.EnvironmentID),
				zap.String("id", snapshot.GroupID),
			)
			return true, nil
		}
		d.logger.Error("Failed to get the holdout group",
			zap.Error(err),
			zap.String("environmentId", snapshot.EnvironmentID),
			zap.String("id", snapshot.GroupID),
		)
		return false, err
	}
	return domain.SegmentUserSnapshotExpired(group.HoldoutGroup, now), nil
}

// delete removes the rows of the snapshot, batchSize of them per statement,
// until a statement finds fewer than that. It returns how many rows it
// deleted, also when it fails part of the way.
func (d *segmentSnapshotDeleter) delete(
	ctx context.Context,
	snapshot v2hs.SegmentUserSnapshot,
) (int64, error) {
	var total int64
	for {
		deleted, err := d.holdoutStorage.DeleteSegmentUserSnapshot(
			ctx, snapshot.GroupID, snapshot.EnvironmentID, d.batchSize,
		)
		total += deleted
		if err != nil {
			d.logger.Error("Failed to delete the segment users of a holdout group",
				zap.Error(err),
				zap.String("environmentId", snapshot.EnvironmentID),
				zap.String("id", snapshot.GroupID),
				zap.Int64("deletedUsers", total),
			)
			return total, err
		}
		if deleted < d.batchSize {
			d.logger.Info("Deleted the segment users of a holdout group",
				zap.String("environmentId", snapshot.EnvironmentID),
				zap.String("id", snapshot.GroupID),
				zap.Int64("deletedUsers", total),
			)
			return total, nil
		}
	}
}
