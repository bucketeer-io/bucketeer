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
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres/mock"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// scanCoverageRow fills the destinations of one row of the coverage
// statement. A nil dismissedAt leaves the three dismissal columns NULL, the
// way the LEFT JOIN returns a flag that is not dismissed.
func scanCoverageRow(featureID string, removedAt int64, dismissedAt *int64) func(dest ...any) error {
	return func(dest ...any) error {
		*(dest[0].(*string)) = featureID
		*(dest[1].(*string)) = "name of " + featureID
		*(dest[2].(*int64)) = 100
		*(dest[3].(*bool)) = true
		*(dest[4].(*string)) = "maintainer@example.com"
		*(dest[5].(*int64)) = removedAt
		if dismissedAt != nil {
			*(dest[6].(*sql.NullString)) = sql.NullString{String: "internal tool", Valid: true}
			*(dest[7].(*sql.NullString)) = sql.NullString{String: "admin@example.com", Valid: true}
			*(dest[8].(*sql.NullInt64)) = sql.NullInt64{Int64: *dismissedAt, Valid: true}
		}
		return nil
	}
}

func TestListCoverageEntries(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	dismissed, open := true, false

	t.Run("invalid cursor", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		for _, cursor := range []string{"nope", "-1"} {
			_, next, total, err := storage.ListCoverageEntries(context.Background(), v2hs.ListCoverageEntriesParams{
				Cursor: cursor,
			})
			assert.Zero(t, next)
			assert.Zero(t, total)
			assert.ErrorIs(t, err, v2hs.ErrInvalidCursor)
		}
	})

	patterns := []struct {
		desc      string
		dismissed *bool
		condition string
	}{
		{desc: "every entry", dismissed: nil, condition: ""},
		{desc: "dismissed entries", dismissed: &dismissed, condition: " AND d.feature_id IS NOT NULL"},
		{desc: "open entries", dismissed: &open, condition: " AND d.feature_id IS NULL"},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := newHoldoutStorageWithMock(t, controller)
			dismissedAt := int64(150)
			rows := mock.NewMockRows(controller)
			rows.EXPECT().Close().Return(nil)
			rows.EXPECT().Next().Return(true).Times(2)
			rows.EXPECT().Next().Return(false)
			gomock.InOrder(
				rows.EXPECT().Scan(gomock.Any()).DoAndReturn(scanCoverageRow("new", 0, nil)),
				rows.EXPECT().Scan(gomock.Any()).DoAndReturn(scanCoverageRow("old", 120, &dismissedAt)),
			)
			rows.EXPECT().Err().Return(nil)
			storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
				gomock.Any(), gomock.Any(), gomock.Any(),
			).DoAndReturn(func(_ context.Context, query string, args ...any) (postgres.Rows, error) {
				assert.True(t, strings.HasPrefix(query, selectCoverageEntriesSQL))
				assert.Equal(
					t,
					p.condition+" ORDER BY f.created_at DESC, f.id ASC LIMIT $5 OFFSET $6",
					strings.TrimPrefix(query, selectCoverageEntriesSQL),
				)
				assert.Equal(t, []any{"hg", "env", int64(10), int64(200), 20, 40}, args)
				return rows, nil
			})
			count := mock.NewMockRow(controller)
			count.EXPECT().Scan(gomock.Any()).DoAndReturn(func(dest ...any) error {
				*(dest[0].(*int64)) = 42
				return nil
			})
			storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
				gomock.Any(), gomock.Any(), gomock.Any(),
			).DoAndReturn(func(_ context.Context, query string, args ...any) postgres.Row {
				assert.Equal(t, countCoverageEntriesSQL+p.condition, query)
				assert.Equal(t, []any{"hg", "env", int64(10), int64(200)}, args)
				return count
			})

			entries, next, total, err := storage.ListCoverageEntries(
				context.Background(),
				v2hs.ListCoverageEntriesParams{
					EnvironmentID: "env",
					GroupID:       "hg",
					CreatedFrom:   10,
					CreatedBefore: 200,
					Dismissed:     p.dismissed,
					PageSize:      20,
					Cursor:        "40",
				},
			)
			require.NoError(t, err)
			assert.Equal(t, 42, next)
			assert.Equal(t, int64(42), total)
			require.Len(t, entries, 2)
			assert.Equal(t, &proto.HoldoutGroupCoverageEntry{
				FeatureId:         "new",
				FeatureName:       "name of new",
				FeatureCreatedAt:  100,
				FeatureEnabled:    true,
				FeatureMaintainer: "maintainer@example.com",
			}, entries[0].HoldoutGroupCoverageEntry)
			assert.Equal(t, &proto.HoldoutGroupCoverageEntry{
				FeatureId:         "old",
				FeatureName:       "name of old",
				FeatureCreatedAt:  100,
				FeatureEnabled:    true,
				FeatureMaintainer: "maintainer@example.com",
				RemovedAt:         120,
				Dismissal: &proto.HoldoutGroupCoverageDismissal{
					HoldoutGroupId: "hg",
					FeatureId:      "old",
					EnvironmentId:  "env",
					Note:           "internal tool",
					DismissedBy:    "admin@example.com",
					DismissedAt:    150,
				},
			}, entries[1].HoldoutGroupCoverageEntry)
		})
	}

	t.Run("query error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, assert.AnError)
		_, _, _, err := storage.ListCoverageEntries(context.Background(), v2hs.ListCoverageEntriesParams{PageSize: 1})
		assert.ErrorIs(t, err, assert.AnError)
	})

	t.Run("count error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		rows := mock.NewMockRows(controller)
		rows.EXPECT().Close().Return(nil)
		rows.EXPECT().Next().Return(false)
		rows.EXPECT().Err().Return(nil)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(rows, nil)
		count := mock.NewMockRow(controller)
		count.EXPECT().Scan(gomock.Any()).Return(assert.AnError)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(count)
		_, _, _, err := storage.ListCoverageEntries(context.Background(), v2hs.ListCoverageEntriesParams{PageSize: 1})
		assert.ErrorIs(t, err, assert.AnError)
	})
}

func TestGetCoverageEntry(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	params := v2hs.GetCoverageEntryParams{
		EnvironmentID: "env",
		GroupID:       "hg",
		FeatureID:     "flag",
		CreatedFrom:   10,
		CreatedBefore: 200,
	}

	t.Run("not an entry", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).Return(postgres.ErrNoRows)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(row)
		_, err := storage.GetCoverageEntry(context.Background(), params)
		assert.ErrorIs(t, err, v2hs.ErrCoverageEntryNotFound)
	})

	t.Run("scan error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).Return(assert.AnError)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(row)
		_, err := storage.GetCoverageEntry(context.Background(), params)
		assert.ErrorIs(t, err, assert.AnError)
	})

	t.Run("entry", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		dismissedAt := int64(150)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).DoAndReturn(scanCoverageRow("flag", 0, &dismissedAt))
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, query string, args ...any) postgres.Row {
			assert.Equal(t, selectCoverageEntriesSQL+" AND f.id = $5", query)
			assert.Equal(t, []any{"hg", "env", int64(10), int64(200), "flag"}, args)
			return row
		})
		entry, err := storage.GetCoverageEntry(context.Background(), params)
		require.NoError(t, err)
		assert.Equal(t, "flag", entry.FeatureId)
		require.NotNil(t, entry.Dismissal)
		assert.Equal(t, "hg", entry.Dismissal.HoldoutGroupId)
		assert.Equal(t, "env", entry.Dismissal.EnvironmentId)
		assert.Equal(t, "flag", entry.Dismissal.FeatureId)
		assert.Equal(t, int64(150), entry.Dismissal.DismissedAt)
	})
}

func TestCoverageDismissals(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)

	t.Run("upsert", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, query string, args ...any) (postgres.Result, error) {
			assert.Equal(t, upsertCoverageDismissalSQL, query)
			assert.Equal(t, []any{"hg", "env", "flag", "internal tool", "admin@example.com", int64(150)}, args)
			return nil, nil
		})
		err := storage.UpsertCoverageDismissal(context.Background(), &domain.CoverageDismissal{
			HoldoutGroupCoverageDismissal: &proto.HoldoutGroupCoverageDismissal{
				HoldoutGroupId: "hg",
				FeatureId:      "flag",
				EnvironmentId:  "env",
				Note:           "internal tool",
				DismissedBy:    "admin@example.com",
				DismissedAt:    150,
			},
		})
		assert.NoError(t, err)
	})

	t.Run("upsert error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, assert.AnError)
		err := storage.UpsertCoverageDismissal(context.Background(), &domain.CoverageDismissal{
			HoldoutGroupCoverageDismissal: &proto.HoldoutGroupCoverageDismissal{},
		})
		assert.ErrorIs(t, err, assert.AnError)
	})

	t.Run("get missing", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).Return(postgres.ErrNoRows)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(row)
		_, err := storage.GetCoverageDismissal(context.Background(), "env", "hg", "flag")
		assert.ErrorIs(t, err, v2hs.ErrCoverageDismissalNotFound)
	})

	t.Run("get", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		row := mock.NewMockRow(controller)
		row.EXPECT().Scan(gomock.Any()).DoAndReturn(func(dest ...any) error {
			*(dest[0].(*string)) = "hg"
			*(dest[1].(*string)) = "flag"
			*(dest[2].(*string)) = "env"
			*(dest[3].(*string)) = "internal tool"
			*(dest[4].(*string)) = "admin@example.com"
			*(dest[5].(*int64)) = 150
			return nil
		})
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, query string, args ...any) postgres.Row {
			assert.Equal(t, selectCoverageDismissalSQL, query)
			assert.Equal(t, []any{"hg", "env", "flag"}, args)
			return row
		})
		dismissal, err := storage.GetCoverageDismissal(context.Background(), "env", "hg", "flag")
		require.NoError(t, err)
		assert.Equal(t, &proto.HoldoutGroupCoverageDismissal{
			HoldoutGroupId: "hg",
			FeatureId:      "flag",
			EnvironmentId:  "env",
			Note:           "internal tool",
			DismissedBy:    "admin@example.com",
			DismissedAt:    150,
		}, dismissal.HoldoutGroupCoverageDismissal)
	})

	t.Run("delete none", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		assert.NoError(t, storage.DeleteCoverageDismissals(context.Background(), "env", "hg", nil))
	})

	t.Run("delete", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).DoAndReturn(func(_ context.Context, query string, args ...any) (postgres.Result, error) {
			assert.Contains(t, query, "feature_id IN ($3, $4)")
			assert.Equal(t, []any{"hg", "env", "a", "b"}, args)
			return nil, nil
		})
		assert.NoError(t, storage.DeleteCoverageDismissals(context.Background(), "env", "hg", []string{"a", "b"}))
	})

	t.Run("delete error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, assert.AnError)
		err := storage.DeleteCoverageDismissals(context.Background(), "env", "hg", []string{"a"})
		assert.ErrorIs(t, err, assert.AnError)
	})
}
