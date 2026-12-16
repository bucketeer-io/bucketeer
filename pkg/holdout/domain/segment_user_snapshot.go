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
	"time"

	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// SegmentUserSnapshotRetention is how long the users copied for a SEGMENT
// group are kept after the group stopped. The copy is read for goal events
// of the serving period that are processed after the stop: the internal
// experiments stay listed for StoppedExperimentEventWindow after it, and the
// subscriber retries an event it could not link for its
// maxRetryGoalEventPeriod more, which is a day where it is deployed. The
// retention is longer than the two together.
const SegmentUserSnapshotRetention = 7 * 24 * time.Hour

// SegmentUserSnapshotExpired reports whether the users copied for the group
// can be deleted at now: the group is STOPPED or FORCE_STOPPED and its
// stopped_at is more than SegmentUserSnapshotRetention in the past. A group
// that is waiting or serving keeps its users, and so does a group without a
// stopped_at. Archiving the group changes nothing. A stopped group never
// starts again, so a group that is expired once stays expired.
func SegmentUserSnapshotExpired(g *featureproto.HoldoutGroup, now time.Time) bool {
	if g.Status != featureproto.HoldoutGroup_STOPPED && g.Status != featureproto.HoldoutGroup_FORCE_STOPPED {
		return false
	}
	if g.StoppedAt <= 0 {
		return false
	}
	return g.StoppedAt < now.Add(-SegmentUserSnapshotRetention).Unix()
}
