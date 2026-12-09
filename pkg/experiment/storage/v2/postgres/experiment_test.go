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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres/mock"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

func TestNewExperimentStorage(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	db := NewExperimentStorage(mock.NewMockClient(mockController))
	assert.IsType(t, &experimentStorage{}, db)
}

func TestCreateExperiment(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		setup         func(*experimentStorage)
		input         *domain.Experiment
		environmentId string
		expectedErr   error
	}{
		{
			setup: func(s *experimentStorage) {
				s.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, postgres.ErrDuplicateEntry)
			},
			input: &domain.Experiment{
				Experiment: &proto.Experiment{Id: "id-0"},
			},
			environmentId: "ns0",
			expectedErr:   v2es.ErrExperimentAlreadyExists,
		},
		{
			setup: func(s *experimentStorage) {
				s.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, nil)
			},
			input: &domain.Experiment{
				Experiment: &proto.Experiment{Id: "id-1"},
			},
			environmentId: "ns0",
			expectedErr:   nil,
		},
	}
	for _, p := range patterns {
		ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		defer cancel()
		db := newExperimentStorageWithMock(t, mockController)
		if p.setup != nil {
			p.setup(db)
		}
		err := db.CreateExperiment(ctx, p.input, p.environmentId)
		assert.Equal(t, p.expectedErr, err)
	}
}

func TestUpdateExperiment(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		setup         func(*experimentStorage)
		input         *domain.Experiment
		environmentId string
		expectedErr   error
	}{
		{
			setup: func(s *experimentStorage) {
				result := mock.NewMockResult(mockController)
				result.EXPECT().RowsAffected().Return(int64(0), nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(result, nil)
			},
			input: &domain.Experiment{
				Experiment: &proto.Experiment{Id: "id-0"},
			},
			environmentId: "ns",
			expectedErr:   v2es.ErrExperimentUnexpectedAffectedRows,
		},
		{
			setup: func(s *experimentStorage) {
				result := mock.NewMockResult(mockController)
				result.EXPECT().RowsAffected().Return(int64(1), nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(result, nil)
			},
			input: &domain.Experiment{
				Experiment: &proto.Experiment{Id: "id-0"},
			},
			environmentId: "ns",
			expectedErr:   nil,
		},
	}
	for _, p := range patterns {
		storage := newExperimentStorageWithMock(t, mockController)
		if p.setup != nil {
			p.setup(storage)
		}
		err := storage.UpdateExperiment(context.Background(), p.input, p.environmentId)
		assert.Equal(t, p.expectedErr, err)
	}
}

func TestGetExperiment(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		setup         func(*experimentStorage)
		input         string
		environmentId string
		expected      *domain.Experiment
		expectedErr   error
	}{
		{
			setup: func(s *experimentStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(postgres.ErrNoRows)
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			input:         "",
			environmentId: "ns0",
			expected:      nil,
			expectedErr:   v2es.ErrExperimentNotFound,
		},
		{
			setup: func(s *experimentStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			input:         "id-0",
			environmentId: "ns0",
			expected: &domain.Experiment{
				Experiment: &proto.Experiment{Id: "id-0"},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		storage := newExperimentStorageWithMock(t, mockController)
		if p.setup != nil {
			p.setup(storage)
		}
		_, err := storage.GetExperiment(context.Background(), p.input, p.environmentId)
		assert.Equal(t, p.expectedErr, err)
	}
}

func TestGetExperimentForUpdate(t *testing.T) {
	t.Parallel()
	errQuery := errors.New("query failed")
	// expectLock expects the row of the experiment to be locked, and
	// returns the call for a test to order the read after it.
	expectLock := func(c *gomock.Controller, s *experimentStorage, scanErr error) *gomock.Call {
		row := mock.NewMockRow(c)
		row.EXPECT().Scan(gomock.Any()).Return(scanErr)
		return s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), lockExperimentSQL, "id-0", "ns0",
		).Return(row)
	}
	expectRead := func(c *gomock.Controller, s *experimentStorage, scanErr error) *gomock.Call {
		row := mock.NewMockRow(c)
		row.EXPECT().Scan(gomock.Any()).Return(scanErr)
		return s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
			gomock.Any(), selectExperimentSQL, "id-0", "ns0",
		).Return(row)
	}

	patterns := []struct {
		desc string
		// setup holds every query: the mock rejects a query it does not
		// expect. A case without a read asserts that the experiment is not
		// read when its row is not locked.
		setup       func(*gomock.Controller, *experimentStorage)
		expectedErr error
	}{
		{
			desc: "err: no row to lock, the experiment is not read",
			setup: func(c *gomock.Controller, s *experimentStorage) {
				expectLock(c, s, postgres.ErrNoRows)
			},
			expectedErr: v2es.ErrExperimentNotFound,
		},
		{
			desc: "err: the lock fails, the experiment is not read",
			setup: func(c *gomock.Controller, s *experimentStorage) {
				expectLock(c, s, errQuery)
			},
			expectedErr: errQuery,
		},
		{
			desc: "err: the read fails under the lock",
			setup: func(c *gomock.Controller, s *experimentStorage) {
				gomock.InOrder(expectLock(c, s, nil), expectRead(c, s, errQuery))
			},
			expectedErr: errQuery,
		},
		{
			desc: "success: the row is locked, then read",
			setup: func(c *gomock.Controller, s *experimentStorage) {
				gomock.InOrder(expectLock(c, s, nil), expectRead(c, s, nil))
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			storage := newExperimentStorageWithMock(t, mockController)
			p.setup(mockController, storage)
			experiment, err := storage.GetExperimentForUpdate(context.Background(), "id-0", "ns0")
			assert.Equal(t, p.expectedErr, err)
			if p.expectedErr != nil {
				assert.Nil(t, experiment)
				return
			}
			assert.NotNil(t, experiment)
		})
	}
}

// The lock is a locking read of the row of the experiment and of nothing
// else.
func TestLockExperimentSQL(t *testing.T) {
	t.Parallel()
	assert.Contains(t, lockExperimentSQL, "FOR UPDATE")
	assert.Contains(t, lockExperimentSQL, "experiment")
	assert.NotContains(t, lockExperimentSQL, "goal")
}

func TestListExperiments(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	patterns := []struct {
		setup          func(*experimentStorage)
		params         v2es.ListExperimentsParams
		expected       []*proto.Experiment
		expectedCursor int
		expectedErr    error
	}{
		{
			setup:          nil,
			params:         v2es.ListExperimentsParams{Cursor: "invalid"},
			expected:       nil,
			expectedCursor: 0,
			expectedErr:    v2es.ErrInvalidCursor,
		},
		{
			setup:          nil,
			params:         v2es.ListExperimentsParams{OrderBy: proto.ListExperimentsRequest_OrderBy(-1)},
			expected:       nil,
			expectedCursor: 0,
			expectedErr:    v2es.ErrInvalidOrderBy,
		},
		{
			setup: func(s *experimentStorage) {
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("error"))
			},
			params:         v2es.ListExperimentsParams{EnvironmentID: "ns0"},
			expected:       nil,
			expectedCursor: 0,
			expectedErr:    errors.New("error"),
		},
		{
			setup: func(s *experimentStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(rows, nil)
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			params: v2es.ListExperimentsParams{
				EnvironmentID: "ns0",
				PageSize:      10,
				Cursor:        "5",
			},
			expected:       []*proto.Experiment{},
			expectedCursor: 5,
			expectedErr:    nil,
		},
	}
	for _, p := range patterns {
		storage := newExperimentStorageWithMock(t, mockController)
		if p.setup != nil {
			p.setup(storage)
		}
		experiments, cursor, _, err := storage.ListExperiments(
			context.Background(),
			p.params,
		)
		assert.Equal(t, p.expected, experiments)
		assert.Equal(t, p.expectedCursor, cursor)
		assert.Equal(t, p.expectedErr, err)
	}
}

func TestCountExperimentByStatus(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	patterns := []struct {
		desc        string
		setup       func(*experimentStorage)
		expected    *v2es.ExperimentSummary
		expectedErr error
	}{
		{
			desc: "error",
			setup: func(s *experimentStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(errors.New("error"))
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			expected:    nil,
			expectedErr: errors.New("error"),
		},
		{
			desc: "success",
			setup: func(s *experimentStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			expected:    &v2es.ExperimentSummary{},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := newExperimentStorageWithMock(t, mockController)
			if p.setup != nil {
				p.setup(storage)
			}
			summary, err := storage.GetExperimentSummary(context.Background(), "ns0", nil)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, summary)
		})
	}
}

func newExperimentStorageWithMock(t *testing.T, mockController *gomock.Controller) *experimentStorage {
	t.Helper()
	return &experimentStorage{mock.NewMockQueryExecer(mockController)}
}
