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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/wrapperspb"

	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	btproto "github.com/bucketeer-io/bucketeer/v2/proto/batch"
	domainevent "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// A scheduled start that fails leaves its failure on the group, and the
// HoldoutGroupStatusUpdater tries the start again on its next run.
//
// The start is made to fail by deleting the segment of a WAITING SEGMENT
// group before its start_at: a segment can be deleted until a group that
// references it is serving. The dev cron runs the same job every minute, so
// a failure count can be higher than the number of runs the test triggers;
// the assertions only rely on it growing.
//
// Both groups stop being due before their subtest ends (one is rescheduled,
// the other is stopped), and servingMu is held throughout: while a group
// whose start fails is due, every run of the job returns the error of that
// start, which would fail runBatchJob in another test.
func TestScheduledTransitionFailure(t *testing.T) {
	servingMu.Lock()
	defer servingMu.Unlock()
	client := newFeatureClient(t)

	t.Run("a failed start stays on the group and is tried again on the next run", func(t *testing.T) {
		segment := createSegment(t, client)
		now := time.Now().Unix()
		spec := groupSpec{
			assignment: featureproto.HoldoutGroup_SEGMENT, segmentID: segment.Id,
			startAt: now + 10, stopAt: now + 3600,
		}
		group := createHoldoutGroup(t, client, spec.request(t))
		require.Nil(t, group.LastScheduledTransitionFailure)
		deleteSegment(t, client, segment.Id)

		waitUntilUnix(t, spec.startAt)
		first := waitForScheduledTransitionFailure(t, client, group.Id, 1)
		failure := first.LastScheduledTransitionFailure
		assert.Equal(t, featureproto.HoldoutGroup_WAITING, first.Status, "the group stays in its status")
		assert.Equal(t, featureproto.HoldoutGroupScheduledTransitionFailure_START, failure.Transition)
		assert.Equal(t, featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND, failure.Reason)
		assert.GreaterOrEqual(t, failure.FirstFailedAt, spec.startAt)
		assert.GreaterOrEqual(t, failure.LastFailedAt, failure.FirstFailedAt)
		assert.Equal(t, group.UpdatedAt, first.UpdatedAt, "recording the failure does not touch updated_at")
		assert.Equal(t, spec.startAt, first.StartAt)

		// The list carries it too, and a viewer of the environment reads it.
		listed := findHoldoutGroup(t, client, group.Id)
		require.NotNil(t, listed.LastScheduledTransitionFailure)
		assert.Equal(t, failure.Reason, listed.LastScheduledTransitionFailure.Reason)
		viewed := getHoldoutGroup(t, newFeatureClientAs(t, *envViewerAccessTokenPath), group.Id)
		require.NotNil(t, viewed.LastScheduledTransitionFailure)
		assert.Equal(t, failure.Reason, viewed.LastScheduledTransitionFailure.Reason)

		// The next run tries again and fails again: the same failure, counted
		// once more.
		second := waitForScheduledTransitionFailure(t, client, group.Id, failure.Count+1)
		again := second.LastScheduledTransitionFailure
		assert.Equal(t, featureproto.HoldoutGroup_WAITING, second.Status)
		assert.Equal(t, featureproto.HoldoutGroupScheduledTransitionFailure_START, again.Transition)
		assert.Equal(t, featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND, again.Reason)
		assert.Equal(t, failure.FirstFailedAt, again.FirstFailedAt)
		assert.GreaterOrEqual(t, again.LastFailedAt, failure.LastFailedAt)
		assert.Equal(t, group.UpdatedAt, second.UpdatedAt, "a failing group keeps its updated_at on every run")

		// No run changed the group, so none left an audit log entry.
		types, err := listAuditLogTypes(newAuditLogClient(t), domainevent.Event_HOLDOUT_GROUP, group.Id, now-60)
		require.NoError(t, err)
		assert.NotContains(t, types, domainevent.Event_HOLDOUT_GROUP_STARTED)
		assert.NotContains(t, types, domainevent.Event_HOLDOUT_GROUP_UPDATED)

		// A rename leaves the failure; a new start_at clears it.
		renamed := updateHoldoutGroup(t, client, &featureproto.UpdateHoldoutGroupRequest{
			Id: group.Id, Name: wrapperspb.String(newGroupName(t)),
		})
		require.NotNil(t, renamed.LastScheduledTransitionFailure, "an edit of the name leaves the failure")
		startAt, stopAt := farFutureWindow()
		rescheduled := updateHoldoutGroup(t, client, &featureproto.UpdateHoldoutGroupRequest{
			Id: group.Id, StartAt: wrapperspb.Int64(startAt), StopAt: wrapperspb.Int64(stopAt),
		})
		assert.Nil(t, rescheduled.LastScheduledTransitionFailure, "a new start_at clears the failure")
		assert.Nil(t, getHoldoutGroup(t, client, group.Id).LastScheduledTransitionFailure)
		assert.Nil(t, findHoldoutGroup(t, client, group.Id).LastScheduledTransitionFailure)
	})

	t.Run("a group stopped without starting keeps the failure of its start", func(t *testing.T) {
		segment := createSegment(t, client)
		now := time.Now().Unix()
		// The window stays open until the failure of the start is on the
		// group: with a window shorter than the interval of the cron, the
		// job could stop the group without having tried to start it.
		spec := groupSpec{
			assignment: featureproto.HoldoutGroup_SEGMENT, segmentID: segment.Id,
			startAt: now + 10, stopAt: now + 3600,
		}
		group := createHoldoutGroup(t, client, spec.request(t))
		deleteSegment(t, client, segment.Id)

		waitUntilUnix(t, spec.startAt)
		failing := waitForScheduledTransitionFailure(t, client, group.Id, 1)
		require.Equal(t, featureproto.HoldoutGroup_WAITING, failing.Status)
		// A flag created inside the window of the group, which is not one
		// of its targets.
		during := createEnabledFeature(t, client)

		// Only now the window is closed. A new stop_at leaves the failure of
		// the start: start_at is what that failure was scheduled for.
		stopAt := time.Now().Unix() + 5
		closing := updateHoldoutGroup(t, client, &featureproto.UpdateHoldoutGroupRequest{
			Id: group.Id, StopAt: wrapperspb.Int64(stopAt),
		})
		require.Equal(t, featureproto.HoldoutGroup_WAITING, closing.Status)
		require.NotNil(t, closing.LastScheduledTransitionFailure, "an edit of stop_at leaves the failure of the start")

		waitUntilUnix(t, stopAt)
		stopped := waitForStoppedNeverStartedHoldoutGroup(t, client, group.Id)
		failure := stopped.LastScheduledTransitionFailure
		require.NotNil(t, failure, "the stopped group tells why it never started")
		assert.Equal(t, featureproto.HoldoutGroupScheduledTransitionFailure_START, failure.Transition)
		assert.Equal(t, featureproto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND, failure.Reason)
		assert.GreaterOrEqual(t, failure.Count, failing.LastScheduledTransitionFailure.Count)
		assert.Equal(t, failing.LastScheduledTransitionFailure.FirstFailedAt, failure.FirstFailedAt)
		assert.GreaterOrEqual(t, failure.LastFailedAt, failing.LastScheduledTransitionFailure.LastFailedAt)

		// The group held no user out, so its coverage report has an empty
		// period and the flag created inside its window is not an entry.
		entries, report := coverageReport(t, client, group.Id, nil)
		assert.Empty(t, entries)
		assert.Equal(t, stopped.StartAt, report.PeriodStartAt)
		assert.Equal(t, report.PeriodStartAt, report.PeriodEndAt)
		assert.Zero(t, report.TotalCount)
		_, err := dismissCoverageEntry(t, client, group.Id, during.Id, "never started")
		requireCode(t, err, codes.NotFound, "a group that never started has no entry to dismiss")

		archived := archiveHoldoutGroup(t, client, group.Id)
		require.NotNil(t, archived.LastScheduledTransitionFailure, "archiving the group leaves the failure")
	})
}

func deleteSegment(t *testing.T, client featureclient.Client, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, err := client.DeleteSegment(ctx, &featureproto.DeleteSegmentRequest{Id: id, EnvironmentId: holdoutEnv.id})
	require.NoError(t, err)
}

// findHoldoutGroup returns the group as ListHoldoutGroups returns it.
func findHoldoutGroup(t *testing.T, client featureclient.Client, id string) *featureproto.HoldoutGroup {
	t.Helper()
	cursor := ""
	for {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		resp, err := client.ListHoldoutGroups(ctx, &featureproto.ListHoldoutGroupsRequest{
			EnvironmentId: holdoutEnv.id,
			PageSize:      100,
			Cursor:        cursor,
		})
		cancel()
		require.NoError(t, err)
		for _, group := range resp.HoldoutGroups {
			if group.Id == id {
				return group
			}
		}
		require.NotEmpty(t, resp.HoldoutGroups, "holdout group %s is not listed", id)
		cursor = resp.Cursor
	}
}

// triggerStatusUpdater runs the HoldoutGroupStatusUpdater once. Its result
// is not asserted: a run in which a transition fails returns the error of
// that transition, and a run can be skipped when the batch pod is busy.
func triggerStatusUpdater(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, err := newBatchClient(t).ExecuteBatchJob(ctx, &btproto.BatchJobRequest{
		Job: btproto.BatchJob_HoldoutGroupStatusUpdater,
	})
	if err != nil {
		t.Logf("HoldoutGroupStatusUpdater returned: %v", err)
	}
}

// waitForScheduledTransitionFailure runs the HoldoutGroupStatusUpdater and
// waits until the group carries a failure that was counted at least minCount
// times. The cron run of the job counts as well, so the wait covers one.
func waitForScheduledTransitionFailure(
	t *testing.T,
	client featureclient.Client,
	id string,
	minCount int32,
) *featureproto.HoldoutGroup {
	t.Helper()
	triggerStatusUpdater(t)
	var group *featureproto.HoldoutGroup
	require.Eventually(t, func() bool {
		triggerStatusUpdater(t)
		group = getHoldoutGroup(t, client, id)
		return group.LastScheduledTransitionFailure.GetCount() >= minCount
	}, statusUpdaterTimeout, pollInterval,
		"holdout group %s has no scheduled-transition failure counted %d times", id, minCount)
	return group
}

// waitForStoppedNeverStartedHoldoutGroup waits until a group has stopped without
// having started: the scheduled stop has marked StartMissed on the stored
// failure, so holdoutCoveragePeriod returns an empty report period. Status
// can become STOPPED before that mark is visible to the coverage API.
func waitForStoppedNeverStartedHoldoutGroup(
	t *testing.T,
	client featureclient.Client,
	id string,
) *featureproto.HoldoutGroup {
	t.Helper()
	var stopped *featureproto.HoldoutGroup
	require.Eventually(t, func() bool {
		triggerStatusUpdater(t)
		stopped = getHoldoutGroup(t, client, id)
		if stopped.Status != featureproto.HoldoutGroup_STOPPED {
			return false
		}
		if stopped.LastScheduledTransitionFailure == nil {
			return false
		}
		entries, report := coverageReport(t, client, id, nil)
		return len(entries) == 0 &&
			report.TotalCount == 0 &&
			report.PeriodEndAt <= report.PeriodStartAt
	}, statusUpdaterTimeout, pollInterval,
		"holdout group %s did not reach stopped never-started; status %v", id, stopped.GetStatus())
	return stopped
}
