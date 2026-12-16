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
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/wrapperspb"

	domainevent "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// coverageReport reads every page of the coverage report of a group and
// returns its entries by flag ID, with the period of the last page. Other
// tests create flags in the same environment while this one runs, so callers
// look their own flags up and never count the entries.
func coverageReport(
	t *testing.T,
	client featureproto.FeatureServiceClient,
	groupID string,
	dismissed *wrapperspb.BoolValue,
) (map[string]*featureproto.HoldoutGroupCoverageEntry, *featureproto.GetHoldoutGroupCoverageReportResponse) {
	t.Helper()
	entries := map[string]*featureproto.HoldoutGroupCoverageEntry{}
	cursor := ""
	for {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		resp, err := client.GetHoldoutGroupCoverageReport(ctx, &featureproto.GetHoldoutGroupCoverageReportRequest{
			Id:            groupID,
			EnvironmentId: holdoutEnv.id,
			PageSize:      100,
			Cursor:        cursor,
			Dismissed:     dismissed,
		})
		cancel()
		require.NoError(t, err)
		for _, entry := range resp.Entries {
			entries[entry.FeatureId] = entry
		}
		if len(resp.Entries) == 0 || resp.Cursor == cursor {
			return entries, resp
		}
		cursor = resp.Cursor
	}
}

func dismissCoverageEntry(
	t *testing.T,
	client featureproto.FeatureServiceClient,
	groupID, featureID, note string,
) (*featureproto.HoldoutGroupCoverageDismissal, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := client.DismissHoldoutGroupCoverageEntry(ctx, &featureproto.DismissHoldoutGroupCoverageEntryRequest{
		Id: groupID, EnvironmentId: holdoutEnv.id, FeatureId: featureID, Note: note,
	})
	if err != nil {
		return nil, err
	}
	return resp.Dismissal, nil
}

func restoreCoverageEntry(
	t *testing.T,
	client featureproto.FeatureServiceClient,
	groupID, featureID string,
) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, err := client.RestoreHoldoutGroupCoverageEntry(ctx, &featureproto.RestoreHoldoutGroupCoverageEntryRequest{
		Id: groupID, EnvironmentId: holdoutEnv.id, FeatureId: featureID,
	})
	return err
}

// The coverage report of a group lists the flags created during its period
// that are not its targets. An entry is dismissed with a note or added to
// the group; a dismissal can be undone, goes away when the flag is added,
// and never changes the group.
func TestCoverageReport(t *testing.T) {
	servingMu.Lock()
	defer servingMu.Unlock()
	owner := newFeatureClient(t)
	editor := newFeatureClientAs(t, *envEditorAccessTokenPath)
	viewer := newFeatureClientAs(t, *envViewerAccessTokenPath)
	since := time.Now().Unix() - 60

	before := createEnabledFeature(t, owner)
	group := createHoldoutGroup(t, owner, servingHashSpec().request(t))

	t.Run("a group that has not started has an empty report", func(t *testing.T) {
		entries, resp := coverageReport(t, viewer, group.Id, nil)
		assert.Empty(t, entries)
		assert.Equal(t, group.StartAt, resp.PeriodStartAt)
		assert.Equal(t, resp.PeriodStartAt, resp.PeriodEndAt)
		assert.Zero(t, resp.TotalCount)
		_, err := dismissCoverageEntry(t, owner, group.Id, before.Id, "not started")
		requireCode(t, err, codes.NotFound, "a group that has not started has no entry to dismiss")
	})

	// created_at has second precision: the flag created before the group
	// starts must be older than start_at by a whole second.
	waitUntilUnix(t, before.CreatedAt)
	running := startHoldoutGroup(t, owner, group.Id)
	open := createEnabledFeature(t, owner)
	noted := createEnabledFeature(t, owner)
	targeted := createEnabledFeature(t, owner)
	withTarget := addHoldoutFeatures(t, owner, group.Id, target(targeted, "B"))
	// The period of a running group ends now, exclusive, and created_at has
	// second precision: a flag is listed from the second after its creation.
	waitUntilUnix(t, targeted.CreatedAt)

	t.Run("flags created during the period that are not targets are listed", func(t *testing.T) {
		for _, client := range []featureproto.FeatureServiceClient{viewer, editor, owner} {
			entries, resp := coverageReport(t, client, group.Id, nil)
			assert.Equal(t, running.StartAt, resp.PeriodStartAt)
			assert.GreaterOrEqual(t, resp.PeriodEndAt, open.CreatedAt)
			require.Contains(t, entries, open.Id)
			require.Contains(t, entries, noted.Id)
			assert.NotContains(t, entries, before.Id, "created before the period")
			assert.NotContains(t, entries, targeted.Id, "a target of the group")
			entry := entries[open.Id]
			assert.Equal(t, open.Name, entry.FeatureName)
			assert.Equal(t, open.CreatedAt, entry.FeatureCreatedAt)
			assert.True(t, entry.FeatureEnabled)
			assert.Nil(t, entry.Dismissal)
			assert.Zero(t, entry.RemovedAt)
		}
	})

	t.Run("editor and viewer cannot dismiss or restore", func(t *testing.T) {
		for _, client := range []featureproto.FeatureServiceClient{editor, viewer} {
			_, err := dismissCoverageEntry(t, client, group.Id, noted.Id, "denied")
			requireCode(t, err, codes.PermissionDenied)
			requireCode(t, restoreCoverageEntry(t, client, group.Id, noted.Id), codes.PermissionDenied)
		}
	})

	t.Run("a dismissal keeps the note and leaves the group as it is", func(t *testing.T) {
		_, err := dismissCoverageEntry(t, owner, group.Id, noted.Id, "  ")
		requireCode(t, err, codes.InvalidArgument, "the note is required")
		_, err = dismissCoverageEntry(t, owner, group.Id, before.Id, "not an entry")
		requireCode(t, err, codes.NotFound, "a flag created before the period is not an entry")
		_, err = dismissCoverageEntry(t, owner, group.Id, targeted.Id, "not an entry")
		requireCode(t, err, codes.NotFound, "a target is not an entry")

		// updated_at has second precision: a write of the group row after
		// this wait would be visible.
		bumpSecond(t, withTarget)
		dismissal, err := dismissCoverageEntry(t, owner, group.Id, noted.Id, " internal tool ")
		require.NoError(t, err)
		assert.Equal(t, "internal tool", dismissal.Note)
		assert.NotEmpty(t, dismissal.DismissedBy)
		assert.NotZero(t, dismissal.DismissedAt)
		assert.Equal(t, withTarget.UpdatedAt, getHoldoutGroup(t, owner, group.Id).UpdatedAt)

		dismissed, _ := coverageReport(t, viewer, group.Id, wrapperspb.Bool(true))
		require.Contains(t, dismissed, noted.Id)
		assert.Equal(t, "internal tool", dismissed[noted.Id].Dismissal.Note)
		assert.NotContains(t, dismissed, open.Id)
		notDismissed, _ := coverageReport(t, viewer, group.Id, wrapperspb.Bool(false))
		assert.Contains(t, notDismissed, open.Id)
		assert.NotContains(t, notDismissed, noted.Id)

		second, err := dismissCoverageEntry(t, owner, group.Id, noted.Id, "second note")
		require.NoError(t, err)
		assert.Equal(t, "second note", second.Note)
	})

	t.Run("a dismissal is undone", func(t *testing.T) {
		_, err := dismissCoverageEntry(t, owner, group.Id, open.Id, "by mistake")
		require.NoError(t, err)
		require.NoError(t, restoreCoverageEntry(t, owner, group.Id, open.Id))
		requireCode(t, restoreCoverageEntry(t, owner, group.Id, open.Id), codes.NotFound, "the entry is not dismissed")
		entries, _ := coverageReport(t, viewer, group.Id, nil)
		require.Contains(t, entries, open.Id)
		assert.Nil(t, entries[open.Id].Dismissal)
		assert.Equal(t, withTarget.UpdatedAt, getHoldoutGroup(t, owner, group.Id).UpdatedAt)
	})

	t.Run("adding a dismissed flag drops its note", func(t *testing.T) {
		addHoldoutFeatures(t, owner, group.Id, target(noted, "B"))
		entries, _ := coverageReport(t, viewer, group.Id, nil)
		assert.NotContains(t, entries, noted.Id)
		removed := removeHoldoutFeatures(t, owner, group.Id, noted.Id)
		entries, _ = coverageReport(t, viewer, group.Id, nil)
		require.Contains(t, entries, noted.Id)
		assert.Nil(t, entries[noted.Id].Dismissal, "the flag is an open entry again")
		assert.Equal(t, removed.UpdatedAt, entries[noted.Id].RemovedAt)
	})

	t.Run("a target of another group is listed with that group", func(t *testing.T) {
		other := createHoldoutGroup(t, owner, waitingHashSpec().request(t))
		addHoldoutFeatures(t, owner, other.Id, target(open, "B"))
		entries, _ := coverageReport(t, viewer, group.Id, nil)
		require.Contains(t, entries, open.Id)
		assert.Equal(t, other.Id, entries[open.Id].OtherHoldoutGroupId)
		assert.Equal(t, other.Name, entries[open.Id].OtherHoldoutGroupName)
		removeHoldoutFeatures(t, owner, other.Id, open.Id)
	})

	startHoldoutGroupAnalysis(t, owner, group.Id)
	t.Run("during analysis an entry can be dismissed and cannot be added", func(t *testing.T) {
		requireCode(t, tryAddHoldoutFeatures(t, owner, group.Id, target(open, "B")), codes.FailedPrecondition)
		_, err := dismissCoverageEntry(t, owner, group.Id, open.Id, "left out of the analysis")
		require.NoError(t, err)
		require.NoError(t, restoreCoverageEntry(t, owner, group.Id, open.Id))
	})

	stopped := stopHoldoutGroup(t, owner, group.Id)
	waitUntilUnix(t, stopped.StoppedAt)
	after := createEnabledFeature(t, owner)
	t.Run("the report of a stopped group ends where the group stopped", func(t *testing.T) {
		entries, resp := coverageReport(t, viewer, group.Id, nil)
		assert.Equal(t, stopped.StoppedAt, resp.PeriodEndAt)
		assert.Contains(t, entries, open.Id)
		assert.NotContains(t, entries, after.Id, "created after the group stopped")
		_, err := dismissCoverageEntry(t, owner, group.Id, open.Id, "reviewed after the stop")
		require.NoError(t, err)
	})

	archiveHoldoutGroup(t, owner, group.Id)
	t.Run("the report of an archived group is read-only", func(t *testing.T) {
		entries, _ := coverageReport(t, viewer, group.Id, wrapperspb.Bool(true))
		require.Contains(t, entries, open.Id)
		assert.Equal(t, "reviewed after the stop", entries[open.Id].Dismissal.Note)
		_, err := dismissCoverageEntry(t, owner, group.Id, noted.Id, "archived")
		requireCode(t, err, codes.FailedPrecondition)
		requireCode(t, restoreCoverageEntry(t, owner, group.Id, open.Id), codes.FailedPrecondition)
	})

	t.Run("audit log has an entry per dismissal and restore", func(t *testing.T) {
		// Five dismissals succeeded above: two of noted, and one of open in
		// each of RUNNING, ANALYSIS and after the stop. Two were restored.
		requireAuditLogTypeCounts(t, domainevent.Event_HOLDOUT_GROUP, group.Id, since,
			map[domainevent.Event_Type]int{
				domainevent.Event_HOLDOUT_GROUP_STARTED:                  1,
				domainevent.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED: 5,
				domainevent.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED:  2,
				domainevent.Event_HOLDOUT_GROUP_ANALYSIS_STARTED:         1,
				domainevent.Event_HOLDOUT_GROUP_STOPPED:                  1,
				domainevent.Event_HOLDOUT_GROUP_ARCHIVED:                 1,
			},
		)
	})
}

// requireAuditLogTypeCounts waits until the audit log of entityID has, since
// the given time, exactly the wanted number of events of each wanted type.
// It does not look at their order: the audit log is ordered by a timestamp of
// second precision, so events of the same second come back in any order.
func requireAuditLogTypeCounts(
	t *testing.T,
	entityType domainevent.Event_EntityType,
	entityID string,
	since int64,
	want map[domainevent.Event_Type]int,
) {
	t.Helper()
	client := newAuditLogClient(t)
	got := map[domainevent.Event_Type]int{}
	require.Eventually(t, func() bool {
		types, err := listAuditLogTypes(client, entityType, entityID, since)
		if err != nil {
			t.Logf("ListAuditLogs: %v", err)
			return false
		}
		clear(got)
		for _, eventType := range types {
			if _, ok := want[eventType]; ok {
				got[eventType]++
			}
		}
		return reflect.DeepEqual(want, got)
	}, auditLogTimeout, 2*time.Second, "audit log for %s: want %v, got %v", entityID, want, got)
}
