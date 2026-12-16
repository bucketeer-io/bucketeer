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

package api

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	featurestoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

func iterationTestService(t *testing.T) (
	*experimentService,
	*storagemock.MockExperimentStorage,
	*featurestoragemock.MockFeatureStorage,
	*publishermock.MockPublisher,
) {
	s := createExperimentService(gomock.NewController(t), nil, nil, nil)
	s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
		return fn(ctx)
	}).AnyTimes()
	return s,
		s.experimentStorage.(*storagemock.MockExperimentStorage),
		s.featureStorage.(*featurestoragemock.MockFeatureStorage),
		s.publisher.(*publishermock.MockPublisher)
}

func iteration(sequence int32, status experimentproto.Experiment_Status) *experimentproto.ExperimentIteration {
	return &experimentproto.ExperimentIteration{
		Id:           "it-" + string(rune('0'+sequence)),
		ExperimentId: "exp-1",
		Sequence:     sequence,
		Status:       status,
	}
}

func TestListExperimentIterations(t *testing.T) {
	t.Parallel()
	errStorage := errors.New("storage")
	patterns := []struct {
		desc     string
		id       string
		stored   []*experimentproto.ExperimentIteration
		getErr   error
		storeErr error
		wantErr  error
		wantLen  int
	}{
		{desc: "missing id", wantErr: statusExperimentIDRequired.Err()},
		{
			desc:    "experiment not found",
			id:      "exp-1",
			getErr:  v2es.ErrExperimentNotFound,
			wantErr: statusExperimentNotFound.Err(),
		},
		{desc: "storage error", id: "exp-1", storeErr: errStorage, wantErr: errStorage},
		{
			desc: "success",
			id:   "exp-1",
			stored: []*experimentproto.ExperimentIteration{
				iteration(1, experimentproto.Experiment_FORCE_STOPPED),
				iteration(2, experimentproto.Experiment_RUNNING),
			},
			wantLen: 2,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s, es, _, _ := iterationTestService(t)
			if p.id != "" {
				es.EXPECT().GetExperiment(gomock.Any(), p.id, "ns0").Return(&domain.Experiment{}, p.getErr)
				if p.getErr == nil {
					es.EXPECT().ListExperimentIterations(gomock.Any(), p.id, "ns0").Return(p.stored, p.storeErr)
				}
			}
			resp, err := s.ListExperimentIterations(createContextWithToken(), &experimentproto.ListExperimentIterationsRequest{
				Id:            p.id,
				EnvironmentId: "ns0",
			})
			if p.wantErr != nil {
				require.Error(t, err)
				if p.wantErr != errStorage {
					assert.Equal(t, p.wantErr, err)
				}
				return
			}
			require.NoError(t, err)
			assert.Len(t, resp.Iterations, p.wantLen)
		})
	}
}
