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
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/metadata"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/autoops/domain"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2/mock"
	bkterr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	featureclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	ftdomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	mockFeatureStorage "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	"github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestCreateProgressiveRolloutMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithTokenRoleOwner(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	ti := time.Date(2020, 12, 15, 0, 0, 0, 0, time.UTC)
	invalidSpanSchedules := []*autoopsproto.ProgressiveRolloutSchedule{
		{
			ScheduleId: "sid-1",
			ExecuteAt:  ti.Unix(),
			Weight:     20,
		},
		{
			ScheduleId: "sid-1",
			ExecuteAt:  ti.Add(time.Minute * 3).Unix(),
			Weight:     40,
		},
	}

	validSchedules := []*autoopsproto.ProgressiveRolloutSchedule{
		{
			ScheduleId: "sid-1",
			ExecuteAt:  ti.Unix(),
			Weight:     20,
		},
		{
			ScheduleId: "sid-1",
			ExecuteAt:  ti.AddDate(0, 0, 3).Unix(),
			Weight:     40,
		},
	}

	executedAtRequiredSchedules := []*autoopsproto.ProgressiveRolloutSchedule{
		{
			ScheduleId: "sid-1",
			ExecuteAt:  0,
		},
	}

	invalidWeightSchedules := []*autoopsproto.ProgressiveRolloutSchedule{
		{
			ScheduleId: "sid-1",
			ExecuteAt:  ti.Unix(),
			Weight:     -1,
		},
	}

	patterns := []struct {
		desc        string
		setup       func(*AutoOpsService)
		req         *autoopsproto.CreateProgressiveRolloutRequest
		expectedErr error
	}{
		{
			desc: "err: ErrFeatureIDRequired",
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				EnvironmentId: "env-id",
			},
			expectedErr: statusProgressiveRolloutFeatureIDRequired.Err(),
		},
		{
			desc: "err: Internal",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(nil, bkterr.NewErrorInternal(bkterr.AutoopsPackageName, "internal"))
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "err: InsufficientVariations",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
					},
					Enabled: true,
				}}, nil)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
			},
			expectedErr: statusProgressiveRolloutInsufficientVariations.Err(),
		},
		{
			desc: "err: ErrClauseRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
			},
			expectedErr: statusProgressiveRolloutClauseRequired.Err(),
		},
		{
			desc: "err: IncorrecctProgressiveRolloutClause",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId:                                "fid",
				ProgressiveRolloutManualScheduleClause:   &autoopsproto.ProgressiveRolloutManualScheduleClause{},
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{},
			},
			expectedErr: statusIncorrectProgressiveRolloutClause.Err(),
		},
		{
			desc: "err: manual ErrVariationIdRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId:                              "fid",
				ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{},
			},
			expectedErr: statusProgressiveRolloutControlVariationRequired.Err(),
		},
		{
			desc: "err: manual ErrInvalidVariationId",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "invalid",
				},
			},
			expectedErr: statusProgressiveRolloutTargetVariationNotFound.Err(),
		},
		{
			desc: "err: template ErrControlVariationIdRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId:                                "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{},
			},
			expectedErr: statusProgressiveRolloutControlVariationRequired.Err(),
		},
		{
			desc: "err: manual ErrSchedulesRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
				},
			},
			expectedErr: statusProgressiveRolloutClauseSchedulesRequired.Err(),
		},
		{
			desc: "err: template ErrSchedulesRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
				},
			},
			expectedErr: statusProgressiveRolloutClauseSchedulesRequired.Err(),
		},
		{
			desc: "err: template ErrInvalidIncrements",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules: []*autoopsproto.ProgressiveRolloutSchedule{
						{
							ScheduleId: "sid-1",
							ExecuteAt:  time.Now().AddDate(3, 0, 0).Unix(),
							Weight:     60,
						},
					},
				},
			},
			expectedErr: statusProgressiveRolloutClauseInvalidIncrements.Err(),
		},
		{
			desc: "err: template ErrUnknownInterval",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules: []*autoopsproto.ProgressiveRolloutSchedule{
						{
							ScheduleId: "sid-1",
							ExecuteAt:  time.Now().AddDate(3, 0, 0).Unix(),
							Weight:     60,
						},
					},
					Increments: 30,
				},
			},
			expectedErr: statusProgressiveRolloutClauseUnknownInterval.Err(),
		},
		{
			desc: "err: manual ErrExecutedAtRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          executedAtRequiredSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusProgressiveRolloutScheduleExecutedAtRequired.Err(),
		},
		{
			desc: "err: manual ErrExecutedAtRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          executedAtRequiredSchedules,
				},
			},
			expectedErr: statusProgressiveRolloutScheduleExecutedAtRequired.Err(),
		},
		{
			desc: "err: manual ErrExecutedAtRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          invalidWeightSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusProgressiveRolloutScheduleInvalidWeight.Err(),
		},
		{
			desc: "err: manual ErrExecutedAtRequired",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          invalidWeightSchedules,
				},
			},
			expectedErr: statusProgressiveRolloutScheduleInvalidWeight.Err(),
		},
		{
			desc: "err: template ErrInvalidScheduleSpans",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          invalidSpanSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusProgressiveRolloutInvalidScheduleSpans.Err(),
		},
		{
			desc: "err: manual ErrInvalidScheduleSpans",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          invalidSpanSchedules,
				},
			},
			expectedErr: statusProgressiveRolloutInvalidScheduleSpans.Err(),
		},
		{
			desc: "err: transaction error",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
				aos.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(bkterr.NewErrorInternal(bkterr.AutoopsPackageName, "internal"))
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "err: ErrProgressiveRolloutAlreadyExists",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
				aos.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2as.ErrProgressiveRolloutAlreadyExists)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusProgressiveRolloutAlreadyExists.Err(),
		},
		{
			desc: "err: while listing experiments",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					nil,
					bkterr.NewErrorInternal(bkterr.AutoopsPackageName, "internal"),
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "err: AutoOpsWaitingOrRunningExperimentExists",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{
						Experiments: []*experimentproto.Experiment{
							{
								Id: "experiment-id",
							},
						},
					},
					nil,
				)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				FeatureId: "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusProgressiveRolloutWaitingOrRunningExperimentExists.Err(),
		},
		{
			desc: "err: storage write fails, event is not published",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
				aos.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				aos.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().CreateProgressiveRollout(
					gomock.Any(), gomock.Any(), "env-id",
				).Return(errStorage)
				// Publish must not be called because the transaction is rolled back
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				EnvironmentId: "env-id",
				FeatureId:     "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
		{
			desc: "err: commit fails, event is not published",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
				aos.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					return errCommit
				})
				aos.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().CreateProgressiveRollout(
					gomock.Any(), gomock.Any(), "env-id",
				).Return(nil)
				// Publish must not be called because the commit failed
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				EnvironmentId: "env-id",
				FeatureId:     "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: api.NewGRPCStatus(errCommit).Err(),
		},
		{
			desc: "err: publish fails after commit",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
				aos.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				aos.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().CreateProgressiveRollout(
					gomock.Any(), gomock.Any(), "env-id",
				).Return(nil)
				aos.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
					gomock.Any(), gomock.Any(),
				).Return(errPublish).Times(1)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				EnvironmentId: "env-id",
				FeatureId:     "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "success",
			setup: func(aos *AutoOpsService) {
				aos.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
					gomock.Any(), gomock.Any(),
				).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
					Variations: []*featureproto.Variation{
						{
							Id: "vid-1",
						},
						{
							Id: "vid-2",
						},
					},
					Enabled: true,
				}}, nil)
				aos.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(
					&experimentproto.ListExperimentsResponse{Experiments: []*experimentproto.Experiment{}},
					nil,
				)
				aos.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				aos.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().CreateProgressiveRollout(
					gomock.Any(), gomock.Any(), "env-id",
				).Return(nil)
				aos.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
					gomock.Any(), gomock.Any(),
				).Return(nil).Times(1)
			},
			req: &autoopsproto.CreateProgressiveRolloutRequest{
				EnvironmentId: "env-id",
				FeatureId:     "fid",
				ProgressiveRolloutTemplateScheduleClause: &autoopsproto.ProgressiveRolloutTemplateScheduleClause{
					ControlVariationId: "vid-1",
					TargetVariationId:  "vid-2",
					Schedules:          validSchedules,
					Interval:           autoopsproto.ProgressiveRolloutTemplateScheduleClause_DAILY,
					Increments:         2,
				},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := createAutoOpsService(mockController)
			if p.setup != nil {
				p.setup(s)
			}
			_, err := s.CreateProgressiveRollout(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// An experiment whose kind is HOLDOUT is internal to a holdout group.
// It must not block a progressive rollout, so it is not listed.
func TestCheckIfHasExperimentListsOnlyExperimentsOnFeatureFlags(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		experiments []*experimentproto.Experiment
		expectedErr error
	}{
		{
			desc:        "no experiment",
			experiments: nil,
			expectedErr: nil,
		},
		{
			desc:        "a waiting or running experiment exists",
			experiments: []*experimentproto.Experiment{{Id: "eid"}},
			expectedErr: statusProgressiveRolloutWaitingOrRunningExperimentExists.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := createAutoOpsService(mockController)
			// The list is made in the environment of the flag.
			s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
				gomock.Any(),
				&experimentproto.ListExperimentsRequest{
					FeatureId:     "fid",
					EnvironmentId: "ns0",
					Statuses: []experimentproto.Experiment_Status{
						experimentproto.Experiment_WAITING,
						experimentproto.Experiment_RUNNING,
					},
					Kinds: []experimentproto.Experiment_Kind{
						experimentproto.Experiment_KIND_EXPERIMENT,
					},
				},
			).Return(&experimentproto.ListExperimentsResponse{Experiments: p.experiments}, nil)

			err := s.checkIfHasExperiment(context.Background(), "ns0", "fid")
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// A progressive rollout is rejected on a flag that has a waiting or running
// experiment. The experiments are looked up in the environment of the
// request: the mock accepts no list for another environment.
func TestCreateProgressiveRolloutRejectedByExperimentOfTheEnvironment(t *testing.T) {
	t.Parallel()
	s := createAutoOpsService(gomock.NewController(t))
	s.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(
		gomock.Any(), &featureproto.GetFeatureRequest{EnvironmentId: "ns0", Id: "fid"},
	).Return(&featureproto.GetFeatureResponse{Feature: &featureproto.Feature{
		Id:         "fid",
		Variations: []*featureproto.Variation{{Id: "vid-1"}, {Id: "vid-2"}},
		Enabled:    true,
	}}, nil)
	s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
		gomock.Any(), waitingOrRunningExperimentsRequest("fid", "ns0"),
	).Return(&experimentproto.ListExperimentsResponse{
		Experiments: []*experimentproto.Experiment{{Id: "eid", Status: experimentproto.Experiment_RUNNING}},
	}, nil)

	_, err := s.CreateProgressiveRollout(
		createContextWithTokenRoleOwner(t),
		&autoopsproto.CreateProgressiveRolloutRequest{
			EnvironmentId:                          "ns0",
			FeatureId:                              "fid",
			ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{},
		},
	)
	assert.Equal(t, statusProgressiveRolloutWaitingOrRunningExperimentExists.Err(), err)
}

func TestGetProgressiveRolloutMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithTokenRoleUnassigned(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		setup       func(*AutoOpsService)
		req         *autoopsproto.GetProgressiveRolloutRequest
		expectedErr error
	}{
		{
			desc:        "err: ErrIDRequired",
			req:         &autoopsproto.GetProgressiveRolloutRequest{EnvironmentId: "ns0"},
			expectedErr: statusProgressiveRolloutIDRequired.Err(),
		},
		{
			desc: "err: ErrNotFound",
			setup: func(s *AutoOpsService) {
				s.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().GetProgressiveRollout(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, v2as.ErrProgressiveRolloutNotFound)
			},
			req:         &autoopsproto.GetProgressiveRolloutRequest{Id: "wrongid", EnvironmentId: "ns0"},
			expectedErr: statusProgressiveRolloutNotFound.Err(),
		},
		{
			desc: "success",
			setup: func(s *AutoOpsService) {
				s.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().GetProgressiveRollout(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(&domain.ProgressiveRollout{}, nil)
			},
			req:         &autoopsproto.GetProgressiveRolloutRequest{Id: "aid1", EnvironmentId: "ns0"},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := createAutoOpsService(mockController)
			if p.setup != nil {
				p.setup(s)
			}
			_, err := s.GetProgressiveRollout(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestStopProgressiveRolloutMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithTokenRoleOwner(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		setup       func(*AutoOpsService)
		req         *autoopsproto.StopProgressiveRolloutRequest
		expectedErr error
	}{
		{
			desc:        "err: id is required",
			req:         &autoopsproto.StopProgressiveRolloutRequest{},
			expectedErr: statusProgressiveRolloutIDRequired.Err(),
		},
		{
			desc: "err: internal error during transaction",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(bkterr.NewErrorInternal(bkterr.AutoopsPackageName, "internal"))
			},
			req: &autoopsproto.StopProgressiveRolloutRequest{
				Id:            "id",
				EnvironmentId: "ns",
				StoppedBy:     autoopsproto.ProgressiveRollout_USER,
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "err: not found",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2as.ErrProgressiveRolloutNotFound)
			},
			req: &autoopsproto.StopProgressiveRolloutRequest{
				Id:            "id",
				EnvironmentId: "ns",
				StoppedBy:     autoopsproto.ProgressiveRollout_USER,
			},
			expectedErr: statusProgressiveRolloutNotFound.Err(),
		},
		{
			desc: "err: unexpected affected rows",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2as.ErrProgressiveRolloutUnexpectedAffectedRows)
			},
			req: &autoopsproto.StopProgressiveRolloutRequest{
				Id:            "id",
				EnvironmentId: "ns",
				StoppedBy:     autoopsproto.ProgressiveRollout_USER,
			},
			expectedErr: statusProgressiveRolloutNotFound.Err(),
		},
		{
			desc: "success",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req: &autoopsproto.StopProgressiveRolloutRequest{
				Id:            "id",
				EnvironmentId: "ns",
				StoppedBy:     autoopsproto.ProgressiveRollout_USER,
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := createAutoOpsService(mockController)
			if p.setup != nil {
				p.setup(s)
			}
			_, err := s.StopProgressiveRollout(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestDeleteProgressiveRolloutMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithTokenRoleOwner(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		setup       func(*AutoOpsService)
		req         *autoopsproto.DeleteProgressiveRolloutRequest
		expectedErr error
	}{
		{
			desc:        "err: ErrIDRequired",
			req:         &autoopsproto.DeleteProgressiveRolloutRequest{},
			expectedErr: statusProgressiveRolloutIDRequired.Err(),
		},
		{
			desc: "err: internal error during transaction",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(bkterr.NewErrorInternal(bkterr.AutoopsPackageName, "internal"))
			},
			req:         &autoopsproto.DeleteProgressiveRolloutRequest{Id: "wrongid", EnvironmentId: "ns0"},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "err: ErrProgressiveRolloutNotFound",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2as.ErrProgressiveRolloutNotFound)
			},
			req:         &autoopsproto.DeleteProgressiveRolloutRequest{Id: "wrongid", EnvironmentId: "ns0"},
			expectedErr: statusProgressiveRolloutNotFound.Err(),
		},
		{
			desc: "err: ErrProgressiveRolloutUnexpectedAffectedRows",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2as.ErrProgressiveRolloutUnexpectedAffectedRows)
			},
			req:         &autoopsproto.DeleteProgressiveRolloutRequest{Id: "wrongid", EnvironmentId: "ns0"},
			expectedErr: statusProgressiveRolloutNotFound.Err(),
		},
		{
			desc: "success",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req:         &autoopsproto.DeleteProgressiveRolloutRequest{Id: "aid1", EnvironmentId: "ns0"},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := createAutoOpsService(mockController)
			if p.setup != nil {
				p.setup(s)
			}
			_, err := s.DeleteProgressiveRollout(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestListProgressiveRolloutsMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithTokenRoleUnassigned(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc          string
		setup         func(*AutoOpsService)
		orderBy       autoopsproto.ListProgressiveRolloutsRequest_OrderBy
		environmentId string
		expected      error
	}{
		{
			desc: "err: InvalidOrderBy",
			setup: func(s *AutoOpsService) {
				s.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().ListProgressiveRollouts(
					gomock.Any(), gomock.Any(),
				).Return(nil, int64(0), 0, v2as.ErrInvalidOrderBy)
			},
			orderBy:       autoopsproto.ListProgressiveRolloutsRequest_OrderBy(999),
			environmentId: "ns0",
			expected:      statusProgressiveRolloutInvalidOrderBy.Err(),
		},
		{
			desc: "err: InvalidCursor",
			setup: func(s *AutoOpsService) {
				s.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().ListProgressiveRollouts(
					gomock.Any(), gomock.Any(),
				).Return(nil, int64(0), 0, v2as.ErrInvalidCursor)
			},
			orderBy:       autoopsproto.ListProgressiveRolloutsRequest_DEFAULT,
			environmentId: "ns0",
			expected:      statusProgressiveRolloutInvalidCursor.Err(),
		},
		{
			desc: "err: interal error",
			setup: func(s *AutoOpsService) {
				s.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().ListProgressiveRollouts(
					gomock.Any(), gomock.Any(),
				).Return(nil, int64(0), 0, bkterr.NewErrorInternal(bkterr.AutoopsPackageName, "internal"))
			},
			orderBy:       autoopsproto.ListProgressiveRolloutsRequest_DEFAULT,
			environmentId: "ns0",
			expected:      statusInternal.Err(),
		},
		{
			desc: "success",
			setup: func(s *AutoOpsService) {
				s.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().ListProgressiveRollouts(
					gomock.Any(), gomock.Any(),
				).Return([]*autoops.ProgressiveRollout{}, int64(0), 0, nil)
			},
			orderBy:       autoopsproto.ListProgressiveRolloutsRequest_DEFAULT,
			environmentId: "ns0",
			expected:      nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := createAutoOpsService(mockController)
			if p.setup != nil {
				p.setup(service)
			}
			req := &autoopsproto.ListProgressiveRolloutsRequest{
				OrderBy:       p.orderBy,
				EnvironmentId: "ns0",
			}
			_, err := service.ListProgressiveRollouts(ctx, req)
			assert.Equal(t, p.expected, err)
		})
	}
}

func TestExecuteAutoOpsLocksFeatureRow(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	service := createAutoOpsService(controller)
	service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
		return fn(ctx)
	})
	rule := &domain.AutoOpsRule{AutoOpsRule: &autoopsproto.AutoOpsRule{
		Id:        "rule",
		FeatureId: "fid",
		Clauses:   []*autoopsproto.Clause{{Id: "clause"}},
	}}
	gomock.InOrder(
		// The rule is read before the transaction for the ID of its flag.
		service.autoOpsStorage.(*storagemock.MockAutoOpsRuleStorage).EXPECT().GetAutoOpsRule(
			gomock.Any(), "rule", "ns0",
		).Return(rule, nil),
		// The flag is read with a row lock, never with a plain read, and
		// before the transaction reads anything else.
		service.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
			gomock.Any(), "fid", "ns0",
		).Return(nil, v2fs.ErrFeatureNotFound),
	)
	_, err := service.ExecuteAutoOps(createContextWithTokenRoleOwner(t), &autoopsproto.ExecuteAutoOpsRequest{
		Id: "rule", ClauseId: "clause", EnvironmentId: "ns0",
	})
	assert.Error(t, err)
}

func TestExecuteProgressiveRolloutLocksFeatureRow(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	service := createAutoOpsService(controller)
	service.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
		return fn(ctx)
	})
	gomock.InOrder(
		service.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().GetProgressiveRollout(
			gomock.Any(), "aid", "ns0",
		).Return(&domain.ProgressiveRollout{ProgressiveRollout: &autoopsproto.ProgressiveRollout{
			Id: "aid", FeatureId: "fid",
		}}, nil),
		// The flag is read with a row lock, never with a plain read.
		service.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
			gomock.Any(), "fid", "ns0",
		).Return(nil, v2fs.ErrFeatureNotFound),
	)
	_, err := service.ExecuteProgressiveRollout(createContextWithTokenRoleOwner(t), &autoopsproto.ExecuteProgressiveRolloutRequest{
		Id: "aid", EnvironmentId: "ns0", ScheduleId: "sid",
	})
	assert.Error(t, err)
}

func TestExecuteProgressiveRolloutMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithTokenRoleOwner(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		setup       func(*AutoOpsService)
		req         *autoopsproto.ExecuteProgressiveRolloutRequest
		expectedErr error
	}{
		{
			desc:        "err: ErrIDRequired",
			req:         &autoopsproto.ExecuteProgressiveRolloutRequest{},
			expectedErr: statusProgressiveRolloutIDRequired.Err(),
		},
		{
			desc: "err: ErrNoScheduleID",
			req: &autoopsproto.ExecuteProgressiveRolloutRequest{
				Id:            "aid",
				EnvironmentId: "ns0",
				ScheduleId:    "",
			},
			expectedErr: statusProgressiveRolloutScheduleIDRequired.Err(),
		},
		{
			desc: "success",
			setup: func(s *AutoOpsService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.prStorage.(*storagemock.MockProgressiveRolloutStorage).EXPECT().GetProgressiveRollout(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(&domain.ProgressiveRollout{
					ProgressiveRollout: &autoopsproto.ProgressiveRollout{},
				}, nil)
				s.featureStorage.(*mockFeatureStorage.MockFeatureStorage).EXPECT().GetFeatureForUpdate(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(&ftdomain.Feature{}, nil)
			},
			req: &autoopsproto.ExecuteProgressiveRolloutRequest{
				Id:            "aid1",
				EnvironmentId: "ns0",
				ScheduleId:    "sid1",
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := createAutoOpsService(mockController)
			if p.setup != nil {
				p.setup(s)
			}
			_, err := s.ExecuteProgressiveRollout(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}
