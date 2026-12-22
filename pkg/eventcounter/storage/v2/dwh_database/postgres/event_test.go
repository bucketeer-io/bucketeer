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
	"go.uber.org/zap"

	dwhdatabase "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres/mock"
)

func TestPostgresEventStorageQueryEvaluationCount(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := context.Background()
	startAt := time.Unix(100, 0)
	endAt := time.Unix(200, 0)

	patterns := []struct {
		desc        string
		setup       func(s *eventStorage)
		expected    []*dwhdatabase.EvaluationEventCount
		expectedErr error
	}{
		{
			desc: "success",
			setup: func(s *eventStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
					func(dest ...any) error {
						*(dest[0].(*string)) = "vid1"
						*(dest[1].(*int64)) = int64(1)
						*(dest[2].(*int64)) = int64(2)
						return nil
					},
				)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
					func(dest ...any) error {
						*(dest[0].(*string)) = "vid2"
						*(dest[1].(*int64)) = int64(3)
						*(dest[2].(*int64)) = int64(4)
						return nil
					},
				)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(rows, nil)
			},
			expected: []*dwhdatabase.EvaluationEventCount{
				{VariationID: "vid1", EvaluationUser: 1, EvaluationTotal: 2},
				{VariationID: "vid2", EvaluationUser: 3, EvaluationTotal: 4},
			},
			expectedErr: nil,
		},
		{
			desc: "error: query",
			setup: func(s *eventStorage) {
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("query error"))
			},
			expectedErr: errors.New("query error"),
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := &eventStorage{
				qe:     mock.NewMockTransaction(mockController),
				logger: zap.NewNop(),
			}
			if p.setup != nil {
				p.setup(s)
			}
			actual, err := s.QueryEvaluationCount(ctx, "env", startAt, endAt, "fid", 1)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestPostgresEventStorageQueryGoalCount(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := context.Background()
	startAt := time.Unix(100, 0)
	endAt := time.Unix(200, 0)

	patterns := []struct {
		desc        string
		setup       func(s *eventStorage)
		expected    []*dwhdatabase.GoalEventCount
		expectedErr error
	}{
		{
			desc: "success",
			setup: func(s *eventStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).DoAndReturn(
					func(dest ...any) error {
						*(dest[0].(*string)) = "vid1"
						*(dest[1].(*int64)) = int64(1)
						*(dest[2].(*int64)) = int64(2)
						*(dest[3].(*float64)) = float64(3.5)
						*(dest[4].(*float64)) = float64(1.75)
						*(dest[5].(*float64)) = float64(0.25)
						return nil
					},
				)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).DoAndReturn(
					func(dest ...any) error {
						*(dest[0].(*string)) = "vid2"
						*(dest[1].(*int64)) = int64(3)
						*(dest[2].(*int64)) = int64(4)
						*(dest[3].(*float64)) = float64(5.5)
						*(dest[4].(*float64)) = float64(2.75)
						*(dest[5].(*float64)) = float64(0.5)
						return nil
					},
				)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(rows, nil)
			},
			expected: []*dwhdatabase.GoalEventCount{
				{
					VariationID:       "vid1",
					GoalUser:          1,
					GoalTotal:         2,
					GoalValueTotal:    3.5,
					GoalValueMean:     1.75,
					GoalValueVariance: 0.25,
				},
				{
					VariationID:       "vid2",
					GoalUser:          3,
					GoalTotal:         4,
					GoalValueTotal:    5.5,
					GoalValueMean:     2.75,
					GoalValueVariance: 0.5,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "error: query",
			setup: func(s *eventStorage) {
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("query error"))
			},
			expectedErr: errors.New("query error"),
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := &eventStorage{
				qe:     mock.NewMockTransaction(mockController),
				logger: zap.NewNop(),
			}
			if p.setup != nil {
				p.setup(s)
			}
			actual, err := s.QueryGoalCount(ctx, "env", startAt, endAt, "gid", "fid", 1)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestPostgresEventStorageQueryUserEvaluation(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := context.Background()
	startAt := time.Unix(100, 0)
	endAt := time.Unix(200, 0)
	asOf := time.Unix(150, 0)

	patterns := []struct {
		desc        string
		setup       func(s *eventStorage)
		expected    *dwhdatabase.UserEvaluation
		expectedErr error
	}{
		{
			desc: "success",
			setup: func(s *eventStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).DoAndReturn(
					func(dest ...any) error {
						*(dest[0].(*string)) = "uid"
						*(dest[1].(*string)) = "fid"
						*(dest[2].(*int32)) = int32(1)
						*(dest[3].(*string)) = "vid"
						*(dest[4].(*string)) = "reason"
						*(dest[5].(*int64)) = int64(123)
						return nil
					},
				)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), userEvaluationSQL, "env", "fid", int32(1), "uid", startAt, endAt, asOf,
				).Return(rows, nil)
			},
			expected: &dwhdatabase.UserEvaluation{
				UserID:         "uid",
				FeatureID:      "fid",
				FeatureVersion: 1,
				VariationID:    "vid",
				Reason:         "reason",
				Timestamp:      123,
			},
			expectedErr: nil,
		},
		{
			desc: "error: query",
			setup: func(s *eventStorage) {
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), userEvaluationSQL, "env", "fid", int32(1), "uid", startAt, endAt, asOf,
				).Return(nil, errors.New("query error"))
			},
			expectedErr: errors.New("query error"),
		},
		{
			desc: "error: no results",
			setup: func(s *eventStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(false)
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), userEvaluationSQL, "env", "fid", int32(1), "uid", startAt, endAt, asOf,
				).Return(rows, nil)
			},
			expectedErr: dwhdatabase.ErrPostgresNoResultsFound,
		},
		{
			desc: "error: scan",
			setup: func(s *eventStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(errors.New("scan error"))
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), userEvaluationSQL, "env", "fid", int32(1), "uid", startAt, endAt, asOf,
				).Return(rows, nil)
			},
			expectedErr: errors.New("scan error"),
		},
		{
			desc: "error: unexpected multiple results",
			setup: func(s *eventStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil)
				rows.EXPECT().Next().Return(true)
				s.qe.(*mock.MockTransaction).EXPECT().QueryContext(
					gomock.Any(), userEvaluationSQL, "env", "fid", int32(1), "uid", startAt, endAt, asOf,
				).Return(rows, nil)
			},
			expectedErr: dwhdatabase.ErrPostgresUnexpectedMultipleResults,
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := &eventStorage{
				qe:     mock.NewMockTransaction(mockController),
				logger: zap.NewNop(),
			}
			if p.setup != nil {
				p.setup(s)
			}
			actual, err := s.QueryUserEvaluation(ctx, "env", "uid", "fid", 1, startAt, endAt, asOf)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestPostgresEventStorageQueryUserEvaluationAsOfCutoff(t *testing.T) {
	t.Parallel()

	startAt := time.Unix(100, 0)
	endAt := time.Unix(200, 0)
	asOf := time.Unix(150, 0)
	earlier := dwhdatabase.UserEvaluation{
		UserID: "uid", FeatureID: "fid", FeatureVersion: 1,
		VariationID: "variation-early", Reason: "TARGET", Timestamp: 120,
	}
	equal := dwhdatabase.UserEvaluation{
		UserID: "uid", FeatureID: "fid", FeatureVersion: 1,
		VariationID: "variation-equal", Reason: "TARGET", Timestamp: 150,
	}
	later := dwhdatabase.UserEvaluation{
		UserID: "uid", FeatureID: "fid", FeatureVersion: 1,
		VariationID: "variation-late", Reason: "TARGET", Timestamp: 180,
	}

	patterns := []struct {
		desc        string
		rows        []dwhdatabase.UserEvaluation
		expected    *dwhdatabase.UserEvaluation
		expectedErr error
	}{
		{
			desc:     "evaluation earlier than asOf",
			rows:     []dwhdatabase.UserEvaluation{earlier},
			expected: &earlier,
		},
		{
			desc:     "evaluation at asOf",
			rows:     []dwhdatabase.UserEvaluation{equal},
			expected: &equal,
		},
		{
			desc:        "only later evaluations",
			rows:        []dwhdatabase.UserEvaluation{later},
			expectedErr: dwhdatabase.ErrPostgresNoResultsFound,
		},
		{
			desc:     "later evaluation does not hide the earlier one",
			rows:     []dwhdatabase.UserEvaluation{earlier, later},
			expected: &earlier,
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := &eventStorage{
				qe: &postgresCutoffQueryExecer{
					t:           t,
					evaluations: p.rows,
				},
				logger: zap.NewNop(),
			}
			actual, err := s.QueryUserEvaluation(
				context.Background(), "env", "uid", "fid", 1, startAt, endAt, asOf,
			)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

type postgresCutoffQueryExecer struct {
	t           *testing.T
	evaluations []dwhdatabase.UserEvaluation
}

func (f *postgresCutoffQueryExecer) QueryContext(
	_ context.Context,
	query string,
	args ...interface{},
) (postgres.Rows, error) {
	f.t.Helper()
	assert.Contains(f.t, query, `"timestamp" <= $7`)
	requirePostgresQueryArgs(f.t, args)
	startAt := args[4].(time.Time)
	endAt := args[5].(time.Time)
	asOf := args[6].(time.Time)
	var matched *dwhdatabase.UserEvaluation
	for i := range f.evaluations {
		row := f.evaluations[i]
		ts := time.Unix(row.Timestamp, 0)
		if ts.Before(startAt) || ts.After(endAt) || ts.After(asOf) {
			continue
		}
		if matched == nil || row.Timestamp > matched.Timestamp {
			copied := row
			matched = &copied
		}
	}
	return &postgresEvaluationRows{evaluation: matched}, nil
}

func (f *postgresCutoffQueryExecer) QueryRowContext(
	context.Context, string, ...interface{},
) postgres.Row {
	return nil
}

func (f *postgresCutoffQueryExecer) ExecContext(
	context.Context, string, ...interface{},
) (postgres.Result, error) {
	return nil, errors.New("unused")
}

type postgresEvaluationRows struct {
	evaluation *dwhdatabase.UserEvaluation
	consumed   bool
}

func (r *postgresEvaluationRows) Close() error { return nil }
func (r *postgresEvaluationRows) Err() error   { return nil }

func (r *postgresEvaluationRows) Next() bool {
	if r.evaluation == nil || r.consumed {
		return false
	}
	r.consumed = true
	return true
}

func (r *postgresEvaluationRows) Scan(dest ...interface{}) error {
	*(dest[0].(*string)) = r.evaluation.UserID
	*(dest[1].(*string)) = r.evaluation.FeatureID
	*(dest[2].(*int32)) = r.evaluation.FeatureVersion
	*(dest[3].(*string)) = r.evaluation.VariationID
	*(dest[4].(*string)) = r.evaluation.Reason
	*(dest[5].(*int64)) = r.evaluation.Timestamp
	return nil
}

func requirePostgresQueryArgs(t *testing.T, args []interface{}) {
	t.Helper()
	assert.Equal(t, 7, len(args))
	assert.Equal(t, "env", args[0])
	assert.Equal(t, "fid", args[1])
	assert.Equal(t, int32(1), args[2])
	assert.Equal(t, "uid", args[3])
	assert.Equal(t, time.Unix(100, 0), args[4])
	assert.Equal(t, time.Unix(200, 0), args[5])
	assert.Equal(t, time.Unix(150, 0), args[6])
}
