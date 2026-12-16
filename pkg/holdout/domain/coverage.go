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

package domain

import (
	"strings"
	"unicode/utf8"

	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// MaxCoverageNoteLength is the largest number of characters the note of a
// coverage dismissal may have.
const MaxCoverageNoteLength = 1000

var (
	ErrCoverageNoteRequired = pkgErr.NewErrorInvalidArgEmpty(
		pkgErr.HoldoutPackageName, "note is required", "note",
	).WithMessageKey("HoldoutCoverageNoteRequired")
	ErrCoverageNoteTooLong = pkgErr.NewErrorInvalidArgNotMatchFormat(
		pkgErr.HoldoutPackageName, "note is too long", "note",
	).WithMessageKey("HoldoutCoverageNoteTooLong")
	ErrCoverageFeatureIDNotCanonical = pkgErr.NewErrorInvalidArgNotMatchFormat(
		pkgErr.HoldoutPackageName, "feature_id must use its canonical spelling", "feature_id",
	)
)

// CoverageEntry is a flag in the coverage report of a group.
type CoverageEntry struct {
	*featureproto.HoldoutGroupCoverageEntry
}

// CoverageDismissal is the dismissal of an entry of the coverage report.
type CoverageDismissal struct {
	*featureproto.HoldoutGroupCoverageDismissal
}

// CoveragePeriod returns the period [start, end) that the coverage report of
// the group covers: the report lists flags created in it.
//
// The period starts at start_at. It ends where the internal experiments of
// the group end: at stopped_at after a manual stop and at stop_at after a
// scheduled one. A group that has not stopped is covered up to now, and not
// past its stop_at, so that the report does not change when a scheduled stop
// is carried out after stop_at. The period is empty, with end equal to
// start, while start_at is in the future.
//
// neverStarted says that the group was stopped without having started. Such
// a group held no user out, so no flag reached a held-out user of it and its
// period is empty. The group does not say so itself: its status and its
// times are those of a group that ran until its scheduled stop.
func (g *HoldoutGroup) CoveragePeriod(now int64, neverStarted bool) (start, end int64) {
	start = g.StartAt
	if neverStarted {
		return start, start
	}
	switch g.Status {
	case featureproto.HoldoutGroup_STOPPED, featureproto.HoldoutGroup_FORCE_STOPPED:
		end = InternalExperimentStopAt(g.HoldoutGroup)
	default:
		end = min(now, g.StopAt)
	}
	if end < start {
		end = start
	}
	return start, end
}

// CanChangeCoverage reports whether an entry of the coverage report of the
// group can be dismissed or restored. A dismissal is a note on the group, so
// it follows the rule of the name and the description: any status, until the
// group is archived or deleted.
func (g *HoldoutGroup) CanChangeCoverage() error {
	if g.Deleted || g.Archived {
		return ErrInvalidStatus
	}
	return nil
}

// NewCoverageDismissal validates the note and builds the dismissal of the
// flag in the coverage report of the group.
func NewCoverageDismissal(
	groupID, environmentID, featureID, note, dismissedBy string,
	now int64,
) (*CoverageDismissal, error) {
	note = strings.TrimSpace(note)
	if note == "" {
		return nil, ErrCoverageNoteRequired
	}
	if utf8.RuneCountInString(note) > MaxCoverageNoteLength {
		return nil, ErrCoverageNoteTooLong
	}
	return &CoverageDismissal{
		HoldoutGroupCoverageDismissal: &featureproto.HoldoutGroupCoverageDismissal{
			HoldoutGroupId: groupID,
			FeatureId:      featureID,
			EnvironmentId:  environmentID,
			Note:           note,
			DismissedBy:    dismissedBy,
			DismissedAt:    now,
		},
	}, nil
}

// OtherGroupTargets returns, for each flag that is a current target of
// another active group, that group. features are the current target rows of
// the groups in others; a row of selfID or of a group that is not active is
// left out.
func OtherGroupTargets(
	selfID string,
	others []GroupSnapshot,
	features []*HoldoutGroupFeature,
) map[string]GroupSnapshot {
	active := make(map[string]GroupSnapshot, len(others))
	for _, other := range others {
		if other.ID == selfID || !IsActive(other.Status) {
			continue
		}
		active[other.ID] = other
	}
	targets := make(map[string]GroupSnapshot, len(features))
	for _, feature := range features {
		group, ok := active[feature.GetHoldoutGroupId()]
		if !ok || feature.GetRemovedAt() != 0 {
			continue
		}
		targets[feature.GetFeatureId()] = group
	}
	return targets
}
