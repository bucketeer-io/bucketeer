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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	experimentstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestCheckExperimentFlagLock(t *testing.T) {
	t.Parallel()
	feature := &featureproto.Feature{
		Id: "fid",
		Variations: []*featureproto.Variation{
			{Id: "variation-a"},
			{Id: "variation-b"},
			{Id: "variation-c"},
		},
	}
	running := &experimentproto.Experiment{
		Id: "running-id", Name: "running", Status: experimentproto.Experiment_RUNNING,
	}
	waiting := &experimentproto.Experiment{
		Id: "waiting-id", Name: "waiting", Status: experimentproto.Experiment_WAITING,
		Variations: []*featureproto.Variation{{Id: "variation-a"}, {Id: "variation-b"}},
		Enrollment: &experimentproto.Enrollment{
			RuleId: "rule-id",
			RolloutStrategy: &featureproto.RolloutStrategy{
				Audience: &featureproto.Audience{Percentage: 50, DefaultVariation: "variation-c"},
			},
		},
	}
	// A weight of 0 is not an arm, and an audience of 100 has no default
	// variation to protect.
	loose := &experimentproto.Experiment{
		Id: "loose-id", Name: "loose", Status: experimentproto.Experiment_WAITING,
		Enrollment: &experimentproto.Enrollment{
			RuleId: "",
			RolloutStrategy: &featureproto.RolloutStrategy{
				Audience: &featureproto.Audience{Percentage: 100, DefaultVariation: "variation-c"},
			},
		},
	}
	deleted := &experimentproto.Experiment{
		Id: "deleted-id", Name: "deleted", Deleted: true, Status: experimentproto.Experiment_RUNNING,
	}
	paused := &experimentproto.Experiment{
		Id: "paused-id", Name: "paused", Status: experimentproto.Experiment_RUNNING,
		Variations: []*featureproto.Variation{{Id: "variation-a"}, {Id: "variation-b"}},
		Enrollment: &experimentproto.Enrollment{RuleId: "rule-id"},
	}
	unsnapshotted := &experimentproto.Experiment{
		Id: "unsnapshotted-id", Name: "unsnapshotted", Status: experimentproto.Experiment_RUNNING,
	}
	unmigrated := &experimentproto.Experiment{
		Id: "unmigrated-id", Name: "unmigrated", Status: experimentproto.Experiment_RUNNING,
	}
	iterations := map[string][]*experimentproto.ExperimentIteration{
		"running-id": {
			{Sequence: 1, Status: experimentproto.Experiment_FORCE_STOPPED},
			{Sequence: 2, Status: experimentproto.Experiment_RUNNING},
		},
		"paused-id": {
			{
				Sequence:        1,
				Status:          experimentproto.Experiment_FORCE_STOPPED,
				FeatureSnapshot: &experimentproto.FeatureSnapshot{SamplingSeed: "seed"},
			},
		},
		"unsnapshotted-id": {
			{Sequence: 1, Status: experimentproto.Experiment_FORCE_STOPPED},
		},
	}

	cases := []struct {
		name        string
		experiments []*experimentproto.Experiment
		req         *featureproto.UpdateFeatureRequest
		want        error
		wantKey     string
	}{
		{
			name:        "a running experiment rejects any update and is named before a waiting one",
			experiments: []*experimentproto.Experiment{waiting, running},
			req:         &featureproto.UpdateFeatureRequest{Name: wrapperspb.String("renamed")},
			want:        experimentUpdateRejected(running),
			wantKey:     "HasRunningExperiment",
		},
		{
			name:        "a running experiment without iterations rejects any update",
			experiments: []*experimentproto.Experiment{unmigrated},
			req:         &featureproto.UpdateFeatureRequest{Name: wrapperspb.String("renamed")},
			want:        experimentUpdateRejected(unmigrated),
			wantKey:     "HasRunningExperiment",
		},
		{
			name:        "a stopped iteration without a snapshot rejects any update",
			experiments: []*experimentproto.Experiment{unsnapshotted},
			req:         &featureproto.UpdateFeatureRequest{Name: wrapperspb.String("renamed")},
			want:        experimentUpdateRejected(unsnapshotted),
			wantKey:     "HasRunningExperiment",
		},
		{
			name:        "a running experiment between iterations allows an update",
			experiments: []*experimentproto.Experiment{paused},
			req: &featureproto.UpdateFeatureRequest{
				Name: wrapperspb.String("renamed"),
				RuleChanges: []*featureproto.RuleChange{{
					ChangeType: featureproto.ChangeType_UPDATE,
					Rule:       &featureproto.Rule{Id: "rule-id"},
				}},
			},
		},
		{
			name:        "a running experiment between iterations rejects archiving the flag",
			experiments: []*experimentproto.Experiment{paused},
			req:         &featureproto.UpdateFeatureRequest{Archived: wrapperspb.Bool(true)},
			want:        experimentArchiveRejected(paused),
			wantKey:     "WaitingExperimentBlocksArchive",
		},
		{
			name:        "a running experiment between iterations rejects deleting its rule",
			experiments: []*experimentproto.Experiment{paused},
			req: &featureproto.UpdateFeatureRequest{RuleChanges: []*featureproto.RuleChange{{
				ChangeType: featureproto.ChangeType_DELETE,
				Rule:       &featureproto.Rule{Id: "rule-id"},
			}}},
			want:    experimentRuleDeletionRejected(paused),
			wantKey: "WaitingExperimentBlocksRuleDeletion",
		},
		{
			name:        "a running experiment between iterations rejects deleting a variation it uses",
			experiments: []*experimentproto.Experiment{paused},
			req: &featureproto.UpdateFeatureRequest{VariationChanges: []*featureproto.VariationChange{{
				ChangeType: featureproto.ChangeType_DELETE,
				Variation:  &featureproto.Variation{Id: "variation-b"},
			}}},
			want:    experimentVariationDeletionRejected(paused, "variation-b"),
			wantKey: "VariationInUseByExperimentError",
		},
		{
			name:        "a waiting experiment allows a change that does not remove what it uses",
			experiments: []*experimentproto.Experiment{waiting},
			req: &featureproto.UpdateFeatureRequest{
				Name: wrapperspb.String("renamed"),
				RuleChanges: []*featureproto.RuleChange{{
					ChangeType: featureproto.ChangeType_UPDATE,
					Rule:       &featureproto.Rule{Id: "rule-id"},
				}},
			},
		},
		{
			name:        "a waiting experiment rejects archiving the flag",
			experiments: []*experimentproto.Experiment{waiting},
			req:         &featureproto.UpdateFeatureRequest{Archived: wrapperspb.Bool(true)},
			want:        experimentArchiveRejected(waiting),
			wantKey:     "WaitingExperimentBlocksArchive",
		},
		{
			name:        "a waiting experiment rejects deleting its rule",
			experiments: []*experimentproto.Experiment{waiting},
			req: &featureproto.UpdateFeatureRequest{RuleChanges: []*featureproto.RuleChange{{
				ChangeType: featureproto.ChangeType_DELETE,
				Rule:       &featureproto.Rule{Id: "rule-id"},
			}}},
			want:    experimentRuleDeletionRejected(waiting),
			wantKey: "WaitingExperimentBlocksRuleDeletion",
		},
		{
			name:        "an empty rule id is the default strategy and is not a rule that can be deleted",
			experiments: []*experimentproto.Experiment{loose},
			req: &featureproto.UpdateFeatureRequest{RuleChanges: []*featureproto.RuleChange{{
				ChangeType: featureproto.ChangeType_DELETE,
				Rule:       &featureproto.Rule{Id: "rule-id"},
			}}},
		},
		{
			name:        "a waiting experiment rejects deleting a variation it serves",
			experiments: []*experimentproto.Experiment{waiting},
			req: &featureproto.UpdateFeatureRequest{VariationChanges: []*featureproto.VariationChange{{
				ChangeType: featureproto.ChangeType_DELETE,
				Variation:  &featureproto.Variation{Id: "variation-a"},
			}}},
			want:    experimentVariationDeletionRejected(waiting, "variation-a"),
			wantKey: "VariationInUseByExperimentError",
		},
		{
			name:        "a waiting experiment rejects deleting the variation its audience serves outside",
			experiments: []*experimentproto.Experiment{waiting},
			req: &featureproto.UpdateFeatureRequest{VariationChanges: []*featureproto.VariationChange{{
				ChangeType: featureproto.ChangeType_DELETE,
				Variation:  &featureproto.Variation{Id: "variation-c"},
			}}},
			want:    experimentVariationDeletionRejected(waiting, "variation-c"),
			wantKey: "VariationInUseByExperimentError",
		},
		{
			name: "a variation with weight 0 that is not the audience default can be deleted",
			experiments: []*experimentproto.Experiment{loose, {
				Id: "weights", Name: "weights", Status: experimentproto.Experiment_WAITING,
				Variations: []*featureproto.Variation{{Id: "variation-a"}},
			}},
			req: &featureproto.UpdateFeatureRequest{VariationChanges: []*featureproto.VariationChange{{
				ChangeType: featureproto.ChangeType_DELETE,
				Variation:  &featureproto.Variation{Id: "variation-c"},
			}}},
		},
		{
			name:        "a deleted experiment does not lock the flag",
			experiments: []*experimentproto.Experiment{deleted},
			req:         &featureproto.UpdateFeatureRequest{Archived: wrapperspb.Bool(true)},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			controller := gomock.NewController(t)
			storage := experimentstoragemock.NewMockExperimentStorage(controller)
			storage.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
				tc.experiments, len(tc.experiments), int64(len(tc.experiments)), nil,
			)
			storage.EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any(), "ns0").DoAndReturn(
				func(_ context.Context, id, _ string) ([]*experimentproto.ExperimentIteration, error) {
					return iterations[id], nil
				},
			).AnyTimes()
			service := &FeatureService{experimentStorage: storage}
			req := tc.req
			req.Id = feature.Id
			req.EnvironmentId = "ns0"
			err := service.checkExperimentFlagLock(context.Background(), feature, req)
			if tc.want == nil {
				assert.NoError(t, err)
				return
			}
			assert.Equal(t, tc.want, err)
			st := api.NewGRPCStatus(err)
			assert.Equal(t, codes.FailedPrecondition, st.Code())
			info := statusInfo(t, st.Err())
			assert.Equal(t, tc.wantKey, info["messageKey"])
			assert.NotEmpty(t, info["experimentId"])
			assert.NotEmpty(t, info["experimentName"])
		})
	}
}

func TestCheckExperimentFlagLockListError(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	storage := experimentstoragemock.NewMockExperimentStorage(controller)
	listErr := pkgErr.NewErrorInternal(pkgErr.FeaturePackageName, "internal")
	storage.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(nil, 0, int64(0), listErr)
	service := &FeatureService{experimentStorage: storage}
	err := service.checkExperimentFlagLock(context.Background(), &featureproto.Feature{Id: "fid"}, &featureproto.UpdateFeatureRequest{
		Id: "fid", EnvironmentId: "ns0",
	})
	assert.Equal(t, listErr, err)
}

func TestCheckExperimentFlagLockIterationListError(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	storage := experimentstoragemock.NewMockExperimentStorage(controller)
	running := &experimentproto.Experiment{Id: "running-id", Status: experimentproto.Experiment_RUNNING}
	storage.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
		[]*experimentproto.Experiment{running}, 1, int64(1), nil,
	)
	listErr := pkgErr.NewErrorInternal(pkgErr.FeaturePackageName, "internal")
	storage.EXPECT().ListExperimentIterations(gomock.Any(), "running-id", "ns0").Return(nil, listErr)
	service := &FeatureService{experimentStorage: storage}
	err := service.checkExperimentFlagLock(context.Background(), &featureproto.Feature{Id: "fid"}, &featureproto.UpdateFeatureRequest{
		Id: "fid", EnvironmentId: "ns0",
	})
	assert.Equal(t, listErr, err)
}

func statusInfo(t *testing.T, err error) map[string]string {
	t.Helper()
	st, ok := status.FromError(err)
	require.True(t, ok)
	for _, detail := range st.Details() {
		info, ok := detail.(interface{ GetMetadata() map[string]string })
		if ok {
			return info.GetMetadata()
		}
	}
	t.Fatal("error has no details")
	return nil
}
