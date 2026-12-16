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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	featurestoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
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

func runningExperiment(stopAt int64) *domain.Experiment {
	return &domain.Experiment{Experiment: &experimentproto.Experiment{
		Id:             "exp-1",
		Name:           "exp",
		FeatureId:      "fid",
		FeatureVersion: 1,
		Status:         experimentproto.Experiment_RUNNING,
		StartAt:        time.Now().Unix() - 3600,
		StopAt:         stopAt,
	}}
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

func TestStopExperimentIteration(t *testing.T) {
	t.Parallel()
	stopAt := time.Now().Unix() + 3600
	patterns := []struct {
		desc       string
		experiment *domain.Experiment
		iterations []*experimentproto.ExperimentIteration
		wantErr    error
	}{
		{
			desc:       "no iteration",
			experiment: runningExperiment(stopAt),
			wantErr:    statusIterationNotRunning.Err(),
		},
		{
			desc:       "last iteration already stopped",
			experiment: runningExperiment(stopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			wantErr:    statusIterationNotRunning.Err(),
		},
		{
			desc: "experiment not running",
			experiment: func() *domain.Experiment {
				e := runningExperiment(stopAt)
				e.Status = experimentproto.Experiment_STOPPED
				return e
			}(),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_RUNNING)},
			wantErr:    statusIterationNotRunning.Err(),
		},
		{
			desc:       "success",
			experiment: runningExperiment(stopAt),
			iterations: []*experimentproto.ExperimentIteration{
				iteration(1, experimentproto.Experiment_FORCE_STOPPED),
				iteration(2, experimentproto.Experiment_RUNNING),
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s, es, _, pub := iterationTestService(t)
			es.EXPECT().GetExperimentForUpdate(gomock.Any(), "exp-1", "ns0").Return(p.experiment, nil)
			es.EXPECT().ListExperimentIterations(gomock.Any(), "exp-1", "ns0").Return(p.iterations, nil)
			if p.wantErr == nil {
				es.EXPECT().UpdateExperimentIteration(gomock.Any(), gomock.Any(), "ns0").Return(nil)
				pub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			}
			resp, err := s.StopExperimentIteration(createContextWithToken(), &experimentproto.StopExperimentIterationRequest{
				Id:            "exp-1",
				EnvironmentId: "ns0",
			})
			if p.wantErr != nil {
				assert.Equal(t, p.wantErr, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int32(2), resp.Iteration.Sequence)
			assert.Equal(t, experimentproto.Experiment_FORCE_STOPPED, resp.Iteration.Status)
			assert.NotZero(t, resp.Iteration.StoppedAt)
		})
	}
}

func TestSyncIterationOnUpdate(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	patterns := []struct {
		desc       string
		before     experimentproto.Experiment_Status
		after      experimentproto.Experiment_Status
		last       *experimentproto.ExperimentIteration
		unchanged  bool
		featureErr error
		wantUpdate bool
		wantStatus experimentproto.Experiment_Status
		wantErr    error
	}{
		{
			desc:       "stopping the experiment stops the running iteration",
			before:     experimentproto.Experiment_RUNNING,
			after:      experimentproto.Experiment_FORCE_STOPPED,
			last:       iteration(2, experimentproto.Experiment_RUNNING),
			wantUpdate: true,
			wantStatus: experimentproto.Experiment_FORCE_STOPPED,
		},
		{
			desc:   "stopping the experiment keeps a stopped iteration",
			before: experimentproto.Experiment_RUNNING,
			after:  experimentproto.Experiment_STOPPED,
			last:   iteration(2, experimentproto.Experiment_FORCE_STOPPED),
		},
		{
			desc:       "starting the experiment starts iteration 1",
			before:     experimentproto.Experiment_WAITING,
			after:      experimentproto.Experiment_RUNNING,
			last:       iteration(1, experimentproto.Experiment_WAITING),
			wantUpdate: true,
			wantStatus: experimentproto.Experiment_RUNNING,
		},
		{
			desc:      "an edit that changes nothing on the waiting iteration skips the write",
			before:    experimentproto.Experiment_WAITING,
			after:     experimentproto.Experiment_WAITING,
			last:      iteration(1, experimentproto.Experiment_WAITING),
			unchanged: true,
		},
		{
			desc:       "a failed flag read fails the start",
			before:     experimentproto.Experiment_WAITING,
			after:      experimentproto.Experiment_RUNNING,
			last:       iteration(1, experimentproto.Experiment_WAITING),
			featureErr: errors.New("read"),
			wantErr:    errors.New("read"),
		},
		{
			desc:   "no iteration",
			before: experimentproto.Experiment_RUNNING,
			after:  experimentproto.Experiment_STOPPED,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s, es, fs, _ := iterationTestService(t)
			var stored []*experimentproto.ExperimentIteration
			if p.last != nil {
				stored = append(stored, p.last)
			}
			es.EXPECT().ListExperimentIterations(gomock.Any(), "exp-1", "ns0").Return(stored, nil)
			if p.after == experimentproto.Experiment_RUNNING {
				fs.EXPECT().GetFeature(gomock.Any(), "fid", "ns0").Return(&featuredomain.Feature{
					Feature: &featureproto.Feature{Id: "fid", SamplingSeed: "seed"},
				}, p.featureErr)
			}
			var written *experimentproto.ExperimentIteration
			if p.wantUpdate {
				es.EXPECT().UpdateExperimentIteration(gomock.Any(), gomock.Any(), "ns0").DoAndReturn(
					func(_ context.Context, it *experimentproto.ExperimentIteration, _ string) error {
						written = it
						return nil
					})
			}
			before := runningExperiment(now + 3600)
			before.Status = p.before
			after := runningExperiment(now + 3600)
			after.Status = p.after
			after.StartAt = before.StartAt
			if p.unchanged {
				p.last.StartAt, p.last.StopAt, p.last.FeatureVersion = after.StartAt, after.StopAt, after.FeatureVersion
			}
			err := s.syncIterationOnUpdate(context.Background(), before, after, "ns0")
			if p.wantErr != nil {
				assert.Equal(t, p.wantErr, err)
				return
			}
			require.NoError(t, err)
			if !p.wantUpdate {
				return
			}
			require.NotNil(t, written)
			assert.Equal(t, p.wantStatus, written.Status)
			if p.wantStatus == experimentproto.Experiment_RUNNING {
				assert.Equal(t, "seed", written.FeatureSnapshot.SamplingSeed)
			} else {
				assert.NotZero(t, written.StoppedAt)
			}
		})
	}
}
