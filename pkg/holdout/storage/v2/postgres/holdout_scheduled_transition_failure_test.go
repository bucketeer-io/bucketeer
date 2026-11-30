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

	"github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres/mock"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestRecordScheduledTransitionFailure(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	failure := &domain.ScheduledTransitionFailure{
		HoldoutGroupID: "hg",
		EnvironmentID:  "env",
		Transition:     domain.ScheduledStart,
		Reason:         proto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND,
		ScheduledAt:    900,
		FirstFailedAt:  1_000,
		LastFailedAt:   1_000,
		Count:          1,
	}

	t.Run("one statement on the failure table", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(),
			upsertScheduledTransitionFailureSQL,
			"hg", "env",
			int32(proto.HoldoutGroupScheduledTransitionFailure_START),
			int32(proto.HoldoutGroupScheduledTransitionFailure_SEGMENT_NOT_FOUND),
			int64(900), int64(1_000), int64(1_000),
		).Return(mock.NewMockResult(controller), nil)
		require.NoError(t, storage.RecordScheduledTransitionFailure(context.Background(), failure))
	})
	t.Run("statement error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), upsertScheduledTransitionFailureSQL, gomock.Any(), gomock.Any(), gomock.Any(),
			gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, errors.New("db"))
		assert.EqualError(t, storage.RecordScheduledTransitionFailure(context.Background(), failure), "db")
	})
}

// Recording a failure must leave the row of the group alone: its updated_at
// is what change detection reads. The only table the statements name is
// holdout_group_scheduled_transition_failure.
func TestScheduledTransitionFailureStatementsDoNotTouchTheGroup(t *testing.T) {
	t.Parallel()
	for name, statement := range map[string]string{
		"upsert": upsertScheduledTransitionFailureSQL,
		"mark":   updateScheduledStartMissedSQL,
	} {
		assert.Contains(t, statement, "holdout_group_scheduled_transition_failure", name)
		for _, word := range strings.FieldsFunc(statement, func(r rune) bool {
			return r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9')
		}) {
			assert.NotEqual(t, "holdout_group", word, name)
			assert.NotEqual(t, "updated_at", word, name)
		}
	}
}

func TestMarkScheduledStartMissed(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)

	t.Run("marks the start failure of that start_at", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(),
			updateScheduledStartMissedSQL,
			"hg", "env", int32(proto.HoldoutGroupScheduledTransitionFailure_START), int64(900),
		).Return(mock.NewMockResult(controller), nil)
		require.NoError(t, storage.MarkScheduledStartMissed(context.Background(), "env", "hg", 900))
	})
	t.Run("statement error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
			gomock.Any(), updateScheduledStartMissedSQL, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		).Return(nil, errors.New("db"))
		assert.EqualError(t, storage.MarkScheduledStartMissed(context.Background(), "env", "hg", 900), "db")
	})
}

func TestListScheduledTransitionFailures(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)

	t.Run("no groups, no query", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		failures, err := storage.ListScheduledTransitionFailures(context.Background(), "env", nil)
		require.NoError(t, err)
		assert.Empty(t, failures)
	})
	t.Run("the stored failures of the groups", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		rows := mock.NewMockRows(controller)
		rows.EXPECT().Close().Return(nil)
		rows.EXPECT().Next().Return(true)
		rows.EXPECT().Scan(gomock.Any()).DoAndReturn(func(dest ...any) error {
			*(dest[0].(*string)) = "hg-2"
			*(dest[1].(*string)) = "env"
			*(dest[2].(*int32)) = int32(proto.HoldoutGroupScheduledTransitionFailure_START)
			*(dest[3].(*int32)) = int32(proto.HoldoutGroupScheduledTransitionFailure_PERIOD_OVERLAP)
			*(dest[4].(*int64)) = 900
			*(dest[5].(*int64)) = 1_000
			*(dest[6].(*int64)) = 1_600
			*(dest[7].(*int32)) = 3
			*(dest[8].(*bool)) = true
			return nil
		})
		rows.EXPECT().Next().Return(false)
		rows.EXPECT().Err().Return(nil)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
			gomock.Any(),
			gomock.Cond(func(q any) bool {
				query := q.(string)
				return strings.Contains(query, "FROM holdout_group_scheduled_transition_failure") &&
					strings.Contains(query, "holdout_group_id IN (") &&
					strings.Count(query, ",") == 8+1
			}),
			"env", "hg-1", "hg-2",
		).Return(rows, nil)
		failures, err := storage.ListScheduledTransitionFailures(context.Background(), "env", []string{"hg-1", "hg-2"})
		require.NoError(t, err)
		assert.Equal(t, []*domain.ScheduledTransitionFailure{{
			HoldoutGroupID: "hg-2",
			EnvironmentID:  "env",
			Transition:     domain.ScheduledStart,
			Reason:         proto.HoldoutGroupScheduledTransitionFailure_PERIOD_OVERLAP,
			ScheduledAt:    900,
			FirstFailedAt:  1_000,
			LastFailedAt:   1_600,
			Count:          3,
			StartMissed:    true,
		}}, failures)
	})
	t.Run("query error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
			gomock.Any(), gomock.Any(), "env", "hg-1",
		).Return(nil, errors.New("db"))
		_, err := storage.ListScheduledTransitionFailures(context.Background(), "env", []string{"hg-1"})
		assert.EqualError(t, err, "db")
	})
	t.Run("scan error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		rows := mock.NewMockRows(controller)
		rows.EXPECT().Close().Return(nil)
		rows.EXPECT().Next().Return(true)
		rows.EXPECT().Scan(gomock.Any()).Return(errors.New("scan"))
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
			gomock.Any(), gomock.Any(), "env", "hg-1",
		).Return(rows, nil)
		_, err := storage.ListScheduledTransitionFailures(context.Background(), "env", []string{"hg-1"})
		assert.EqualError(t, err, "scan")
	})
	t.Run("rows error", func(t *testing.T) {
		storage := newHoldoutStorageWithMock(t, controller)
		rows := mock.NewMockRows(controller)
		rows.EXPECT().Close().Return(nil)
		rows.EXPECT().Next().Return(false)
		rows.EXPECT().Err().Return(errors.New("rows"))
		storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
			gomock.Any(), gomock.Any(), "env", "hg-1",
		).Return(rows, nil)
		_, err := storage.ListScheduledTransitionFailures(context.Background(), "env", []string{"hg-1"})
		assert.EqualError(t, err, "rows")
	})
}
