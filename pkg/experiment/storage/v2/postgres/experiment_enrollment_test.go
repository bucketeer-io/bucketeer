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
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	goproto "google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres/mock"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func testEnrollment() *proto.Enrollment {
	return &proto.Enrollment{
		RuleId:       "rule-1",
		SamplingSeed: "seed-1",
		RolloutStrategy: &featureproto.RolloutStrategy{
			Variations: []*featureproto.RolloutStrategy_Variation{
				{Variation: "variation-a", Weight: 50000},
				{Variation: "variation-b", Weight: 50000},
			},
			Audience: &featureproto.Audience{Percentage: 10, DefaultVariation: "variation-a"},
		},
	}
}

// An experiment without an enrollment is stored with NULL in the column, and
// an experiment with one is stored with its JSON.
func TestCreateExperimentStoresEnrollment(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc       string
		enrollment *proto.Enrollment
	}{
		{desc: "no enrollment", enrollment: nil},
		{desc: "an enrollment whose fields are all empty", enrollment: &proto.Enrollment{}},
		{desc: "an enrollment on a rule", enrollment: testEnrollment()},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := newExperimentStorageWithMock(t, mockController)
			storage.qe.(*mock.MockQueryExecer).EXPECT().ExecContext(
				gomock.Any(), insertExperimentSQL, gomock.Any(),
			).DoAndReturn(func(_ context.Context, _ string, args ...interface{}) (postgres.Result, error) {
				// enrollment is the last column.
				valuer, ok := args[len(args)-1].(driver.Valuer)
				require.True(t, ok)
				value, err := valuer.Value()
				require.NoError(t, err)
				if p.enrollment == nil {
					assert.Nil(t, value)
					return nil, nil
				}
				// What is written is what the scanner reads back.
				var actual *proto.Enrollment
				require.NoError(t, v2es.EnrollmentJSONScanner{Val: &actual}.Scan(value))
				assert.True(t, goproto.Equal(p.enrollment, actual))
				return nil, nil
			})
			err := storage.CreateExperiment(
				context.Background(),
				&domain.Experiment{Experiment: &proto.Experiment{Id: "id-0", Enrollment: p.enrollment}},
				"ns0",
			)
			assert.NoError(t, err)
		})
	}
}

// An update writes the enrollment. The start records the sampling seed of
// the flag and the rollout the experiment runs with.
func TestUpdateExperimentWritesEnrollment(t *testing.T) {
	t.Parallel()
	assert.Contains(t, updateExperimentSQL, "enrollment")
}

func TestGetExperimentReadsEnrollment(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	enrollmentJSON, err := v2es.EnrollmentJSON{Val: testEnrollment()}.Value()
	require.NoError(t, err)
	patterns := []struct {
		desc     string
		column   interface{}
		expected *proto.Enrollment
	}{
		{desc: "NULL is an experiment without an enrollment", column: nil, expected: nil},
		{desc: "an enrollment", column: enrollmentJSON, expected: testEnrollment()},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := newExperimentStorageWithMock(t, mockController)
			row := mock.NewMockRow(mockController)
			row.EXPECT().Scan(gomock.Any()).DoAndReturn(func(dest ...interface{}) error {
				// The destinations follow the select list: enrollment is the 21st.
				require.Len(t, dest, 22)
				scanner, ok := dest[20].(sql.Scanner)
				require.True(t, ok)
				return scanner.Scan(p.column)
			})
			storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
				gomock.Any(), selectExperimentSQL, gomock.Any(),
			).Return(row)

			actual, err := storage.GetExperiment(context.Background(), "id-0", "ns0")
			require.NoError(t, err)
			if p.expected == nil {
				assert.Nil(t, actual.Enrollment)
				return
			}
			assert.True(t, goproto.Equal(p.expected, actual.Enrollment))
		})
	}
}

func TestListExperimentsReadsEnrollment(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	enrollmentJSON, err := v2es.EnrollmentJSON{Val: testEnrollment()}.Value()
	require.NoError(t, err)
	// The first row has an enrollment and the second has none: the second
	// must not be given the enrollment of the first.
	columns := []interface{}{enrollmentJSON, nil}

	storage := newExperimentStorageWithMock(t, mockController)
	rows := mock.NewMockRows(mockController)
	rows.EXPECT().Close().Return(nil)
	gomock.InOrder(
		rows.EXPECT().Next().Return(true),
		rows.EXPECT().Next().Return(true),
		rows.EXPECT().Next().Return(false),
	)
	scanned := 0
	rows.EXPECT().Scan(gomock.Any()).DoAndReturn(func(dest ...interface{}) error {
		require.Len(t, dest, 22)
		scanner, ok := dest[20].(sql.Scanner)
		require.True(t, ok)
		column := columns[scanned]
		scanned++
		return scanner.Scan(column)
	}).Times(2)
	rows.EXPECT().Err().Return(nil)
	storage.qe.(*mock.MockQueryExecer).EXPECT().QueryContext(
		gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(rows, nil)
	countRow := mock.NewMockRow(mockController)
	countRow.EXPECT().Scan(gomock.Any()).Return(nil)
	storage.qe.(*mock.MockQueryExecer).EXPECT().QueryRowContext(
		gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(countRow)

	actual, _, _, err := storage.ListExperiments(
		context.Background(),
		v2es.ListExperimentsParams{EnvironmentID: "ns0"},
	)
	require.NoError(t, err)
	require.Len(t, actual, 2)
	assert.True(t, goproto.Equal(testEnrollment(), actual[0].Enrollment))
	assert.Nil(t, actual[1].Enrollment)
}
