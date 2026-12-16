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

package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres/mock"
)

func TestNextSegmentUserSnapshot(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)

	t.Run("returns the group after the given one", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).DoAndReturn(func(dest ...any) error {
			require.Len(t, dest, 2)
			*(dest[0].(*string)) = "hg-next"
			*(dest[1].(*string)) = "env-next"
			return nil
		})
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(),
			selectNextSegmentUserSnapshotSQL,
			"hg", "env",
		).Return(row)
		next, err := storage.NextSegmentUserSnapshot(
			context.Background(),
			v2hs.SegmentUserSnapshot{GroupID: "hg", EnvironmentID: "env"},
		)
		require.NoError(t, err)
		assert.Equal(t, &v2hs.SegmentUserSnapshot{GroupID: "hg-next", EnvironmentID: "env-next"}, next)
	})
	t.Run("no group is left", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).Return(postgres.ErrNoRows)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(row)
		next, err := storage.NextSegmentUserSnapshot(context.Background(), v2hs.SegmentUserSnapshot{})
		require.NoError(t, err)
		assert.Nil(t, next)
	})
	t.Run("statement error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).Return(errors.New("db"))
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(row)
		next, err := storage.NextSegmentUserSnapshot(context.Background(), v2hs.SegmentUserSnapshot{})
		assert.EqualError(t, err, "db")
		assert.Nil(t, next)
	})
}

func TestDeleteSegmentUserSnapshot(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)

	t.Run("returns the number of deleted users", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		result := mock.NewMockResult(controller)
		result.EXPECT().RowsAffected().Return(int64(1000), nil)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(),
			deleteHoldoutGroupSegmentUsersSQL,
			"hg", "env", int64(1000),
		).Return(result, nil)
		deleted, err := storage.DeleteSegmentUserSnapshot(context.Background(), "hg", "env", 1000)
		require.NoError(t, err)
		assert.Equal(t, int64(1000), deleted)
	})
	t.Run("statement error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, errors.New("db"))
		deleted, err := storage.DeleteSegmentUserSnapshot(context.Background(), "hg", "env", 1000)
		assert.EqualError(t, err, "db")
		assert.Zero(t, deleted)
	})
	t.Run("rows affected error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		result := mock.NewMockResult(controller)
		result.EXPECT().RowsAffected().Return(int64(0), errors.New("rows"))
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(result, nil)
		deleted, err := storage.DeleteSegmentUserSnapshot(context.Background(), "hg", "env", 1000)
		assert.EqualError(t, err, "rows")
		assert.Zero(t, deleted)
	})
}

// No test here runs against a database, so this pins what bounds a
// statement: it deletes the users of one group up to the last user of the
// batch, and the batch is the lowest user IDs up to the limit. The batch is
// not matched with IN: with statistics older than the rows, the planner
// then scans the batch once for every user of the group.
func TestDeleteSegmentUserSnapshotStatement(t *testing.T) {
	t.Parallel()
	statement := strings.Join(strings.Fields(deleteHoldoutGroupSegmentUsersSQL), " ")
	assert.Equal(
		t,
		"DELETE FROM holdout_group_segment_user "+
			"WHERE holdout_group_id = $1 AND environment_id = $2 AND user_id <= ( "+
			"SELECT MAX(user_id) FROM ( "+
			"SELECT user_id FROM holdout_group_segment_user "+
			"WHERE holdout_group_id = $1 AND environment_id = $2 "+
			"ORDER BY user_id ASC LIMIT $3 ) AS batch )",
		statement,
	)
}

// The walk is one seek in the primary key: the comparison is on its leading
// columns, and the order is its order.
func TestNextSegmentUserSnapshotStatement(t *testing.T) {
	t.Parallel()
	statement := strings.Join(strings.Fields(selectNextSegmentUserSnapshotSQL), " ")
	assert.Equal(
		t,
		"SELECT holdout_group_id, environment_id FROM holdout_group_segment_user "+
			"WHERE (holdout_group_id, environment_id) > ($1, $2) "+
			"ORDER BY holdout_group_id ASC, environment_id ASC LIMIT 1",
		statement,
	)
}
