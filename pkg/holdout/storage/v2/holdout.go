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

//go:generate mockgen -source=$GOFILE -package=mock -destination=./mock/holdout.go
package v2

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"strconv"
	"time"

	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	ErrHoldoutGroupNotFound = pkgErr.NewErrorNotFound(
		pkgErr.HoldoutPackageName, "holdout group not found", "holdout_group",
	)
	ErrHoldoutGroupAlreadyExists = pkgErr.NewErrorAlreadyExists(
		pkgErr.HoldoutPackageName, "holdout group already exists",
	)
	ErrHoldoutGroupUnexpectedAffectedRows = pkgErr.NewErrorUnexpectedAffectedRows(
		pkgErr.HoldoutPackageName, "unexpected affected rows",
	)
	ErrHoldoutFeatureNotFound = pkgErr.NewErrorNotFound(
		pkgErr.HoldoutPackageName, "holdout group feature not found", "feature_id",
	)
	ErrEnvironmentNotFound = pkgErr.NewErrorNotFound(
		pkgErr.HoldoutPackageName, "environment not found", "environment",
	)
	ErrInvalidCursor = pkgErr.NewErrorInvalidArgNotMatchFormat(
		pkgErr.HoldoutPackageName, "cursor is invalid", "cursor",
	)
	ErrInvalidOrderBy = pkgErr.NewErrorInvalidArgNotMatchFormat(
		pkgErr.HoldoutPackageName, "order_by is invalid", "order_by",
	)
	ErrCoverageEntryNotFound = pkgErr.NewErrorNotFound(
		pkgErr.HoldoutPackageName, "coverage report entry not found", "feature_id",
	)
	ErrCoverageDismissalNotFound = pkgErr.NewErrorNotFound(
		pkgErr.HoldoutPackageName, "coverage dismissal not found", "feature_id",
	)
)

type HoldoutStorage interface {
	CreateHoldoutGroup(ctx context.Context, group *domain.HoldoutGroup) error
	UpdateHoldoutGroup(ctx context.Context, group *domain.HoldoutGroup) error
	GetHoldoutGroup(ctx context.Context, id, environmentID string) (*domain.HoldoutGroup, error)
	GetHoldoutGroupForUpdate(ctx context.Context, id, environmentID string) (*domain.HoldoutGroup, error)
	ListHoldoutGroups(ctx context.Context, params ListHoldoutGroupsParams) ([]*domain.HoldoutGroup, int, int64, error)
	CreateHoldoutGroupFeatures(ctx context.Context, features []*domain.HoldoutGroupFeature) error
	RemoveHoldoutGroupFeature(
		ctx context.Context,
		environmentID, groupID, featureID string,
		removedAt int64,
	) error
	ListCurrentFeatures(
		ctx context.Context,
		environmentID string,
		groupIDs []string,
	) ([]*domain.HoldoutGroupFeature, error)
	// LockEnvironment locks the environment row so concurrent holdout writes serialize.
	LockEnvironment(ctx context.Context, environmentID string) error
	// GetEnvironmentSamplingSeed returns the canonical HASH seed, or empty when the environment has none.
	GetEnvironmentSamplingSeed(ctx context.Context, environmentID string) (string, error)
	ListActiveGroups(ctx context.Context, environmentID string) ([]domain.GroupSnapshot, error)
	// GetLiveServingGroup returns the newest RUNNING or ANALYSIS group that is
	// not deleted or archived, with its current target features attached.
	// ErrHoldoutGroupNotFound when the environment has no serving group.
	GetLiveServingGroup(ctx context.Context, environmentID string) (*domain.HoldoutGroup, error)
	// GetClearedHoldoutUpdatedAt is the updated_at of the newest STOPPED or
	// FORCE_STOPPED group, including archived ones. The empty cache snapshot
	// stores it so a client whose evaluatedAt is still behind the stop gets a
	// full re-evaluation. Returns 0 when the environment has never stopped a group.
	GetClearedHoldoutUpdatedAt(ctx context.Context, environmentID string) (int64, error)
	// CreateSegmentUserSnapshot copies the users the segment includes into
	// holdout_group_segment_user under the group, in one statement that runs
	// in the database, and returns how many users it copied. The users are
	// not loaded into the service.
	CreateSegmentUserSnapshot(ctx context.Context, groupID, segmentID, environmentID string) (int64, error)
	// IsInSegmentUserSnapshot reports whether holdout_group_segment_user
	// has the user under the group: one read by the primary key. The user
	// ID is compared byte for byte, so case and trailing spaces count. It
	// is false for a user the segment did not include when the group
	// started, and also for a group that has no rows: a HASH group, a
	// group that started before the snapshot was written, and a group
	// whose rows have been deleted. The result does not tell these apart.
	IsInSegmentUserSnapshot(ctx context.Context, groupID, environmentID, userID string) (bool, error)
	// CountSegmentUsers counts the users CreateSegmentUserSnapshot would copy
	// for the segment and stops when it has counted limit of them: a result
	// equal to limit means limit or more. Rows of the segment that are not
	// counted, excluded or deleted users, are still read on the way; no index
	// covers state and deleted.
	CountSegmentUsers(ctx context.Context, segmentID, environmentID string, limit int64) (int64, error)
	// NextSegmentUserSnapshot returns the first group, in primary key order
	// after the given one, that has rows in holdout_group_segment_user, and
	// nil when there is none. The zero value of after gives the first group
	// of the table. It is one seek in the primary key, so walking the table
	// with it costs one read per group that has rows, whatever the number
	// of rows. The group is read from the rows alone: it may be missing
	// from holdout_group.
	NextSegmentUserSnapshot(ctx context.Context, after SegmentUserSnapshot) (*SegmentUserSnapshot, error)
	// DeleteSegmentUserSnapshot deletes at most limit rows of the group from
	// holdout_group_segment_user, in one statement, and returns how many it
	// deleted. A result below limit means the statement found no more rows
	// of the group.
	DeleteSegmentUserSnapshot(ctx context.Context, groupID, environmentID string, limit int64) (int64, error)
	// ListLiveFeatureTargets returns current target rows of WAITING, RUNNING, or ANALYSIS groups.
	ListLiveFeatureTargets(ctx context.Context, environmentID, featureID string) ([]domain.FeatureTarget, error)
	// ListMeasuredGroups returns the groups that have an internal experiment
	// and are serving, or stopped at endedSince or later, archived ones
	// included. A scheduled stop is dated by stop_at and a manual stop by
	// stopped_at, which is the stop_at of the internal experiments of the
	// group in each case. Every target row of a group is attached, removed
	// ones included, so a reader can tell which flags the group targeted at
	// a past time. A group without an internal experiment is never returned.
	// The order is start_at, then id; target rows are in added_at, then id
	// order.
	ListMeasuredGroups(ctx context.Context, environmentID string, endedSince int64) ([]*domain.HoldoutGroup, error)
	// UpsertScheduledTransitionFailure stores the failure as the one stored
	// failure of its group, in place of the one stored before. It writes
	// holdout_group_scheduled_transition_failure only: the row of the group,
	// its updated_at included, is not touched. What to store is decided by
	// domain.RecordScheduledTransitionFailure and
	// domain.MarkScheduledStartMissed from the failure stored before, so the
	// caller reads that one and writes this one while it holds the lock on
	// the row of the group.
	UpsertScheduledTransitionFailure(ctx context.Context, failure *domain.ScheduledTransitionFailure) error
	// ListScheduledTransitionFailures returns the stored failures of the
	// groups. A stored failure can be out of date: the reader keeps the ones
	// ScheduledTransitionFailure.AppliesTo accepts.
	ListScheduledTransitionFailures(
		ctx context.Context,
		environmentID string,
		groupIDs []string,
	) ([]*domain.ScheduledTransitionFailure, error)
	// ListCoverageEntries returns one page of the coverage report of the
	// group, the newest flag first, with the offset of the next page and
	// the number of entries the filter matches. An entry is a flag of the
	// environment that was created in [CreatedFrom, CreatedBefore), is not
	// archived or deleted, and has no target row of the group with
	// removed_at = 0. The status of the group is not looked at: the rows
	// of a stopped group keep removed_at = 0. Each entry has the latest
	// removal of the flag from the group and its dismissal.
	ListCoverageEntries(
		ctx context.Context,
		params ListCoverageEntriesParams,
	) ([]*domain.CoverageEntry, int, int64, error)
	// GetCoverageEntry returns the entry ListCoverageEntries would list for
	// the flag, and ErrCoverageEntryNotFound when it would list none.
	GetCoverageEntry(ctx context.Context, params GetCoverageEntryParams) (*domain.CoverageEntry, error)
	// UpsertCoverageDismissal stores the dismissal of a flag in the coverage
	// report of a group. The flag has at most one: a second dismissal
	// replaces the note, the editor and the time of the first.
	UpsertCoverageDismissal(ctx context.Context, dismissal *domain.CoverageDismissal) error
	// GetCoverageDismissal returns the dismissal of the flag in the group,
	// and ErrCoverageDismissalNotFound when the flag is not dismissed.
	GetCoverageDismissal(
		ctx context.Context,
		environmentID, groupID, featureID string,
	) (*domain.CoverageDismissal, error)
	// DeleteCoverageDismissals deletes the dismissals of the flags in the
	// group. A flag that is not dismissed is skipped.
	DeleteCoverageDismissals(ctx context.Context, environmentID, groupID string, featureIDs []string) error
}

// ListCoverageEntriesParams selects one page of the coverage report of a
// group. PageSize is the number of entries to return and must be positive.
// Dismissed nil lists every entry, true the dismissed ones, and false the
// ones that are not dismissed.
type ListCoverageEntriesParams struct {
	EnvironmentID string
	GroupID       string
	CreatedFrom   int64
	CreatedBefore int64
	Dismissed     *bool
	PageSize      int
	Cursor        string
}

// GetCoverageEntryParams selects the entry of one flag in the coverage
// report of a group.
type GetCoverageEntryParams struct {
	EnvironmentID string
	GroupID       string
	FeatureID     string
	CreatedFrom   int64
	CreatedBefore int64
}

// CoverageOffset reads the cursor of ListCoverageEntries: the offset of the
// first entry of the page, 0 when the cursor is empty.
func CoverageOffset(cursor string) (int, error) {
	if cursor == "" {
		return 0, nil
	}
	offset, err := strconv.Atoi(cursor)
	if err != nil || offset < 0 {
		return 0, ErrInvalidCursor
	}
	return offset, nil
}

// MeasuredGroups is the proto stored in the measured groups cache: the
// groups of the environment whose internal experiments the analytics
// pipeline still lists at now, which is until StoppedExperimentEventWindow
// after they stopped. Every writer (batch cacher, subscriber) builds the
// list here so they publish the same one.
func MeasuredGroups(
	ctx context.Context,
	storage HoldoutStorage,
	environmentID string,
	now time.Time,
) (*proto.HoldoutGroups, error) {
	groups, err := storage.ListMeasuredGroups(
		ctx,
		environmentID,
		now.Add(-experimentdomain.StoppedExperimentEventWindow).Unix(),
	)
	if err != nil {
		return nil, err
	}
	list := &proto.HoldoutGroups{HoldoutGroups: make([]*proto.HoldoutGroup, 0, len(groups))}
	for _, group := range groups {
		list.HoldoutGroups = append(list.HoldoutGroups, group.HoldoutGroup)
	}
	return list, nil
}

// ServingSnapshot is the proto stored in the holdout cache.
// A missing group becomes an empty snapshot whose updated_at is the newest
// stop time, so every writer (batch cacher, feature service, subscriber)
// publishes the same revision.
func ServingSnapshot(
	ctx context.Context,
	storage HoldoutStorage,
	environmentID string,
) (*proto.HoldoutGroup, error) {
	group, err := storage.GetLiveServingGroup(ctx, environmentID)
	if err != nil {
		if errors.Is(err, ErrHoldoutGroupNotFound) {
			return clearedServingSnapshot(ctx, storage, environmentID)
		}
		return nil, err
	}
	if group == nil || group.HoldoutGroup == nil {
		return clearedServingSnapshot(ctx, storage, environmentID)
	}
	return group.HoldoutGroup, nil
}

func clearedServingSnapshot(
	ctx context.Context,
	storage HoldoutStorage,
	environmentID string,
) (*proto.HoldoutGroup, error) {
	updatedAt, err := storage.GetClearedHoldoutUpdatedAt(ctx, environmentID)
	if err != nil {
		return nil, err
	}
	return &proto.HoldoutGroup{UpdatedAt: updatedAt}, nil
}

// SegmentUserSnapshot names the group whose rows in
// holdout_group_segment_user make one membership snapshot.
type SegmentUserSnapshot struct {
	GroupID       string
	EnvironmentID string
}

type ListHoldoutGroupsParams struct {
	EnvironmentID  string
	Archived       *bool
	Statuses       []proto.HoldoutGroup_Status
	SearchKeyword  string
	OrderBy        proto.ListHoldoutGroupsRequest_OrderBy
	OrderDirection proto.ListHoldoutGroupsRequest_OrderDirection
	PageSize       int
	Cursor         string
}

// Decimal scans DECIMAL columns into a float64 with three fractional digits on write.
type Decimal float64

func (d *Decimal) Scan(src interface{}) error {
	if src == nil {
		*d = 0
		return nil
	}
	switch v := src.(type) {
	case float64:
		*d = Decimal(v)
	case float32:
		*d = Decimal(v)
	case int64:
		*d = Decimal(v)
	case []byte:
		parsed, err := strconv.ParseFloat(string(v), 64)
		if err != nil {
			return err
		}
		*d = Decimal(parsed)
	case string:
		parsed, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return err
		}
		*d = Decimal(parsed)
	default:
		return fmt.Errorf("holdout: cannot scan %T into decimal", src)
	}
	return nil
}

func (d Decimal) Value() (driver.Value, error) {
	return strconv.FormatFloat(float64(d), 'f', 3, 64), nil
}

func NormalizeGoalIDs(ids []string) []string {
	if ids == nil {
		return []string{}
	}
	return ids
}
