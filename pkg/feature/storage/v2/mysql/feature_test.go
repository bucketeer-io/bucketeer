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
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	goproto "google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql/mock"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestNewFeatureStorage(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	storage := NewFeatureStorage(mock.NewMockQueryExecer(mockController))
	assert.IsType(t, &featureStorage{}, storage)
}

func TestVariationValueSchemaJSON(t *testing.T) {
	t.Parallel()
	schema := &proto.VariationValueSchema{
		Type: proto.VariationValueSchema_ENUM,
		Validator: &proto.VariationValueSchema_EnumValidator_{
			EnumValidator: &proto.VariationValueSchema_EnumValidator{
				Values: []string{"small", "large"},
			},
		},
	}
	value, err := v2fs.VariationValueSchemaJSON{Val: schema}.Value()
	assert.NoError(t, err)

	var scanned *proto.VariationValueSchema
	err = v2fs.VariationValueSchemaJSONScanner{Val: &scanned}.Scan(value)
	assert.NoError(t, err)
	assert.True(t, goproto.Equal(schema, scanned))

	err = v2fs.VariationValueSchemaJSONScanner{Val: &scanned}.Scan([]byte(`{"type":"ENUM","enumValidator":{"values":["small","large"]},"futureField":"ignored"}`))
	assert.NoError(t, err)
	assert.True(t, goproto.Equal(schema, scanned))

	err = v2fs.VariationValueSchemaJSONScanner{Val: &scanned}.Scan(nil)
	assert.NoError(t, err)
	assert.Nil(t, scanned)

	assert.Nil(t, v2fs.VariationValueSchemaJSONValue(nil))
	assert.Nil(t, v2fs.VariationValueSchemaJSONValue(&proto.VariationValueSchema{}))
	assert.NotNil(t, v2fs.VariationValueSchemaJSONValue(schema))
}

func TestCreateFeatureMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		setup       func(*featureStorage)
		feature     *domain.Feature
		expectedErr error
	}{
		{
			desc: "error",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("error"))
			},
			feature:     &domain.Feature{Feature: &proto.Feature{}},
			expectedErr: errors.New("error"),
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, nil)
			},
			feature:     &domain.Feature{Feature: &proto.Feature{}},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			err := storage.CreateFeature(context.Background(), p.feature, "env")
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateFeatureMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		setup       func(*featureStorage)
		feature     *domain.Feature
		expectedErr error
	}{
		{
			desc: "error",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("error"))
			},
			feature:     &domain.Feature{Feature: &proto.Feature{}},
			expectedErr: errors.New("error"),
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				result := mock.NewMockResult(mockController)
				s.qe.(*mock.MockClient).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(result, nil)
				result.EXPECT().RowsAffected().Return(int64(1), nil)
			},
			feature:     &domain.Feature{Feature: &proto.Feature{}},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			err := storage.UpdateFeature(context.Background(), p.feature, "env")
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateFeatureLastUsedAtMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		setup       func(*featureStorage)
		expectedErr error
	}{
		{
			desc: "error",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), int64(100), "feature-id", "env", int64(100),
				).Return(nil, errors.New("error"))
			},
			expectedErr: errors.New("error"),
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().ExecContext(
					gomock.Any(), gomock.Any(), int64(100), "feature-id", "env", int64(100),
				).Return(nil, nil)
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			err := storage.UpdateFeatureLastUsedAt(context.Background(), "feature-id", "env", 100)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestGetFeatureMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc           string
		setup          func(*featureStorage)
		featureID      string
		expected       *domain.Feature
		expectedErr    error
		expectedCalled bool
	}{
		{
			desc: "error",
			setup: func(s *featureStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(errors.New("feature not found"))
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			featureID:      "feature",
			expected:       nil,
			expectedErr:    errors.New("feature not found"),
			expectedCalled: true,
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			featureID: "feature",
			expected: &domain.Feature{Feature: &proto.Feature{
				AutoOpsSummary: &proto.AutoOpsSummary{},
			}},
			expectedErr:    nil,
			expectedCalled: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			feature, err := storage.GetFeature(context.Background(), p.featureID, "env")
			assert.Equal(t, p.expected, feature)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestGetFeatureByVersionMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		setup       func(*featureStorage)
		expected    *domain.Feature
		expectedErr error
	}{
		{
			desc: "not found",
			setup: func(s *featureStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(mysql.ErrNoRows)
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			expected:    nil,
			expectedErr: v2fs.ErrFeatureNotFound,
		},
		{
			desc: "error",
			setup: func(s *featureStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(errors.New("internal"))
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			expected:    nil,
			expectedErr: errors.New("internal"),
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any(), gomock.Any()).DoAndReturn(
					func(dest ...interface{}) error {
						dest[0].(*mysql.JSONObject).Val.(*proto.Feature).Id = "feature-id"
						*dest[1].(*int64) = 100
						return nil
					},
				)
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			expected: &domain.Feature{Feature: &proto.Feature{
				Id:             "feature-id",
				AutoOpsSummary: &proto.AutoOpsSummary{},
				LastUsedAt:     100,
				LastUsedInfo: &proto.FeatureLastUsedInfo{
					FeatureId:  "feature-id",
					LastUsedAt: 100,
				},
			}},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			feature, err := storage.GetFeatureByVersion(context.Background(), "feature-id", 1, "env")
			assert.Equal(t, p.expected, feature)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestListFeatureMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc           string
		setup          func(*featureStorage)
		params         v2fs.ListFeaturesParams
		expected       []*proto.Feature
		expectedCursor int
		expectedErr    error
	}{
		{
			desc: "error",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("error"))
			},
			params:         v2fs.ListFeaturesParams{},
			expected:       nil,
			expectedCursor: 0,
			expectedErr:    errors.New("error"),
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(rows, nil)
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			params: v2fs.ListFeaturesParams{
				EnvironmentID: "env",
			},
			expected:       []*proto.Feature{},
			expectedCursor: 0,
			expectedErr:    nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			features, cursor, _, err := storage.ListFeatures(
				context.Background(),
				p.params,
			)
			assert.Equal(t, p.expected, features)
			assert.Equal(t, p.expectedCursor, cursor)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestListFeatureFilterByExperiment(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc           string
		setup          func(*featureStorage)
		params         v2fs.ListFeaturesFilteredByExperimentParams
		expected       []*proto.Feature
		expectedCursor int
		expectedErr    error
	}{
		{
			desc: "error",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("error"))
			},
			params:         v2fs.ListFeaturesFilteredByExperimentParams{},
			expected:       nil,
			expectedCursor: 0,
			expectedErr:    errors.New("error"),
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(rows, nil)
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			params: v2fs.ListFeaturesFilteredByExperimentParams{
				ListFeaturesParams: v2fs.ListFeaturesParams{
					EnvironmentID: "env",
				},
			},
			expected:       []*proto.Feature{},
			expectedCursor: 0,
			expectedErr:    nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			features, cursor, _, err := storage.ListFeaturesFilteredByExperiment(
				context.Background(),
				p.params,
			)
			assert.Equal(t, p.expected, features)
			assert.Equal(t, p.expectedCursor, cursor)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestListFeaturesByEnvironmentMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc          string
		setup         func(*featureStorage)
		environmentID string
		expected      []*proto.Feature
		expectedErr   error
	}{
		{
			desc: "error: query fails",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, errors.New("query error"))
			},
			environmentID: "env-id",
			expected:      nil,
			expectedErr:   errors.New("query error"),
		},
		{
			desc: "success: empty result",
			setup: func(s *featureStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), "env-id",
				).Return(rows, nil)
			},
			environmentID: "env-id",
			expected:      []*proto.Feature{},
			expectedErr:   nil,
		},
		{
			desc: "error: scan fails",
			setup: func(s *featureStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(gomock.Any()).Return(errors.New("scan error"))
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), gomock.Any(), "env-id",
				).Return(rows, nil)
			},
			environmentID: "env-id",
			expected:      nil,
			expectedErr:   errors.New("scan error"),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			features, err := storage.ListFeaturesByEnvironment(context.Background(), p.environmentID)
			assert.Equal(t, p.expected, features)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestListFeatureEnvironmentStatesMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	expectedQuery := "SELECT\n    environment_id,\n    enabled,\n    archived\nFROM\n    feature\n" +
		" WHERE id = ? AND  environment_id IN (?, ?) AND deleted = ? \n"

	patterns := []struct {
		desc           string
		setup          func(*featureStorage)
		environmentIDs []string
		expected       []*v2fs.FeatureEnvironmentState
		expectedErr    error
	}{
		{
			desc:           "success: no environment IDs does not query",
			setup:          nil,
			environmentIDs: nil,
			expected:       []*v2fs.FeatureEnvironmentState{},
			expectedErr:    nil,
		},
		{
			desc: "error: query fails",
			setup: func(s *featureStorage) {
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), expectedQuery, "feature-id", "env-1", "env-2", false,
				).Return(nil, errors.New("query error"))
			},
			environmentIDs: []string{"env-1", "env-2"},
			expected:       nil,
			expectedErr:    errors.New("query error"),
		},
		{
			desc: "error: scan fails",
			setup: func(s *featureStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(gomock.Any()).Return(errors.New("scan error"))
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), expectedQuery, "feature-id", "env-1", "env-2", false,
				).Return(rows, nil)
			},
			environmentIDs: []string{"env-1", "env-2"},
			expected:       nil,
			expectedErr:    errors.New("scan error"),
		},
		{
			desc: "success: flag exists in one of the environments",
			setup: func(s *featureStorage) {
				rows := mock.NewMockRows(mockController)
				rows.EXPECT().Close().Return(nil)
				rows.EXPECT().Next().Return(true)
				rows.EXPECT().Scan(gomock.Any()).DoAndReturn(func(dest ...any) error {
					*dest[0].(*string) = "env-2"
					*dest[1].(*bool) = true
					*dest[2].(*bool) = false
					return nil
				})
				rows.EXPECT().Next().Return(false)
				rows.EXPECT().Err().Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryContext(
					gomock.Any(), expectedQuery, "feature-id", "env-1", "env-2", false,
				).Return(rows, nil)
			},
			environmentIDs: []string{"env-1", "env-2"},
			expected: []*v2fs.FeatureEnvironmentState{
				{EnvironmentID: "env-2", Enabled: true, Archived: false},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			states, err := storage.ListFeatureEnvironmentStates(
				context.Background(), "feature-id", p.environmentIDs,
			)
			assert.Equal(t, p.expected, states)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestCountFeaturesByStatus(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc          string
		setup         func(*featureStorage)
		environmentID string
		expected      *proto.FeatureSummary
		expectedErr   error
	}{
		{
			desc: "error",
			setup: func(s *featureStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(errors.New("error"))
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			environmentID: "env",
			expected:      nil,
			expectedErr:   errors.New("error"),
		},
		{
			desc: "success",
			setup: func(s *featureStorage) {
				row := mock.NewMockRow(mockController)
				row.EXPECT().Scan(gomock.Any()).Return(nil)
				s.qe.(*mock.MockClient).EXPECT().QueryRowContext(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(row)
			},
			environmentID: "env",
			expected:      &proto.FeatureSummary{},
			expectedErr:   nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := &featureStorage{qe: mock.NewMockClient(mockController)}
			if p.setup != nil {
				p.setup(storage)
			}
			count, err := storage.GetFeatureSummary(context.Background(), p.environmentID)
			assert.Equal(t, p.expected, count)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}
