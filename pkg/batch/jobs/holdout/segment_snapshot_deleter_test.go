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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs"
	"github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mock"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var segmentSnapshotDeleterNow = time.Date(2026, 12, 1, 3, 15, 0, 0, time.UTC)

// The mock fails a test on any call that is not expected, so the
// expectations of a test are every read and write of its run.
func newSegmentSnapshotDeleterWithMock(
	t *testing.T,
	batchSize int64,
) (*segmentSnapshotDeleter, *storagemock.MockHoldoutStorage, *observer.ObservedLogs) {
	t.Helper()
	storage := storagemock.NewMockHoldoutStorage(gomock.NewController(t))
	core, logs := observer.New(zap.InfoLevel)
	d := NewHoldoutSegmentSnapshotDeleter(storage, jobs.WithLogger(zap.New(core))).(*segmentSnapshotDeleter)
	d.batchSize = batchSize
	d.now = func() time.Time { return segmentSnapshotDeleterNow }
	return d, storage, logs
}

func snapshotOf(groupID string) v2hs.SegmentUserSnapshot {
	return v2hs.SegmentUserSnapshot{GroupID: groupID, EnvironmentID: "env"}
}

// stoppedGroup is a group that stopped the given time before the run.
func stoppedGroup(id string, status featureproto.HoldoutGroup_Status, ago time.Duration) *domain.HoldoutGroup {
	return &domain.HoldoutGroup{HoldoutGroup: &featureproto.HoldoutGroup{
		Id:             id,
		AssignmentType: featureproto.HoldoutGroup_SEGMENT,
		SegmentId:      "segment",
		Status:         status,
		StoppedAt:      segmentSnapshotDeleterNow.Add(-ago).Unix(),
	}}
}

// expectWalk expects the run to meet the given groups in order and then
// find none.
func expectWalk(storage *storagemock.MockHoldoutStorage, groupIDs ...string) {
	after := v2hs.SegmentUserSnapshot{}
	calls := make([]any, 0, len(groupIDs)+1)
	for _, id := range groupIDs {
		next := snapshotOf(id)
		calls = append(calls, storage.EXPECT().NextSegmentUserSnapshot(gomock.Any(), after).Return(&next, nil))
		after = next
	}
	calls = append(calls, storage.EXPECT().NextSegmentUserSnapshot(gomock.Any(), after).Return(nil, nil))
	gomock.InOrder(calls...)
}

// expectDeletes expects one statement for each given result, in order.
func expectDeletes(storage *storagemock.MockHoldoutStorage, groupID string, limit int64, deleted ...int64) {
	calls := make([]any, 0, len(deleted))
	for _, n := range deleted {
		calls = append(
			calls,
			storage.EXPECT().DeleteSegmentUserSnapshot(gomock.Any(), groupID, "env", limit).Return(n, nil),
		)
	}
	gomock.InOrder(calls...)
}

func finishedFields(t *testing.T, logs *observer.ObservedLogs) map[string]any {
	t.Helper()
	entries := logs.FilterMessageSnippet("Finished deleting the segment users of stopped holdout groups").All()
	require.Len(t, entries, 1)
	return entries[0].ContextMap()
}

func TestSegmentSnapshotDeleterDefaults(t *testing.T) {
	t.Parallel()
	d := NewHoldoutSegmentSnapshotDeleter(nil).(*segmentSnapshotDeleter)
	assert.Equal(t, int64(1000), d.batchSize)
	assert.Equal(t, 5*time.Minute, d.opts.Timeout)

	d = NewHoldoutSegmentSnapshotDeleter(nil, jobs.WithTimeout(time.Second)).(*segmentSnapshotDeleter)
	assert.Equal(t, time.Second, d.opts.Timeout)
}

func TestSegmentSnapshotDeleterNoRows(t *testing.T) {
	t.Parallel()
	// No SEGMENT group has users: the run is one read, however many groups
	// have stopped. A HASH group has no rows, so it is never met.
	d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
	expectWalk(storage)

	require.NoError(t, d.Run(context.Background()))
	fields := finishedFields(t, logs)
	assert.EqualValues(t, 0, fields["snapshots"])
	assert.EqualValues(t, 0, fields["deletedSnapshots"])
	assert.EqualValues(t, 0, fields["deletedUsers"])
}

func TestSegmentSnapshotDeleterKeepsAndDeletes(t *testing.T) {
	t.Parallel()
	retention := domain.SegmentUserSnapshotRetention
	serving := func(id string, status featureproto.HoldoutGroup_Status) *domain.HoldoutGroup {
		return &domain.HoldoutGroup{HoldoutGroup: &featureproto.HoldoutGroup{
			Id:             id,
			AssignmentType: featureproto.HoldoutGroup_SEGMENT,
			Status:         status,
		}}
	}
	archived := stoppedGroup("archived-recent", featureproto.HoldoutGroup_STOPPED, time.Hour)
	archived.Archived = true
	archivedExpired := stoppedGroup("archived-expired", featureproto.HoldoutGroup_FORCE_STOPPED, retention+time.Hour)
	archivedExpired.Archived = true
	noStoppedAt := stoppedGroup("no-stopped-at", featureproto.HoldoutGroup_STOPPED, 0)
	noStoppedAt.StoppedAt = 0
	withGoals := stoppedGroup("with-goals", featureproto.HoldoutGroup_STOPPED, retention+time.Hour)
	withGoals.GoalIds = []string{"goal"}
	withGoals.ExperimentId = "experiment"
	withGoals.AnalysisExperimentId = "analysis-experiment"

	patterns := []struct {
		desc    string
		group   *domain.HoldoutGroup
		deleted bool
	}{
		{desc: "running", group: serving("running", featureproto.HoldoutGroup_RUNNING)},
		{desc: "analysis", group: serving("analysis", featureproto.HoldoutGroup_ANALYSIS)},
		{desc: "waiting", group: serving("waiting", featureproto.HoldoutGroup_WAITING)},
		{
			desc:  "stopped an hour ago",
			group: stoppedGroup("recent", featureproto.HoldoutGroup_STOPPED, time.Hour),
		},
		{
			desc:  "force stopped a second less than the retention ago",
			group: stoppedGroup("almost", featureproto.HoldoutGroup_FORCE_STOPPED, retention-time.Second),
		},
		{
			desc:  "stopped exactly the retention ago",
			group: stoppedGroup("exact", featureproto.HoldoutGroup_STOPPED, retention),
		},
		{desc: "stopped without a stopped_at", group: noStoppedAt},
		{desc: "archived and stopped an hour ago", group: archived},
		{
			desc:    "stopped a second more than the retention ago",
			group:   stoppedGroup("expired", featureproto.HoldoutGroup_STOPPED, retention+time.Second),
			deleted: true,
		},
		{
			desc:    "force stopped more than the retention ago",
			group:   stoppedGroup("force-expired", featureproto.HoldoutGroup_FORCE_STOPPED, retention+time.Hour),
			deleted: true,
		},
		{desc: "archived and stopped more than the retention ago", group: archivedExpired, deleted: true},
		{
			desc:    "without goals and stopped more than the retention ago",
			group:   stoppedGroup("no-goals", featureproto.HoldoutGroup_STOPPED, retention+time.Hour),
			deleted: true,
		},
		{desc: "with goals and stopped more than the retention ago", group: withGoals, deleted: true},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
			expectWalk(storage, p.group.Id)
			storage.EXPECT().GetHoldoutGroup(gomock.Any(), p.group.Id, "env").Return(p.group, nil)
			if p.deleted {
				expectDeletes(storage, p.group.Id, 1000, 3)
			}

			require.NoError(t, d.Run(context.Background()))
			fields := finishedFields(t, logs)
			assert.EqualValues(t, 1, fields["snapshots"])
			if p.deleted {
				assert.EqualValues(t, 1, fields["deletedSnapshots"])
				assert.EqualValues(t, 3, fields["deletedUsers"])
			} else {
				assert.EqualValues(t, 0, fields["deletedSnapshots"])
				assert.EqualValues(t, 0, fields["deletedUsers"])
			}
		})
	}
}

func TestSegmentSnapshotDeleterDeletesInBatches(t *testing.T) {
	t.Parallel()
	expired := domain.SegmentUserSnapshotRetention + time.Hour

	t.Run("stops at the statement that deletes less than a batch", func(t *testing.T) {
		t.Parallel()
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
		expectWalk(storage, "hg")
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "env").
			Return(stoppedGroup("hg", featureproto.HoldoutGroup_STOPPED, expired), nil)
		expectDeletes(storage, "hg", 1000, 1000, 1000, 400)

		require.NoError(t, d.Run(context.Background()))
		assert.EqualValues(t, 2400, finishedFields(t, logs)["deletedUsers"])
	})
	t.Run("a snapshot of whole batches takes one statement more", func(t *testing.T) {
		t.Parallel()
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
		expectWalk(storage, "hg")
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "env").
			Return(stoppedGroup("hg", featureproto.HoldoutGroup_STOPPED, expired), nil)
		expectDeletes(storage, "hg", 1000, 1000, 1000, 0)

		require.NoError(t, d.Run(context.Background()))
		fields := finishedFields(t, logs)
		assert.EqualValues(t, 1, fields["deletedSnapshots"])
		assert.EqualValues(t, 2000, fields["deletedUsers"])
	})
	t.Run("the largest snapshot is 100 statements and one more", func(t *testing.T) {
		t.Parallel()
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, segmentSnapshotDeleteBatchSize)
		expectWalk(storage, "hg")
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "env").
			Return(stoppedGroup("hg", featureproto.HoldoutGroup_STOPPED, expired), nil)
		left := int64(domain.MaxSegmentUsers)
		statements := 0
		storage.EXPECT().DeleteSegmentUserSnapshot(gomock.Any(), "hg", "env", segmentSnapshotDeleteBatchSize).
			DoAndReturn(func(_ context.Context, _, _ string, limit int64) (int64, error) {
				statements++
				deleted := min(limit, left)
				left -= deleted
				return deleted, nil
			}).AnyTimes()

		require.NoError(t, d.Run(context.Background()))
		assert.Equal(t, 101, statements)
		assert.EqualValues(t, domain.MaxSegmentUsers, finishedFields(t, logs)["deletedUsers"])
	})
	t.Run("every group is walked and only the expired ones are deleted", func(t *testing.T) {
		t.Parallel()
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 2)
		expectWalk(storage, "a-expired", "b-running", "c-expired", "d-recent")
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "a-expired", "env").
			Return(stoppedGroup("a-expired", featureproto.HoldoutGroup_STOPPED, expired), nil)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "b-running", "env").
			Return(&domain.HoldoutGroup{HoldoutGroup: &featureproto.HoldoutGroup{
				Id:     "b-running",
				Status: featureproto.HoldoutGroup_RUNNING,
			}}, nil)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "c-expired", "env").
			Return(stoppedGroup("c-expired", featureproto.HoldoutGroup_FORCE_STOPPED, expired), nil)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "d-recent", "env").
			Return(stoppedGroup("d-recent", featureproto.HoldoutGroup_STOPPED, time.Hour), nil)
		expectDeletes(storage, "a-expired", 2, 2, 1)
		expectDeletes(storage, "c-expired", 2, 0)

		require.NoError(t, d.Run(context.Background()))
		fields := finishedFields(t, logs)
		assert.EqualValues(t, 4, fields["snapshots"])
		assert.EqualValues(t, 2, fields["deletedSnapshots"])
		assert.EqualValues(t, 3, fields["deletedUsers"])
	})
	t.Run("the same group ID in two environments is two snapshots", func(t *testing.T) {
		t.Parallel()
		d, storage, _ := newSegmentSnapshotDeleterWithMock(t, 1000)
		first := v2hs.SegmentUserSnapshot{GroupID: "hg", EnvironmentID: "env-1"}
		second := v2hs.SegmentUserSnapshot{GroupID: "hg", EnvironmentID: "env-2"}
		gomock.InOrder(
			storage.EXPECT().NextSegmentUserSnapshot(gomock.Any(), v2hs.SegmentUserSnapshot{}).Return(&first, nil),
			storage.EXPECT().NextSegmentUserSnapshot(gomock.Any(), first).Return(&second, nil),
			storage.EXPECT().NextSegmentUserSnapshot(gomock.Any(), second).Return(nil, nil),
		)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "env-1").
			Return(stoppedGroup("hg", featureproto.HoldoutGroup_STOPPED, expired), nil)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "hg", "env-2").
			Return(stoppedGroup("hg", featureproto.HoldoutGroup_STOPPED, time.Hour), nil)
		storage.EXPECT().DeleteSegmentUserSnapshot(gomock.Any(), "hg", "env-1", int64(1000)).Return(int64(5), nil)

		require.NoError(t, d.Run(context.Background()))
	})
}

func TestSegmentSnapshotDeleterGroupThatCannotBeRead(t *testing.T) {
	t.Parallel()

	t.Run("the users of a group that does not exist are deleted", func(t *testing.T) {
		t.Parallel()
		// The read does not return a deleted group either.
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
		expectWalk(storage, "gone")
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "gone", "env").Return(nil, v2hs.ErrHoldoutGroupNotFound)
		expectDeletes(storage, "gone", 1000, 7)

		require.NoError(t, d.Run(context.Background()))
		assert.EqualValues(t, 7, finishedFields(t, logs)["deletedUsers"])
		warnings := logs.FilterMessage("Found segment users of a holdout group that does not exist").All()
		require.Len(t, warnings, 1)
		assert.Equal(t, "gone", warnings[0].ContextMap()["id"])
		assert.Equal(t, "env", warnings[0].ContextMap()["environmentId"])
	})
	t.Run("a group that fails to be read keeps its users and the walk goes on", func(t *testing.T) {
		t.Parallel()
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
		expectWalk(storage, "a-unreadable", "b-expired")
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "a-unreadable", "env").Return(nil, errors.New("db"))
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "b-expired", "env").Return(
			stoppedGroup("b-expired", featureproto.HoldoutGroup_STOPPED, domain.SegmentUserSnapshotRetention+time.Hour),
			nil,
		)
		expectDeletes(storage, "b-expired", 1000, 9)

		assert.EqualError(t, d.Run(context.Background()), "db")
		fields := finishedFields(t, logs)
		assert.EqualValues(t, 2, fields["snapshots"])
		assert.EqualValues(t, 1, fields["deletedSnapshots"])
		assert.EqualValues(t, 9, fields["deletedUsers"])
	})
}

func TestSegmentSnapshotDeleterFailures(t *testing.T) {
	t.Parallel()
	expired := domain.SegmentUserSnapshotRetention + time.Hour

	t.Run("a failed walk ends the run", func(t *testing.T) {
		t.Parallel()
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
		first := snapshotOf("a-expired")
		gomock.InOrder(
			storage.EXPECT().NextSegmentUserSnapshot(gomock.Any(), v2hs.SegmentUserSnapshot{}).Return(&first, nil),
			storage.EXPECT().NextSegmentUserSnapshot(gomock.Any(), first).Return(nil, errors.New("db")),
		)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "a-expired", "env").
			Return(stoppedGroup("a-expired", featureproto.HoldoutGroup_STOPPED, expired), nil)
		expectDeletes(storage, "a-expired", 1000, 4)

		assert.EqualError(t, d.Run(context.Background()), "db")
		fields := finishedFields(t, logs)
		assert.EqualValues(t, 1, fields["deletedSnapshots"])
		assert.EqualValues(t, 4, fields["deletedUsers"])
	})
	t.Run("a failed statement keeps what was deleted and the walk goes on", func(t *testing.T) {
		t.Parallel()
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 2)
		expectWalk(storage, "a-expired", "b-expired")
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "a-expired", "env").
			Return(stoppedGroup("a-expired", featureproto.HoldoutGroup_STOPPED, expired), nil)
		storage.EXPECT().GetHoldoutGroup(gomock.Any(), "b-expired", "env").
			Return(stoppedGroup("b-expired", featureproto.HoldoutGroup_STOPPED, expired), nil)
		gomock.InOrder(
			storage.EXPECT().DeleteSegmentUserSnapshot(gomock.Any(), "a-expired", "env", int64(2)).
				Return(int64(2), nil),
			storage.EXPECT().DeleteSegmentUserSnapshot(gomock.Any(), "a-expired", "env", int64(2)).
				Return(int64(0), errors.New("db")),
		)
		expectDeletes(storage, "b-expired", 2, 1)

		assert.EqualError(t, d.Run(context.Background()), "db")
		fields := finishedFields(t, logs)
		assert.EqualValues(t, 2, fields["snapshots"])
		assert.EqualValues(t, 1, fields["deletedSnapshots"])
		assert.EqualValues(t, 3, fields["deletedUsers"])
	})
	t.Run("a run that is out of time stops and leaves the rest", func(t *testing.T) {
		t.Parallel()
		// The statements already run are committed. The next run starts
		// from the first group again and finds the users that are left.
		d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 2)
		d.opts.Timeout = time.Minute
		first := snapshotOf("a-expired")
		withDeadline := gomock.Cond(func(ctx context.Context) bool {
			deadline, ok := ctx.Deadline()
			return ok && time.Until(deadline) <= time.Minute
		})
		gomock.InOrder(
			storage.EXPECT().NextSegmentUserSnapshot(withDeadline, v2hs.SegmentUserSnapshot{}).Return(&first, nil),
			storage.EXPECT().GetHoldoutGroup(withDeadline, "a-expired", "env").
				Return(stoppedGroup("a-expired", featureproto.HoldoutGroup_STOPPED, expired), nil),
			storage.EXPECT().DeleteSegmentUserSnapshot(withDeadline, "a-expired", "env", int64(2)).
				Return(int64(2), nil),
			storage.EXPECT().DeleteSegmentUserSnapshot(withDeadline, "a-expired", "env", int64(2)).
				Return(int64(0), context.DeadlineExceeded),
			storage.EXPECT().NextSegmentUserSnapshot(withDeadline, first).
				Return(nil, context.DeadlineExceeded),
		)

		assert.ErrorIs(t, d.Run(context.Background()), context.DeadlineExceeded)
		fields := finishedFields(t, logs)
		assert.EqualValues(t, 0, fields["deletedSnapshots"])
		assert.EqualValues(t, 2, fields["deletedUsers"])
	})
}

func TestSegmentSnapshotDeleterReadsTheClockOnce(t *testing.T) {
	t.Parallel()
	// Both groups stopped the same time ago and are judged the same, though
	// the clock moves past the retention between them.
	d, storage, logs := newSegmentSnapshotDeleterWithMock(t, 1000)
	reads := 0
	d.now = func() time.Time {
		reads++
		return segmentSnapshotDeleterNow.Add(time.Duration(reads-1) * time.Hour)
	}
	almost := domain.SegmentUserSnapshotRetention - time.Minute
	expectWalk(storage, "a", "b")
	storage.EXPECT().GetHoldoutGroup(gomock.Any(), "a", "env").
		Return(stoppedGroup("a", featureproto.HoldoutGroup_STOPPED, almost), nil)
	storage.EXPECT().GetHoldoutGroup(gomock.Any(), "b", "env").
		Return(stoppedGroup("b", featureproto.HoldoutGroup_STOPPED, almost), nil)

	require.NoError(t, d.Run(context.Background()))
	assert.Equal(t, 1, reads)
	assert.EqualValues(t, 0, finishedFields(t, logs)["deletedSnapshots"])
}
