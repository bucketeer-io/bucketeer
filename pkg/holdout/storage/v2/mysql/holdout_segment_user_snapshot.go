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

package mysql

import (
	"context"
	_ "embed"
	"errors"

	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	mysqlstorage "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
)

var (
	//go:embed sql/holdout/select_next_segment_user_snapshot.sql
	selectNextSegmentUserSnapshotSQL string
	//go:embed sql/holdout/delete_holdout_group_segment_users.sql
	deleteHoldoutGroupSegmentUsersSQL string
)

func (s *holdoutStorage) NextSegmentUserSnapshot(
	ctx context.Context,
	after v2hs.SegmentUserSnapshot,
) (*v2hs.SegmentUserSnapshot, error) {
	next := &v2hs.SegmentUserSnapshot{}
	err := s.qe.QueryRowContext(
		ctx,
		selectNextSegmentUserSnapshotSQL,
		after.GroupID,
		after.EnvironmentID,
		after.GroupID,
	).Scan(&next.GroupID, &next.EnvironmentID)
	if err != nil {
		if errors.Is(err, mysqlstorage.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return next, nil
}

func (s *holdoutStorage) DeleteSegmentUserSnapshot(
	ctx context.Context,
	groupID, environmentID string,
	limit int64,
) (int64, error) {
	result, err := s.qe.ExecContext(
		ctx,
		deleteHoldoutGroupSegmentUsersSQL,
		groupID,
		environmentID,
		limit,
	)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
