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
	"google.golang.org/grpc/status"
	pb "google.golang.org/protobuf/proto"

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
		Id:              "exp-1",
		Name:            "exp",
		FeatureId:       "fid",
		FeatureVersion:  1,
		BaseVariationId: "v1",
		Status:          experimentproto.Experiment_RUNNING,
		StartAt:         time.Now().Unix() - 3600,
		StopAt:          stopAt,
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

func snapshotted(it *experimentproto.ExperimentIteration) *experimentproto.ExperimentIteration {
	it.FeatureSnapshot = &experimentproto.FeatureSnapshot{SamplingSeed: "seed"}
	return it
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

func TestStartExperimentIteration(t *testing.T) {
	t.Parallel()
	expStopAt := time.Now().Unix() + 7200
	patterns := []struct {
		desc       string
		experiment *domain.Experiment
		iterations []*experimentproto.ExperimentIteration
		stopAt     int64
		resetSeed  bool
		disabled   bool
		others     []*experimentproto.Experiment
		target     *experimentproto.EnrollmentTarget
		wantErr    error
	}{
		{
			desc: "holdout experiment",
			experiment: func() *domain.Experiment {
				e := runningExperiment(expStopAt)
				e.Kind = experimentproto.Experiment_HOLDOUT
				return e
			}(),
			wantErr: statusExperimentOwnedByHoldoutGroup.Err(),
		},
		{
			desc:       "start in the second the last iteration stopped",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{{
				Id: "it-1", Sequence: 1, Status: experimentproto.Experiment_FORCE_STOPPED,
				StoppedAt: time.Now().Unix() + 60,
			}},
			wantErr: statusIterationStartTooSoon.Err(),
		},
		{
			desc:       "last iteration still running",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_RUNNING)},
			wantErr:    statusIterationNotPaused.Err(),
		},
		{
			desc:       "no iteration",
			experiment: runningExperiment(expStopAt),
			wantErr:    statusIterationNotPaused.Err(),
		},
		{
			desc: "experiment not running",
			experiment: func() *domain.Experiment {
				e := runningExperiment(expStopAt)
				e.Status = experimentproto.Experiment_STOPPED
				return e
			}(),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_STOPPED)},
			wantErr:    statusIterationNotPaused.Err(),
		},
		{
			desc:       "stop after the experiment",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			stopAt:     expStopAt + 1,
			wantErr:    statusIterationStopAtInvalid.Err(),
		},
		{
			desc:       "stop in the past",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			stopAt:     time.Now().Unix() - 1,
			wantErr:    statusIterationStopAtInvalid.Err(),
		},
		{
			desc: "deleted experiment",
			experiment: func() *domain.Experiment {
				e := runningExperiment(expStopAt)
				e.Deleted = true
				return e
			}(),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			wantErr:    statusExperimentNotFound.Err(),
		},
		{
			desc:       "disabled flag",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			disabled:   true,
			wantErr:    statusFeatureDisabled.Err(),
		},
		{
			desc:       "seed reset while another experiment runs on the flag",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			resetSeed:  true,
			others: []*experimentproto.Experiment{
				{Id: "exp-2", Name: "other", FeatureId: "fid", StopAt: expStopAt},
			},
			wantErr: statusLaterExperimentOwnsTheStrategy(
				&experimentproto.Experiment{Id: "exp-2", Name: "other", FeatureId: "fid", StopAt: expStopAt},
			),
		},
		{
			desc:       "success keeping the sampling seed",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
		},
		{
			desc:       "success with a new rollout and a seed reset",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			resetSeed:  true,
			target: &experimentproto.EnrollmentTarget{RolloutStrategy: &featureproto.RolloutStrategy{
				Variations: []*featureproto.RolloutStrategy_Variation{
					{Variation: "v1", Weight: 70000},
					{Variation: "v2", Weight: 30000},
				},
			}},
		},
		{
			desc:       "success with a snapshot on the last iteration",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{snapshotted(iteration(1, experimentproto.Experiment_FORCE_STOPPED))},
		},
		{
			desc:       "success resetting the sampling seed",
			experiment: runningExperiment(expStopAt),
			iterations: []*experimentproto.ExperimentIteration{iteration(1, experimentproto.Experiment_FORCE_STOPPED)},
			resetSeed:  true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s, es, fs, pub := iterationTestService(t)
			feature := &featuredomain.Feature{Feature: &featureproto.Feature{
				Id:           "fid",
				Enabled:      !p.disabled,
				Version:      3,
				SamplingSeed: "seed",
				Variations:   []*featureproto.Variation{{Id: "v1", Value: "a"}, {Id: "v2", Value: "b"}},
				DefaultStrategy: &featureproto.Strategy{
					Type: featureproto.Strategy_ROLLOUT,
					RolloutStrategy: &featureproto.RolloutStrategy{
						Variations: []*featureproto.RolloutStrategy_Variation{
							{Variation: "v1", Weight: 50000},
							{Variation: "v2", Weight: 50000},
						},
					},
				},
			}}
			es.EXPECT().GetExperiment(gomock.Any(), "exp-1", "ns0").Return(p.experiment, nil)
			if p.experiment.Kind != experimentproto.Experiment_HOLDOUT {
				fs.EXPECT().GetFeatureForUpdate(gomock.Any(), "fid", "ns0").Return(feature, nil)
				es.EXPECT().GetExperimentForUpdate(gomock.Any(), "exp-1", "ns0").Return(p.experiment, nil)
				es.EXPECT().ListExperimentIterations(gomock.Any(), "exp-1", "ns0").Return(p.iterations, nil)
				es.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(p.others, 0, int64(0), nil).AnyTimes()
			}
			var created, backfilled *experimentproto.ExperimentIteration
			var updated *domain.Experiment
			if p.wantErr == nil && p.iterations[len(p.iterations)-1].FeatureSnapshot == nil {
				es.EXPECT().UpdateExperimentIteration(gomock.Any(), gomock.Any(), "ns0").DoAndReturn(
					func(_ context.Context, it *experimentproto.ExperimentIteration, _ string) error {
						backfilled = pb.Clone(it).(*experimentproto.ExperimentIteration)
						return nil
					})
			}
			if p.wantErr == nil {
				es.EXPECT().CreateExperimentIteration(gomock.Any(), gomock.Any(), "ns0").DoAndReturn(
					func(_ context.Context, it *experimentproto.ExperimentIteration, _ string) error {
						created = it
						return nil
					})
				es.EXPECT().UpdateExperiment(gomock.Any(), gomock.Any(), "ns0").DoAndReturn(
					func(_ context.Context, e *domain.Experiment, _ string) error {
						updated = e
						return nil
					})
				published := 1
				if p.resetSeed {
					fs.EXPECT().UpdateFeature(gomock.Any(), gomock.Any(), "ns0").Return(nil)
					published = 2
				}
				if p.target != nil {
					fs.EXPECT().UpdateFeature(gomock.Any(), gomock.Any(), "ns0").DoAndReturn(
						func(_ context.Context, f *featuredomain.Feature, _ string) error {
							fs.EXPECT().GetFeature(gomock.Any(), "fid", "ns0").Return(f, nil)
							return nil
						})
					published++
				}
				pub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).Times(published)
			}
			resp, err := s.StartExperimentIteration(createContextWithToken(), &experimentproto.StartExperimentIterationRequest{
				Id:                "exp-1",
				EnvironmentId:     "ns0",
				StopAt:            p.stopAt,
				ResetSamplingSeed: p.resetSeed,
				EnrollmentTarget:  p.target,
			})
			if p.wantErr != nil {
				want, got := status.Convert(p.wantErr), status.Convert(err)
				assert.Equal(t, want.Code(), got.Code())
				assert.Equal(t, want.Message(), got.Message())
				return
			}
			require.NoError(t, err)
			require.NotNil(t, created)
			assert.Equal(t, created, resp.Iteration)
			assert.Equal(t, int32(2), created.Sequence)
			assert.Equal(t, experimentproto.Experiment_RUNNING, created.Status)
			assert.Equal(t, expStopAt, created.StopAt)
			assert.Equal(t, p.resetSeed, created.ResetSamplingSeed)
			wantVersion := int32(3)
			if p.target != nil {
				wantVersion = 5
				assert.Equal(t, int32(70000), created.Enrollment.RolloutStrategy.Variations[0].Weight)
				assert.Equal(t, int32(70000), created.FeatureSnapshot.DefaultStrategy.RolloutStrategy.Variations[0].Weight)
				assert.Equal(t, created.FeatureSnapshot.SamplingSeed, created.Enrollment.SamplingSeed)
				assert.NotEqual(t, "seed", created.FeatureSnapshot.SamplingSeed)
			} else if p.resetSeed {
				wantVersion = 4
				assert.NotEqual(t, "seed", created.FeatureSnapshot.SamplingSeed)
			} else {
				assert.Equal(t, "seed", created.FeatureSnapshot.SamplingSeed)
			}
			if backfilled != nil {
				assert.Equal(t, "seed", backfilled.FeatureSnapshot.SamplingSeed)
				assert.Equal(t, 50000, int(backfilled.FeatureSnapshot.DefaultStrategy.RolloutStrategy.Variations[0].Weight))
			}
			assert.Equal(t, wantVersion, created.FeatureVersion)
			assert.Equal(t, wantVersion, updated.FeatureVersion)
		})
	}
}

func TestCreateFirstIteration(t *testing.T) {
	t.Parallel()
	s, es, _, _ := iterationTestService(t)
	exp := runningExperiment(time.Now().Unix() + 3600)
	exp.Status = experimentproto.Experiment_WAITING
	exp.Maintainer = "a@example.com"
	var created *experimentproto.ExperimentIteration
	es.EXPECT().CreateExperimentIteration(gomock.Any(), gomock.Any(), "ns0").DoAndReturn(
		func(_ context.Context, it *experimentproto.ExperimentIteration, _ string) error {
			created = it
			return nil
		})
	err := s.createFirstIteration(context.Background(), exp, &featureproto.Feature{SamplingSeed: "seed"}, "ns0")
	require.NoError(t, err)
	assert.Equal(t, exp.Id, created.Id)
	assert.Equal(t, int32(1), created.Sequence)
	assert.Equal(t, experimentproto.Experiment_WAITING, created.Status)
	assert.Equal(t, exp.StartAt, created.StartAt)
	assert.Equal(t, exp.StopAt, created.StopAt)
	assert.Equal(t, "a@example.com", created.CreatedBy)
}

func TestStopExperimentIteration(t *testing.T) {
	t.Parallel()
	stopAt := time.Now().Unix() + 3600
	stoppedExperiment := runningExperiment(stopAt)
	stoppedExperiment.Status = experimentproto.Experiment_STOPPED
	running, stopped := experimentproto.Experiment_RUNNING, experimentproto.Experiment_FORCE_STOPPED
	patterns := []struct {
		desc       string
		experiment *domain.Experiment
		// first is read before the lock, and locked under it.
		first    *experimentproto.ExperimentIteration
		locked   *experimentproto.ExperimentIteration
		wantSeed string
		wantErr  error
	}{
		{
			desc:    "not found",
			wantErr: statusIterationNotFound.Err(),
		},
		{
			desc:       "already stopped",
			experiment: runningExperiment(stopAt),
			first:      iteration(2, stopped),
			locked:     iteration(2, stopped),
			wantErr:    statusIterationNotRunning.Err(),
		},
		{
			desc:       "stopped by another request before the lock",
			experiment: runningExperiment(stopAt),
			first:      iteration(2, running),
			locked:     iteration(2, stopped),
			wantErr:    statusIterationNotRunning.Err(),
		},
		{
			desc:       "experiment not running",
			experiment: stoppedExperiment,
			first:      iteration(2, running),
			locked:     iteration(2, running),
			wantErr:    statusIterationNotRunning.Err(),
		},
		{
			desc:       "backfilled iteration gets the flag snapshot",
			experiment: runningExperiment(stopAt),
			first:      iteration(2, running),
			locked:     iteration(2, running),
			wantSeed:   "current-seed",
		},
		{
			desc:       "success",
			experiment: runningExperiment(stopAt),
			first:      snapshotted(iteration(2, running)),
			locked:     snapshotted(iteration(2, running)),
			wantSeed:   "seed",
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s, es, fs, pub := iterationTestService(t)
			if p.first == nil {
				es.EXPECT().GetExperimentIteration(gomock.Any(), "it-2", "ns0").Return(
					nil, v2es.ErrExperimentIterationNotFound,
				)
			} else {
				gomock.InOrder(
					es.EXPECT().GetExperimentIteration(gomock.Any(), "it-2", "ns0").Return(p.first, nil),
					es.EXPECT().GetExperiment(gomock.Any(), "exp-1", "ns0").Return(p.experiment, nil),
					fs.EXPECT().GetFeatureForUpdate(gomock.Any(), "fid", "ns0").Return(&featuredomain.Feature{
						Feature: &featureproto.Feature{Id: "fid", SamplingSeed: "current-seed"},
					}, nil),
					es.EXPECT().GetExperimentForUpdate(gomock.Any(), "exp-1", "ns0").Return(p.experiment, nil),
					es.EXPECT().GetExperimentIteration(gomock.Any(), "it-2", "ns0").Return(p.locked, nil),
				)
			}
			if p.wantErr == nil {
				es.EXPECT().UpdateExperimentIteration(gomock.Any(), gomock.Any(), "ns0").Return(nil)
				pub.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			}
			resp, err := s.StopExperimentIteration(createContextWithToken(), &experimentproto.StopExperimentIterationRequest{
				Id:            "it-2",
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
			assert.Equal(t, p.wantSeed, resp.Iteration.FeatureSnapshot.GetSamplingSeed())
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
		newStopAt  int64
		newStartAt int64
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
			desc:       "a new stop time of the experiment moves the running iteration",
			before:     experimentproto.Experiment_RUNNING,
			after:      experimentproto.Experiment_RUNNING,
			last:       iteration(2, experimentproto.Experiment_RUNNING),
			newStopAt:  now + 7200,
			wantUpdate: true,
			wantStatus: experimentproto.Experiment_RUNNING,
		},
		{
			desc:       "a new start time of the experiment moves iteration 1",
			before:     experimentproto.Experiment_RUNNING,
			after:      experimentproto.Experiment_RUNNING,
			last:       iteration(1, experimentproto.Experiment_RUNNING),
			newStartAt: now - 60,
			wantUpdate: true,
			wantStatus: experimentproto.Experiment_RUNNING,
		},
		{
			desc:       "a new start time of the experiment keeps a stopped iteration 1",
			before:     experimentproto.Experiment_RUNNING,
			after:      experimentproto.Experiment_RUNNING,
			last:       iteration(1, experimentproto.Experiment_FORCE_STOPPED),
			newStartAt: now - 60,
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
			starting := p.before == experimentproto.Experiment_WAITING && p.after == experimentproto.Experiment_RUNNING
			if starting {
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
			if p.newStopAt != 0 {
				after.StopAt = p.newStopAt
			}
			if p.newStartAt != 0 {
				after.StartAt = p.newStartAt
			}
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
			switch {
			case starting:
				assert.Equal(t, "seed", written.FeatureSnapshot.SamplingSeed)
			case p.newStartAt != 0:
				assert.Equal(t, p.newStartAt, written.StartAt)
			case p.newStopAt != 0:
				assert.Equal(t, p.newStopAt, written.StopAt)
			default:
				assert.NotZero(t, written.StoppedAt)
			}
		})
	}
}
