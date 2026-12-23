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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/encoding/protojson"
	goproto "google.golang.org/protobuf/proto"

	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres/mock"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// iterationRow fills the scan destinations in the select order.
func iterationRow(t *testing.T, it *proto.ExperimentIteration) func(dest ...interface{}) error {
	t.Helper()
	column := func(m goproto.Message) interface{} {
		if m == nil || !m.ProtoReflect().IsValid() {
			return nil
		}
		b, err := protojson.Marshal(m)
		require.NoError(t, err)
		return b
	}
	snapshot, enrollment := column(it.FeatureSnapshot), column(it.Enrollment)
	return func(dest ...interface{}) error {
		require.Len(t, dest, 14)
		*dest[0].(*string) = it.Id
		*dest[1].(*string) = it.ExperimentId
		*dest[2].(*int32) = it.Sequence
		*dest[3].(*int32) = it.FeatureVersion
		require.NoError(t, dest[4].(sql.Scanner).Scan(snapshot))
		require.NoError(t, dest[5].(sql.Scanner).Scan(enrollment))
		*dest[6].(*bool) = it.ResetSamplingSeed
		*dest[7].(*int32) = int32(it.Status)
		*dest[8].(*int64) = it.StartAt
		*dest[9].(*int64) = it.StopAt
		*dest[10].(*int64) = it.StoppedAt
		*dest[11].(*string) = it.CreatedBy
		*dest[12].(*int64) = it.CreatedAt
		*dest[13].(*int64) = it.UpdatedAt
		return nil
	}
}

func TestListExperimentIterations(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		setup       func(*experimentStorage)
		expected    []*proto.ExperimentIteration
		expectedErr error
	}{
		{
			desc: "error",
			setup: func(s *experimentStorage) {
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
					gomock.Any(), selectIterationsSQL, "exp-1", "ns0",
				).Return(nil, errors.New("error"))
			},
			expectedErr: errors.New("error"),
		},
		{
			desc: "none",
			setup: func(s *experimentStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
					gomock.Any(), selectIterationsSQL, "exp-1", "ns0",
				).Return(rows, nil)
			},
			expected: []*proto.ExperimentIteration{},
		},
		{
			desc: "rows",
			setup: func(s *experimentStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				gomock.InOrder(
					rows.EXPECT().Next().Return(true),
					rows.EXPECT().Scan(gomock.Any()).DoAndReturn(iterationRow(t, testIterations()[0])),
					rows.EXPECT().Next().Return(true),
					rows.EXPECT().Scan(gomock.Any()).DoAndReturn(iterationRow(t, testIterations()[1])),
					rows.EXPECT().Next().Return(false),
				)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
					gomock.Any(), selectIterationsSQL, "exp-1", "ns0",
				).Return(rows, nil)
			},
			expected: testIterations(),
		},
		{
			desc: "scan error",
			setup: func(s *experimentStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(gomock.Any()).Return(errors.New("scan"))
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
					gomock.Any(), selectIterationsSQL, "exp-1", "ns0",
				).Return(rows, nil)
			},
			expectedErr: errors.New("scan"),
		},
		{
			desc: "rows error",
			setup: func(s *experimentStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(errors.New("rows")).AnyTimes()
				s.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
					gomock.Any(), selectIterationsSQL, "exp-1", "ns0",
				).Return(rows, nil)
			},
			expectedErr: errors.New("rows"),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := newExperimentStorageWithMock(t, mockController)
			p.setup(storage)
			actual, err := storage.ListExperimentIterations(context.Background(), "exp-1", "ns0")
			assert.Equal(t, p.expectedErr, err)
			require.Len(t, actual, len(p.expected))
			for i := range p.expected {
				assert.True(t, goproto.Equal(p.expected[i], actual[i]), "iteration %d", i)
			}
		})
	}
}

// testIterations has one stopped iteration with every column set, and one
// running iteration whose snapshot and enrollment are NULL.
func testIterations() []*proto.ExperimentIteration {
	return []*proto.ExperimentIteration{
		{
			Id:             "it-1",
			ExperimentId:   "exp-1",
			Sequence:       1,
			FeatureVersion: 3,
			FeatureSnapshot: &proto.FeatureSnapshot{
				Variations:   []*featureproto.Variation{{Id: "v1", Value: "a"}, {Id: "v2", Value: "b"}},
				SamplingSeed: "seed",
			},
			Enrollment:        &proto.Enrollment{RuleId: "rule-1", SamplingSeed: "seed"},
			ResetSamplingSeed: true,
			Status:            proto.Experiment_FORCE_STOPPED,
			StartAt:           100,
			StopAt:            300,
			StoppedAt:         200,
			CreatedBy:         "a@example.com",
			CreatedAt:         90,
			UpdatedAt:         200,
		},
		{
			Id:             "it-2",
			ExperimentId:   "exp-1",
			Sequence:       2,
			FeatureVersion: 4,
			Status:         proto.Experiment_RUNNING,
			StartAt:        210,
			StopAt:         300,
			CreatedBy:      "a@example.com",
			CreatedAt:      210,
			UpdatedAt:      210,
		},
	}
}

func TestCreateExperimentIteration(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		execErr     error
		expectedErr error
	}{
		{desc: "duplicate", execErr: postgres.ErrDuplicateEntry, expectedErr: v2es.ErrExperimentAlreadyExists},
		{desc: "error", execErr: errors.New("error"), expectedErr: errors.New("error")},
		{desc: "success"},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := newExperimentStorageWithMock(t, mockController)
			storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
				gomock.Any(), insertIterationSQL, gomock.Any(),
			).Return(nil, p.execErr)
			err := storage.CreateExperimentIteration(
				context.Background(),
				&proto.ExperimentIteration{Id: "it-1", ExperimentId: "exp-1", Sequence: 1},
				"ns0",
			)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateExperimentIteration(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		rows        int64
		expectedErr error
	}{
		{desc: "no row", rows: 0, expectedErr: v2es.ErrExperimentUnexpectedAffectedRows},
		{desc: "success", rows: 1},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := newExperimentStorageWithMock(t, mockController)
			result := mock.NewMockResult(mockController)
			result.EXPECT().RowsAffected().Return(p.rows, nil)
			storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
				gomock.Any(), updateIterationSQL, gomock.Any(),
			).Return(result, nil)
			err := storage.UpdateExperimentIteration(
				context.Background(),
				&proto.ExperimentIteration{Id: "it-1", Status: proto.Experiment_FORCE_STOPPED},
				"ns0",
			)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestGetExperimentIteration(t *testing.T) {
	t.Parallel()
	errQuery := errors.New("query failed")
	fail := func(err error) func(...interface{}) error {
		return func(...interface{}) error { return err }
	}
	patterns := []struct {
		desc        string
		scan        func(...interface{}) error
		expected    *proto.ExperimentIteration
		expectedErr error
	}{
		{desc: "err: not found", scan: fail(postgres.ErrNoRows), expectedErr: v2es.ErrExperimentIterationNotFound},
		{desc: "err: the query fails", scan: fail(errQuery), expectedErr: errQuery},
		{desc: "success", scan: iterationRow(t, testIterations()[0]), expected: testIterations()[0]},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			c := gomock.NewController(t)
			s := newExperimentStorageWithMock(t, c)
			row := mock.NewMockRow(c)
			row.EXPECT().Scan(gomock.Any()).DoAndReturn(p.scan)
			s.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
				gomock.Any(), selectIterationSQL, "it-1", "ns0",
			).Return(row)
			actual, err := s.GetExperimentIteration(context.Background(), "it-1", "ns0")
			assert.Equal(t, p.expectedErr, err)
			assert.True(t, goproto.Equal(p.expected, actual))
		})
	}
}
