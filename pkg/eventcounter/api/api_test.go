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
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	accountclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachemock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/mock"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	eccachemock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/domain"
	dwhdatabase "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	dwhmock "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database/mock"
	operationaldatabase "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/operational_database"
	opmock "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/operational_database/mock"
	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	featureclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	"github.com/bucketeer-io/bucketeer/v2/pkg/uuid"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	ecproto "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	jpLocation = time.FixedZone("Asia/Tokyo", 9*60*60)
)

func TestNewEventCounterService(t *testing.T) {
	metrics := metrics.NewMetrics(
		9999,
		"/metrics",
	)
	reg := metrics.DefaultRegisterer()
	logger, err := log.NewLogger()
	require.NoError(t, err)
	g := NewEventCounterService(nil, nil, nil, nil, nil, reg, nil, jpLocation, logger)
	assert.IsType(t, &eventCounterService{}, g)
}

func TestGetExperimentEvaluationCount(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	now := time.Now()
	ctx := createContextWithToken(t, false)
	correctStartAtUnix := now.Add(-30 * 24 * time.Hour).Unix()
	correctStartAt := time.Unix(correctStartAtUnix, 0)
	correctEndAtUnix := now.Unix()
	correctEndAt := time.Unix(correctEndAtUnix, 0)
	ns := "ns0"
	fID := "fid"
	fVersion := int32(1)
	vID1 := "vid01"
	vID2 := "vid02"
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		setup       func(*eventCounterService)
		orgRole     *accountproto.AccountV2_Role_Organization
		envRole     *accountproto.AccountV2_Role_Environment
		input       *ecproto.GetExperimentEvaluationCountRequest
		expected    *ecproto.GetExperimentEvaluationCountResponse
		expectedErr error
	}{
		{
			desc: "error: ErrStartAtRequired",
			input: &ecproto.GetExperimentEvaluationCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				EndAt:         correctEndAtUnix,
			},
			expectedErr: statusStartAtRequired.Err(),
		},
		{
			desc: "error: ErrEndAtRequired",
			input: &ecproto.GetExperimentEvaluationCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				StartAt:       correctStartAtUnix,
			},
			expectedErr: statusEndAtRequired.Err(),
		},
		{
			desc: "error: ErrStartAtIsAfterEndAt",
			input: &ecproto.GetExperimentEvaluationCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				StartAt:       now.Unix(),
				EndAt:         now.Add(-31 * 24 * time.Hour).Unix(),
			},
			expectedErr: statusStartAtIsAfterEndAt.Err(),
		},
		{
			desc: "error: ErrFeatureIDRequired",
			input: &ecproto.GetExperimentEvaluationCountRequest{
				EnvironmentId: ns,
				StartAt:       correctStartAtUnix,
				EndAt:         correctEndAtUnix,
			},
			expectedErr: statusFeatureIDRequired.Err(),
		},
		{
			desc:    "error: ErrPermissionDenied",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_UNASSIGNED),
			input: &ecproto.GetExperimentEvaluationCountRequest{
				EnvironmentId:  ns,
				StartAt:        correctStartAtUnix,
				EndAt:          correctEndAtUnix,
				FeatureId:      fID,
				FeatureVersion: fVersion,
				VariationIds:   []string{vID1},
			},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success: one variation",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.eventStorage.(*dwhmock.MockEventStorage).EXPECT().QueryEvaluationCount(ctx, ns, correctStartAt, correctEndAt, fID, fVersion).Return(
					[]*dwhdatabase.EvaluationEventCount{
						{
							VariationID:     vID1,
							EvaluationUser:  int64(1),
							EvaluationTotal: int64(2),
						},
					},
					nil,
				)
			},
			input: &ecproto.GetExperimentEvaluationCountRequest{
				EnvironmentId:  ns,
				StartAt:        correctStartAtUnix,
				EndAt:          correctEndAtUnix,
				FeatureId:      fID,
				FeatureVersion: fVersion,
				VariationIds:   []string{vID1},
			},
			expected: &ecproto.GetExperimentEvaluationCountResponse{
				FeatureId:      fID,
				FeatureVersion: fVersion,
				VariationCounts: []*ecproto.VariationCount{
					{
						VariationId: vID1,
						UserCount:   int64(1),
						EventCount:  int64(2),
					},
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: all variations",
			setup: func(s *eventCounterService) {
				s.eventStorage.(*dwhmock.MockEventStorage).EXPECT().QueryEvaluationCount(ctx, ns, correctStartAt, correctEndAt, fID, fVersion).Return(
					[]*dwhdatabase.EvaluationEventCount{
						{
							VariationID:     vID1,
							EvaluationUser:  int64(1),
							EvaluationTotal: int64(2),
						},
						{
							VariationID:     vID2,
							EvaluationUser:  int64(12),
							EvaluationTotal: int64(123),
						},
					},
					nil)
			},
			input: &ecproto.GetExperimentEvaluationCountRequest{
				EnvironmentId:  ns,
				StartAt:        correctStartAtUnix,
				EndAt:          correctEndAtUnix,
				FeatureId:      fID,
				FeatureVersion: fVersion,
				VariationIds:   []string{vID1, vID2},
			},
			expected: &ecproto.GetExperimentEvaluationCountResponse{
				FeatureId:      fID,
				FeatureVersion: fVersion,
				VariationCounts: []*ecproto.VariationCount{
					{
						VariationId: vID1,
						UserCount:   int64(1),
						EventCount:  int64(2),
					},
					{
						VariationId: vID2,
						UserCount:   int64(12),
						EventCount:  int64(123),
					},
				},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			gs := newEventCounterService(t, mockController, nil, p.orgRole, p.envRole)
			if p.setup != nil {
				p.setup(gs)
			}
			actual, err := gs.GetExperimentEvaluationCount(ctx, p.input)
			assert.Equal(t, p.expected, actual, "%s", p.desc)
			assert.Equal(t, p.expectedErr, err, "%s", p.desc)
		})
	}
}

func TestListExperiments(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc                string
		setup               func(*eventCounterService)
		inputFeatureID      string
		inputFeatureVersion *wrapperspb.Int32Value
		expected            []*experimentproto.Experiment
		environmentId       string
		expectedErr         error
	}{
		{
			desc: "no error",
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), &experimentproto.ListExperimentsRequest{
					FeatureId:      "fid",
					FeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
					PageSize:       listRequestPageSize,
					Cursor:         "",
					EnvironmentId:  "ns0",
					// An experiment whose kind is HOLDOUT is never listed by feature flag.
					Kinds: []experimentproto.Experiment_Kind{
						experimentproto.Experiment_KIND_EXPERIMENT,
					},
				}).Return(&experimentproto.ListExperimentsResponse{}, nil)
			},
			inputFeatureID:      "fid",
			inputFeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
			environmentId:       "ns0",
			expected:            []*experimentproto.Experiment{},
			expectedErr:         nil,
		},
		{
			desc: "error",
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(gomock.Any(), &experimentproto.ListExperimentsRequest{
					FeatureId:      "fid",
					FeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
					PageSize:       listRequestPageSize,
					Cursor:         "",
					EnvironmentId:  "ns0",
					// An experiment whose kind is HOLDOUT is never listed by feature flag.
					Kinds: []experimentproto.Experiment_Kind{
						experimentproto.Experiment_KIND_EXPERIMENT,
					},
				}).Return(nil, errors.New("test"))
			},
			inputFeatureID:      "fid",
			inputFeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
			environmentId:       "ns0",
			expected:            nil,
			expectedErr:         errors.New("test"),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEventCounterService(t, mockController, nil, nil, nil)
			p.setup(s)
			actual, err := s.listExperiments(context.Background(), p.inputFeatureID, p.inputFeatureVersion, p.environmentId)
			assert.Equal(t, p.expected, actual)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestGetExperimentResultMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t, false)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	result := func(id, experimentID string) *domain.ExperimentResult {
		return &domain.ExperimentResult{ExperimentResult: &ecproto.ExperimentResult{Id: id, ExperimentId: experimentID}}
	}
	patterns := []struct {
		desc        string
		orgRole     *accountproto.AccountV2_Role_Organization
		envRole     *accountproto.AccountV2_Role_Environment
		setup       func(*eventCounterService)
		input       *ecproto.GetExperimentResultRequest
		expectedErr error
	}{
		{
			desc:        "error: ErrExperimentIDRequired",
			input:       &ecproto.GetExperimentResultRequest{EnvironmentId: "ns0"},
			expectedErr: statusExperimentIDRequired.Err(),
		},
		{
			desc: "err: ErrNotFound",
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperimentIterations(
					gomock.Any(), gomock.Any(),
				).Return(&experimentproto.ListExperimentIterationsResponse{}, nil)
				s.experimentResultStorage.(*opmock.MockExperimentResultStorage).EXPECT().GetExperimentResult(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, operationaldatabase.ErrExperimentResultNotFound)
			},
			input: &ecproto.GetExperimentResultRequest{
				ExperimentId:  "eid",
				EnvironmentId: "ns0",
			},
			expectedErr: statusExperimentResultNotFound.Err(),
		},
		{
			desc:    "error: ErrPermissionDenied",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_UNASSIGNED),
			input: &ecproto.GetExperimentResultRequest{
				ExperimentId:  "eid",
				EnvironmentId: "ns0",
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success: get the result from storage",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperimentIterations(
					gomock.Any(), gomock.Any(),
				).Return(&experimentproto.ListExperimentIterationsResponse{}, nil)
				s.experimentResultStorage.(*opmock.MockExperimentResultStorage).EXPECT().GetExperimentResult(
					gomock.Any(), "eid", "ns0",
				).Return(result("eid", "eid"), nil)
			},
			input: &ecproto.GetExperimentResultRequest{
				ExperimentId:  "eid",
				EnvironmentId: "ns0",
			},
			expectedErr: nil,
		},
		{
			desc:    "success: the latest iteration by default",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperimentIterations(
					gomock.Any(), &experimentproto.ListExperimentIterationsRequest{Id: "eid", EnvironmentId: "ns0"},
				).Return(&experimentproto.ListExperimentIterationsResponse{
					Iterations: []*experimentproto.ExperimentIteration{{Id: "eid"}, {Id: "it-2"}},
				}, nil)
				s.experimentResultStorage.(*opmock.MockExperimentResultStorage).EXPECT().GetExperimentResult(
					gomock.Any(), "it-2", "ns0",
				).Return(result("it-2", "eid"), nil)
			},
			input: &ecproto.GetExperimentResultRequest{
				ExperimentId:  "eid",
				EnvironmentId: "ns0",
			},
			expectedErr: nil,
		},
		{
			desc:    "success: the requested iteration",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.experimentResultStorage.(*opmock.MockExperimentResultStorage).EXPECT().GetExperimentResult(
					gomock.Any(), "it-2", "ns0",
				).Return(result("it-2", "eid"), nil)
			},
			input: &ecproto.GetExperimentResultRequest{
				ExperimentId:  "eid",
				IterationId:   "it-2",
				EnvironmentId: "ns0",
			},
			expectedErr: nil,
		},
		{
			desc:    "error: the iteration belongs to another experiment",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.experimentResultStorage.(*opmock.MockExperimentResultStorage).EXPECT().GetExperimentResult(
					gomock.Any(), "it-9", "ns0",
				).Return(result("it-9", "other"), nil)
			},
			input: &ecproto.GetExperimentResultRequest{
				ExperimentId:  "eid",
				IterationId:   "it-9",
				EnvironmentId: "ns0",
			},
			expectedErr: statusExperimentResultNotFound.Err(),
		},
		{
			desc:    "error: the experiment is not found",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperimentIterations(
					gomock.Any(), gomock.Any(),
				).Return(nil, status.Error(codes.NotFound, "not found"))
			},
			input: &ecproto.GetExperimentResultRequest{
				ExperimentId:  "eid",
				EnvironmentId: "ns0",
			},
			expectedErr: statusExperimentResultNotFound.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			gs := newEventCounterService(t, mockController, nil, p.orgRole, p.envRole)
			if p.setup != nil {
				p.setup(gs)
			}
			actual, err := gs.GetExperimentResult(ctx, p.input)
			assert.Equal(t, p.expectedErr, err, "%s", p.desc)
			if err == nil {
				assert.NotNil(t, actual)
			}
		})
	}
}

func TestListExperimentResultsMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t, false)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		orgRole     *accountproto.AccountV2_Role_Organization
		envRole     *accountproto.AccountV2_Role_Environment
		setup       func(*eventCounterService)
		input       *ecproto.ListExperimentResultsRequest
		expected    *ecproto.ListExperimentResultsResponse
		expectedErr error
	}{
		{
			desc:        "error: ErrFeatureIDRequired",
			input:       &ecproto.ListExperimentResultsRequest{EnvironmentId: "ns0"},
			expectedErr: statusFeatureIDRequired.Err(),
		},
		{
			desc: "err: ErrNotFound",
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, storage.ErrKeyNotFound)
			},
			input: &ecproto.ListExperimentResultsRequest{
				FeatureId:     "fid",
				EnvironmentId: "ns0",
			},
			expected:    nil,
			expectedErr: statusExperimentResultNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.EventCounterPackageName, "internal"))
			},
			input: &ecproto.ListExperimentResultsRequest{
				FeatureId:      "fid",
				FeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
				EnvironmentId:  "ns0",
			},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EventCounterPackageName, "internal")).Err(),
		},
		{
			desc: "err: ErrInternal without feature version",
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.EventCounterPackageName, "internal"))
			},
			input: &ecproto.ListExperimentResultsRequest{
				FeatureId:     "fid",
				EnvironmentId: "ns0",
			},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EventCounterPackageName, "internal")).Err(),
		},
		{
			desc:    "error: ErrPermissionDenied",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_UNASSIGNED),
			input: &ecproto.ListExperimentResultsRequest{
				FeatureId:      "fid",
				FeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
				EnvironmentId:  "ns0",
			},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success: no results",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(
					&experimentproto.ListExperimentsResponse{
						Experiments: []*experimentproto.Experiment{
							{
								Id:             "eid",
								GoalId:         "gid",
								FeatureId:      "fid",
								FeatureVersion: int32(1),
							},
						},
					},
					nil,
				)
				s.experimentResultStorage.(*opmock.MockExperimentResultStorage).EXPECT().GetExperimentResult(
					gomock.Any(), "eid", gomock.Any(),
				).Return(nil, operationaldatabase.ErrExperimentResultNotFound)
			},
			input: &ecproto.ListExperimentResultsRequest{
				FeatureId:      "fid",
				FeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
				EnvironmentId:  "ns0",
			},
			expected: &ecproto.ListExperimentResultsResponse{
				Results: make(map[string]*ecproto.ExperimentResult, 0),
			},
			expectedErr: nil,
		},
		{
			desc: "success: get results from storage",
			setup: func(s *eventCounterService) {
				s.experimentClient.(*experimentclientmock.MockClient).EXPECT().ListExperiments(
					gomock.Any(), gomock.Any(),
				).Return(
					&experimentproto.ListExperimentsResponse{
						Experiments: []*experimentproto.Experiment{
							{
								Id:             "eid",
								GoalId:         "gid",
								FeatureId:      "fid",
								FeatureVersion: int32(1),
							},
						},
					},
					nil,
				)
				s.experimentResultStorage.(*opmock.MockExperimentResultStorage).EXPECT().GetExperimentResult(
					gomock.Any(), "eid", gomock.Any(),
				).Return(
					&domain.ExperimentResult{
						ExperimentResult: &ecproto.ExperimentResult{
							Id:          "eid",
							GoalResults: []*ecproto.GoalResult{{GoalId: "gid"}},
						},
					},
					nil,
				)
			},
			input: &ecproto.ListExperimentResultsRequest{
				FeatureId:      "fid",
				FeatureVersion: &wrapperspb.Int32Value{Value: int32(1)},
				EnvironmentId:  "ns0",
			},
			expected: &ecproto.ListExperimentResultsResponse{
				Results: map[string]*ecproto.ExperimentResult{
					"eid": {
						Id:          "eid",
						GoalResults: []*ecproto.GoalResult{{GoalId: "gid"}},
					},
				},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEventCounterService(t, mockController, nil, p.orgRole, p.envRole)
			if p.setup != nil {
				p.setup(s)
			}
			actual, err := s.ListExperimentResults(ctx, p.input)
			assert.Equal(t, p.expected, actual)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestGetExperimentGoalCount(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	now := time.Now()
	ctx := createContextWithToken(t, false)
	correctStartAtUnix := now.Add(-30 * 24 * time.Hour).Unix()
	correctStartAt := time.Unix(correctStartAtUnix, 0)
	correctEndAtUnix := now.Unix()
	correctEndAt := time.Unix(correctEndAtUnix, 0)
	ns := "ns0"
	fID := "fid"
	fVersion := int32(1)
	vID1 := "vid01"
	vID2 := "vid02"
	gID := "gid"
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		orgRole     *accountproto.AccountV2_Role_Organization
		envRole     *accountproto.AccountV2_Role_Environment
		setup       func(*eventCounterService)
		input       *ecproto.GetExperimentGoalCountRequest
		expected    *ecproto.GetExperimentGoalCountResponse
		expectedErr error
	}{
		{
			desc: "error: ErrStartAtRequired",
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				GoalId:        gID,
				EndAt:         correctEndAtUnix,
			},
			expectedErr: statusStartAtRequired.Err(),
		},
		{
			desc: "error: ErrEndAtRequired",
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				GoalId:        gID,
				StartAt:       correctStartAtUnix,
			},
			expectedErr: statusEndAtRequired.Err(),
		},
		{
			desc: "error: ErrStartAtIsAfterEndAt",
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				GoalId:        gID,
				StartAt:       now.Unix(),
				EndAt:         now.Add(-30 * 24 * time.Hour).Unix(),
			},
			expectedErr: statusStartAtIsAfterEndAt.Err(),
		},
		{
			desc: "error: ErrFeatureIDRequired",
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId: ns,
				GoalId:        gID,
				StartAt:       correctStartAtUnix,
				EndAt:         correctEndAtUnix,
			},
			expectedErr: statusFeatureIDRequired.Err(),
		},
		{
			desc: "error: ErrGoalIDRequired",
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				StartAt:       correctStartAtUnix,
				EndAt:         correctEndAtUnix,
			},
			expectedErr: statusGoalIDRequired.Err(),
		},
		{
			desc:    "error: ErrPermissionDenied",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_UNASSIGNED),
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId: ns,
				FeatureId:     fID,
				StartAt:       correctStartAtUnix,
				EndAt:         correctEndAtUnix,
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success: one variation",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.eventStorage.(*dwhmock.MockEventStorage).EXPECT().QueryGoalCount(ctx, ns, correctStartAt, correctEndAt, gID, fID, fVersion).Return(
					[]*dwhdatabase.GoalEventCount{
						{
							VariationID:       vID1,
							GoalUser:          int64(1),
							GoalTotal:         int64(2),
							GoalValueTotal:    1.23,
							GoalValueMean:     1.234,
							GoalValueVariance: 1.2345,
						},
					},
					nil,
				)
			},
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId:  ns,
				GoalId:         gID,
				FeatureId:      fID,
				FeatureVersion: fVersion,
				VariationIds:   []string{vID1},
				StartAt:        correctStartAtUnix,
				EndAt:          correctEndAtUnix,
			},
			expected: &ecproto.GetExperimentGoalCountResponse{
				GoalId: gID,
				VariationCounts: []*ecproto.VariationCount{
					{
						VariationId:             vID1,
						UserCount:               int64(1),
						EventCount:              int64(2),
						ValueSum:                1.23,
						ValueSumPerUserMean:     1.234,
						ValueSumPerUserVariance: 1.2345,
					},
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: all variations",
			setup: func(s *eventCounterService) {
				s.eventStorage.(*dwhmock.MockEventStorage).EXPECT().QueryGoalCount(ctx, ns, correctStartAt, correctEndAt, gID, fID, fVersion).Return(
					[]*dwhdatabase.GoalEventCount{
						{
							VariationID:       vID1,
							GoalUser:          int64(1),
							GoalTotal:         int64(2),
							GoalValueTotal:    1.23,
							GoalValueMean:     1.234,
							GoalValueVariance: 1.2345,
						},
						{
							VariationID:       vID2,
							GoalUser:          int64(12),
							GoalTotal:         int64(123),
							GoalValueTotal:    123.45,
							GoalValueMean:     123.456,
							GoalValueVariance: 123.4567,
						},
					},
					nil,
				)
			},
			input: &ecproto.GetExperimentGoalCountRequest{
				EnvironmentId:  ns,
				GoalId:         gID,
				FeatureId:      fID,
				FeatureVersion: fVersion,
				VariationIds:   []string{vID1, vID2},
				StartAt:        correctStartAtUnix,
				EndAt:          correctEndAtUnix,
			},
			expected: &ecproto.GetExperimentGoalCountResponse{
				GoalId: gID,
				VariationCounts: []*ecproto.VariationCount{
					{
						VariationId:             vID1,
						UserCount:               int64(1),
						EventCount:              int64(2),
						ValueSum:                1.23,
						ValueSumPerUserMean:     1.234,
						ValueSumPerUserVariance: 1.2345,
					},
					{
						VariationId:             vID2,
						UserCount:               int64(12),
						EventCount:              int64(123),
						ValueSum:                123.45,
						ValueSumPerUserMean:     123.456,
						ValueSumPerUserVariance: 123.4567,
					},
				},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEventCounterService(t, mockController, nil, p.orgRole, p.envRole)
			if p.setup != nil {
				p.setup(s)
			}
			actual, err := s.GetExperimentGoalCount(ctx, p.input)
			assert.Equal(t, p.expected, actual)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestGetStartTime(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc              string
		inputEndAt        time.Time
		inputDurationDays int
		expected          time.Time
		expectedErr       error
	}{
		{
			desc:              "success",
			inputEndAt:        time.Date(2020, 12, 25, 0, 0, 0, 0, time.UTC),
			inputDurationDays: 10,
			expected:          time.Date(2020, 12, 15, 0, 0, 0, 0, time.UTC),
			expectedErr:       nil,
		},
		{
			desc:              "bucket boundaries are UTC midnights regardless of input zone",
			inputEndAt:        time.Date(2020, 12, 25, 8, 0, 0, 0, jpLocation), // 2020-12-24 23:00 UTC
			inputDurationDays: 10,
			expected:          time.Date(2020, 12, 14, 0, 0, 0, 0, time.UTC),
			expectedErr:       nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			actual := truncateDate(getStartTime(p.inputEndAt, p.inputDurationDays))
			assert.Equal(t, p.expected.Unix(), actual.Unix())
		})
	}
}

func TestGetDailyTimestamps(t *testing.T) {
	t.Parallel()

	endAt := time.Date(2020, 12, 25, 8, 0, 0, 0, jpLocation)
	startAt := truncateDate(getStartTime(endAt, 3))

	patterns := []struct {
		desc             string
		startAt          time.Time
		expectedElements []int64
		expectedLen      int
	}{
		{
			desc:    "success",
			startAt: startAt,
			expectedElements: []int64{
				getDate(startAt),
				getDate(startAt.AddDate(0, 0, 1)),
				getDate(startAt.AddDate(0, 0, 2)),
				getDate(endAt),
			},
			expectedLen: 4,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			actual := getDailyTimestamps(p.startAt, 3)
			assert.Equal(t, p.expectedElements, actual)
			assert.Len(t, actual, p.expectedLen)
		})
	}
}

func TestGetOneDayTimestamps(t *testing.T) {
	t.Parallel()

	endAt := time.Now()
	startAt := truncateDate(getStartTime(endAt, 30))

	patterns := []struct {
		desc             string
		startAt          time.Time
		expectedElements []int64
		expectedLen      int
	}{
		{
			desc:    "success",
			startAt: startAt,
			expectedElements: []int64{
				getDate(startAt),
				getDate(startAt.Add(1 * time.Hour)),
				getDate(startAt.Add(23 * time.Hour)),
			},
			expectedLen: 24,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			actual := getOneDayTimestamps(p.startAt)
			for _, e := range p.expectedElements {
				assert.Contains(t, actual, int64(e))
			}
			assert.Len(t, actual, p.expectedLen)
		})
	}
}

func TestGetCountKeys(t *testing.T) {
	t.Parallel()

	s := &eventCounterService{}
	environmentId := "env-1"
	fID := "fid"
	vID := "vid"
	day1 := time.Date(2024, 3, 8, 0, 0, 0, 0, time.UTC).Unix()
	day2 := time.Date(2024, 3, 9, 0, 0, 0, 0, time.UTC).Unix()
	day3 := time.Date(2024, 3, 10, 0, 0, 0, 0, time.UTC).Unix()

	t.Run("minute unit: one minute-tier key per point", func(t *testing.T) {
		keys := s.getEventCountKeys([]int64{day1, day2}, ecproto.Timeseries_MINUTE, 0, environmentId, fID, vID)
		assert.Equal(t, [][]string{{
			fmt.Sprintf("env-1:ec1m:%d:fid:vid", day1),
			fmt.Sprintf("env-1:ec1m:%d:fid:vid", day2),
		}}, keys)
	})

	t.Run("hour unit: one hourly key per point, same keys as before", func(t *testing.T) {
		keys := s.getEventCountKeys([]int64{day1, day2}, ecproto.Timeseries_HOUR, 0, environmentId, fID, vID)
		assert.Equal(t, [][]string{{
			fmt.Sprintf("env-1:ec:%d:fid:vid", day1),
			fmt.Sprintf("env-1:ec:%d:fid:vid", day2),
		}}, keys)
	})

	t.Run("day unit without cutover: every day falls back to 24 hourly keys", func(t *testing.T) {
		keys := s.getUserCountKeys([]int64{day1, day2}, ecproto.Timeseries_DAY, 0, environmentId, fID, vID)
		require.Len(t, keys, 2)
		for i, day := range []int64{day1, day2} {
			require.Len(t, keys[i], 24)
			for h := 0; h < 24; h++ {
				assert.Equal(t, fmt.Sprintf("env-1:uc:%d:fid:vid", day+int64(h)*3600), keys[i][h])
			}
		}
	})

	t.Run("day unit with cutover: each day served from exactly one source", func(t *testing.T) {
		// Cutover at day2: day1 falls back to hourly keys, day2/day3 are
		// served from the daily tier.
		keys := s.getUserCountKeys([]int64{day1, day2, day3}, ecproto.Timeseries_DAY, day2, environmentId, fID, vID)
		require.Len(t, keys, 3)
		assert.Len(t, keys[0], 24)
		for _, k := range keys[0] {
			assert.Contains(t, k, ":uc:", "pre-cutover day must only read hourly keys")
		}
		assert.Equal(t, []string{fmt.Sprintf("env-1:uc1d:%d:fid:vid", day2)}, keys[1])
		assert.Equal(t, []string{fmt.Sprintf("env-1:uc1d:%d:fid:vid", day3)}, keys[2])
		// No key may appear in more than one point (no double counting path).
		seen := map[string]struct{}{}
		for _, point := range keys {
			for _, k := range point {
				_, dup := seen[k]
				assert.False(t, dup, "key %s served twice", k)
				seen[k] = struct{}{}
			}
		}
	})
}

func TestGetDailyCutover(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		setup       func(*cachemock.MockMultiGetDeleteCountCache)
		expected    int64
		expectedErr bool
	}{
		{
			// Absent is the only case that may fall back to hourly keys: the
			// daily tier was never declared complete, so hourly keys hold
			// everything there is.
			desc: "marker absent falls back to zero",
			setup: func(m *cachemock.MockMultiGetDeleteCountCache) {
				m.EXPECT().Get(cachev3.EvaluationDailyCutoverKey).Return(nil, cache.ErrNotFound)
			},
			expected: 0,
		},
		{
			// A transient error must propagate: falling back to hourly keys
			// would silently truncate 60/90-day history to the ~30 days of
			// hourly retention.
			desc: "redis error is propagated",
			setup: func(m *cachemock.MockMultiGetDeleteCountCache) {
				m.EXPECT().Get(cachev3.EvaluationDailyCutoverKey).Return(nil, errors.New("internal"))
			},
			expectedErr: true,
		},
		{
			desc: "unexpected value type is propagated",
			setup: func(m *cachemock.MockMultiGetDeleteCountCache) {
				m.EXPECT().Get(cachev3.EvaluationDailyCutoverKey).Return(12345, nil)
			},
			expectedErr: true,
		},
		{
			desc: "unparsable marker is propagated",
			setup: func(m *cachemock.MockMultiGetDeleteCountCache) {
				m.EXPECT().Get(cachev3.EvaluationDailyCutoverKey).Return([]byte("not-a-number"), nil)
			},
			expectedErr: true,
		},
		{
			desc: "valid marker",
			setup: func(m *cachemock.MockMultiGetDeleteCountCache) {
				m.EXPECT().Get(cachev3.EvaluationDailyCutoverKey).Return([]byte("1709942400"), nil)
			},
			expected: 1709942400,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			m := cachemock.NewMockMultiGetDeleteCountCache(mockController)
			p.setup(m)
			s := &eventCounterService{counterCache: m, logger: zap.NewNop()}
			cutover, err := s.getDailyCutover()
			if p.expectedErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, p.expected, cutover)
		})
	}
}

func TestGetTotalEventCounts(t *testing.T) {
	mockController := gomock.NewController(t)
	patterns := []struct {
		desc     string
		input    []float64
		expected int64
	}{
		{
			desc: "success: integer",
			input: []float64{
				1,
				3,
				2,
			},
			expected: 6,
		},
		{
			desc: "success: float",
			input: []float64{
				1.3,
				3.9,
				2.0,
			},
			expected: 7,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			gs := newEventCounterService(t, mockController, nil, nil, nil)
			actual := gs.getTotalEventCounts(p.input)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestGetTimestamps(t *testing.T) {
	mockController := gomock.NewController(t)
	patterns := []struct {
		desc         string
		input        ecproto.GetEvaluationTimeseriesCountRequest_TimeRange
		expectedLen  int
		expectedUnit ecproto.Timeseries_Unit
		expectedErr  error
	}{
		{
			desc:        "fail: errUnknownTimeRange",
			input:       ecproto.GetEvaluationTimeseriesCountRequest_TimeRange(100),
			expectedErr: errUnknownTimeRange,
		},
		{
			desc:         "success: TWENTY_FOUR_HOURS",
			input:        ecproto.GetEvaluationTimeseriesCountRequest_TWENTY_FOUR_HOURS,
			expectedLen:  24,
			expectedUnit: ecproto.Timeseries_HOUR,
		},
		{
			desc:         "success: SEVEN_DAYS",
			input:        ecproto.GetEvaluationTimeseriesCountRequest_SEVEN_DAYS,
			expectedLen:  7,
			expectedUnit: ecproto.Timeseries_DAY,
		},
		{
			desc:         "success: FOURTEEN_DAYS",
			input:        ecproto.GetEvaluationTimeseriesCountRequest_FOURTEEN_DAYS,
			expectedLen:  14,
			expectedUnit: ecproto.Timeseries_DAY,
		},
		{
			desc:         "success: THIRTY_DAYS",
			input:        ecproto.GetEvaluationTimeseriesCountRequest_THIRTY_DAYS,
			expectedLen:  30,
			expectedUnit: ecproto.Timeseries_DAY,
		},
		{
			desc:         "success: ONE_HOUR",
			input:        ecproto.GetEvaluationTimeseriesCountRequest_ONE_HOUR,
			expectedLen:  60,
			expectedUnit: ecproto.Timeseries_MINUTE,
		},
		{
			desc:         "success: SIXTY_DAYS",
			input:        ecproto.GetEvaluationTimeseriesCountRequest_SIXTY_DAYS,
			expectedLen:  60,
			expectedUnit: ecproto.Timeseries_DAY,
		},
		{
			desc:         "success: NINETY_DAYS",
			input:        ecproto.GetEvaluationTimeseriesCountRequest_NINETY_DAYS,
			expectedLen:  90,
			expectedUnit: ecproto.Timeseries_DAY,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			gs := newEventCounterService(t, mockController, nil, nil, nil)
			timestamps, timestampUnit, err := gs.getTimestamps(p.input)
			assert.Equal(t, p.expectedErr, err)
			assert.Len(t, timestamps, p.expectedLen)
			assert.Equal(t, timestampUnit, p.expectedUnit)
		})
	}
}

func TestGetVariationIDs(t *testing.T) {
	t.Parallel()

	vID1 := newUUID(t)
	vID2 := newUUID(t)

	patterns := []struct {
		desc       string
		variations []*featureproto.Variation
		expected   []string
	}{
		{
			desc: "success",
			variations: []*featureproto.Variation{
				{
					Id:    vID1,
					Value: "true",
				},
				{
					Id:    vID2,
					Value: "false",
				},
			},
			expected: []string{
				vID1, vID2, defaultVariationID,
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			actual := getVariationIDs(p.variations)
			assert.Equal(t, actual, p.expected)
		})
	}
}

func TestGetEvaluationTimeseriesCount(t *testing.T) {
	t.Parallel()

	mockController := gomock.NewController(t)
	defer mockController.Finish()
	ctx := createContextWithToken(t, false)
	environmentId := "ns0"
	fID := "fid"
	vID0 := "vid0"
	vID1 := "vid1"
	randomNumberGroup := getRandomNumberGroup(3)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		orgRole     *accountproto.AccountV2_Role_Organization
		envRole     *accountproto.AccountV2_Role_Environment
		setup       func(context.Context, *eventCounterService)
		input       *ecproto.GetEvaluationTimeseriesCountRequest
		expected    *ecproto.GetEvaluationTimeseriesCountResponse
		expectedErr error
	}{
		{
			desc: "error: ErrFeatureIDRequired",
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: "ns0",
			},
			expectedErr: statusFeatureIDRequired.Err(),
		},
		{
			desc: "error: ErrUnknownTimeRange",
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: "ns0",
				FeatureId:     fID,
			},
			expectedErr: statusUnknownTimeRange.Err(),
		},
		{
			desc: "error: get feature failed",
			setup: func(ctx context.Context, s *eventCounterService) {
				s.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(ctx, &featureproto.GetFeatureRequest{
					EnvironmentId: environmentId,
					Id:            fID,
				}).Return(
					&featureproto.GetFeatureResponse{
						Feature: &featureproto.Feature{
							Id:         "fid",
							Variations: []*featureproto.Variation{{Id: "vid0"}, {Id: "vid1"}},
						},
					}, pkgErr.NewErrorInternal(pkgErr.EventCounterPackageName, "internal"))
			},
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: environmentId,
				FeatureId:     fID,
				TimeRange:     ecproto.GetEvaluationTimeseriesCountRequest_FOURTEEN_DAYS,
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EventCounterPackageName, "internal")).Err(),
		},
		{
			desc: "error: get event counts failed",
			setup: func(ctx context.Context, s *eventCounterService) {
				s.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(ctx, &featureproto.GetFeatureRequest{
					EnvironmentId: environmentId,
					Id:            fID,
				}).Return(
					&featureproto.GetFeatureResponse{
						Feature: &featureproto.Feature{
							Id:         "fid",
							Variations: []*featureproto.Variation{{Id: "vid0"}, {Id: "vid1"}},
						},
					}, nil)
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().GetEventCountsV2(gomock.Any()).Return(
					nil, errors.New("error")).AnyTimes()
			},
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: environmentId,
				FeatureId:     fID,
				TimeRange:     ecproto.GetEvaluationTimeseriesCountRequest_FOURTEEN_DAYS,
			},
			expectedErr: statusInternal.Err(),
		},
		{
			// A transient marker read failure must fail the request, not
			// silently fall back to hourly keys: hourly keys only cover ~30
			// days, so a 90-day chart would come back truncated to 30 days
			// of data followed by zeros while the daily tier still holds the
			// full history.
			desc: "error: daily cutover marker read failed must not truncate history",
			setup: func(ctx context.Context, s *eventCounterService) {
				s.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(ctx, &featureproto.GetFeatureRequest{
					EnvironmentId: environmentId,
					Id:            fID,
				}).Return(
					&featureproto.GetFeatureResponse{
						Feature: &featureproto.Feature{
							Id:         "fid",
							Variations: []*featureproto.Variation{{Id: "vid0"}, {Id: "vid1"}},
						},
					}, nil)
				counterCache := cachemock.NewMockMultiGetDeleteCountCache(mockController)
				counterCache.EXPECT().
					Get(cachev3.EvaluationDailyCutoverKey).
					Return(nil, errors.New("redis: connection reset"))
				s.counterCache = counterCache
				// No count key may be read when the marker is unreadable.
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
					GetEventCountsV2(gomock.Any()).Times(0)
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
					CountUniqueUsers(gomock.Any()).Times(0)
			},
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: environmentId,
				FeatureId:     fID,
				TimeRange:     ecproto.GetEvaluationTimeseriesCountRequest_NINETY_DAYS,
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "error: CountUniqueUsers failed",
			setup: func(ctx context.Context, s *eventCounterService) {
				s.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(ctx, &featureproto.GetFeatureRequest{
					EnvironmentId: environmentId,
					Id:            fID,
				}).Return(
					&featureproto.GetFeatureResponse{
						Feature: &featureproto.Feature{
							Id:         "fid",
							Variations: []*featureproto.Variation{{Id: "vid0"}, {Id: "vid1"}},
						},
					}, nil)
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().GetEventCountsV2(gomock.Any()).Return(
					[]float64{
						1, 3, 5,
					}, nil).AnyTimes()
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().CountUniqueUsers(gomock.Any()).Return(
					int64(0), errors.New("error1")).AnyTimes()
			},
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: environmentId,
				FeatureId:     fID,
				TimeRange:     ecproto.GetEvaluationTimeseriesCountRequest_FOURTEEN_DAYS,
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc:    "error: ErrPermissionDenied",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_UNASSIGNED),
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: environmentId,
				FeatureId:     fID,
				TimeRange:     ecproto.GetEvaluationTimeseriesCountRequest_FOURTEEN_DAYS,
			},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_EDITOR),
			setup: func(ctx context.Context, s *eventCounterService) {
				s.featureClient.(*featureclientmock.MockClient).EXPECT().GetFeature(ctx, &featureproto.GetFeatureRequest{
					EnvironmentId: environmentId,
					Id:            fID,
				}).Return(
					&featureproto.GetFeatureResponse{
						Feature: &featureproto.Feature{
							Id:         "fid",
							Variations: []*featureproto.Variation{{Id: vID0}, {Id: vID1}},
						},
					}, nil)
				vIDs := []string{vID0, vID1, defaultVariationID}
				hourlyTimeStamps := getFourteenDaysTimestamps()
				for idx, vID := range vIDs {
					ec := getEventCountKeysV2(vID, fID, environmentId, hourlyTimeStamps)
					val := randomNumberGroup[idx]
					s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().GetEventCountsV2(ec).Return(
						val, nil)
					uc := getUserCountKeysV2(vID, fID, environmentId, hourlyTimeStamps)
					for idx := range hourlyTimeStamps {
						s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().CountUniqueUsers(uc[idx]).Return(int64(0), nil)
					}
					s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().CountUniqueUsers(s.flattenAry(uc)).Return(int64(0), nil)
				}
			},
			input: &ecproto.GetEvaluationTimeseriesCountRequest{
				EnvironmentId: environmentId,
				FeatureId:     fID,
				TimeRange:     ecproto.GetEvaluationTimeseriesCountRequest_FOURTEEN_DAYS,
			},
			expected: &ecproto.GetEvaluationTimeseriesCountResponse{
				EventCounts: []*ecproto.VariationTimeseries{
					{
						VariationId: vID0,
					},
					{
						VariationId: vID1,
					},
					{
						VariationId: defaultVariationID,
					},
				},
				UserCounts: []*ecproto.VariationTimeseries{
					{
						VariationId: vID0,
					},
					{
						VariationId: vID1,
					},
					{
						VariationId: defaultVariationID,
					},
				},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEventCounterService(t, mockController, nil, p.orgRole, p.envRole)
			if p.setup != nil {
				p.setup(ctx, s)
			}
			actual, err := s.GetEvaluationTimeseriesCount(ctx, p.input)
			if p.expectedErr == nil {
				for idx := range p.expected.EventCounts {
					actualTs := actual.EventCounts[idx]
					assert.Equal(t, p.expected.EventCounts[idx].VariationId, actualTs.VariationId)
					assert.Equal(t, randomNumberGroup[idx], actualTs.Timeseries.Values)
					assert.Len(t, actualTs.Timeseries.Timestamps, 14)
				}
				for idx := range p.expected.UserCounts {
					actualTs := actual.EventCounts[idx]
					assert.Equal(t, p.expected.UserCounts[idx].VariationId, actualTs.VariationId)
					assert.Equal(t, randomNumberGroup[idx], actualTs.Timeseries.Values)
					assert.Len(t, actualTs.Timeseries.Timestamps, 14)
				}
			}
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestGetOpsEvaluationUserCount(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	ctx := createContextWithToken(t, false)
	environmentId := "ns0"
	opsRuleID := "rule0"
	clauseID := "clause0"
	fID := "fid0"
	fVersion := 2
	vID0 := "vid0"
	cacheKey := "ns0:autoops:evaluation:fid0:2:rule0:clause0:vid0"
	cacheKeyWithoutNS := "autoops:evaluation:fid0:2:rule0:clause0:vid0"
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		setup       func(*eventCounterService)
		envId       *string
		orgRole     *accountproto.AccountV2_Role_Organization
		envRole     *accountproto.AccountV2_Role_Environment
		input       *ecproto.GetOpsEvaluationUserCountRequest
		expected    *ecproto.GetOpsEvaluationUserCountResponse
		expectedErr error
	}{
		{
			desc: "error: ErrOpsRuleIDRequired",
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				EnvironmentId:  environmentId,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expectedErr: statusAutoOpsRuleIDRequired.Err(),
		},
		{
			desc: "error: ErrClauseIDRequired",
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expectedErr: statusClauseIDRequired.Err(),
		},
		{
			desc: "error: ErrFeatureIDRequired",
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expectedErr: statusFeatureIDRequired.Err(),
		},
		{
			desc: "error: ErrFeatureVersionRequired",
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				EnvironmentId: environmentId,
				OpsRuleId:     opsRuleID,
				ClauseId:      clauseID,
				FeatureId:     fID,
				VariationId:   vID0,
			},
			expectedErr: statusFeatureVersionRequired.Err(),
		},
		{
			desc: "error: ErrVariationIDRequired",
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
			},
			expectedErr: statusVariationIDRequired.Err(),
		},
		{
			desc:    "error: ErrPermissionDenied",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_UNASSIGNED),
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
					GetUserCount(cacheKey).Return(int64(1234), nil)
			},
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expected: &ecproto.GetOpsEvaluationUserCountResponse{
				OpsRuleId: opsRuleID,
				ClauseId:  clauseID,
				Count:     1234,
			},
			expectedErr: nil,
		},
		{
			desc:  "success: without environment_id",
			envId: toPtr(""),
			setup: func(s *eventCounterService) {
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
					GetUserCount(cacheKeyWithoutNS).Return(int64(9876), nil)
			},
			input: &ecproto.GetOpsEvaluationUserCountRequest{
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expected: &ecproto.GetOpsEvaluationUserCountResponse{
				OpsRuleId: opsRuleID,
				ClauseId:  clauseID,
				Count:     9876,
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			gs := newEventCounterService(t, mockController, p.envId, p.orgRole, p.envRole)
			if p.setup != nil {
				p.setup(gs)
			}
			actual, err := gs.GetOpsEvaluationUserCount(ctx, p.input)
			assert.Equal(t, p.expected, actual, "%s", p.desc)
			assert.Equal(t, p.expectedErr, err, "%s", p.desc)
		})
	}
}

func TestGetOpsGoalUserCount(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	ctx := createContextWithToken(t, false)
	environmentId := "ns0"
	opsRuleID := "rule0"
	clauseID := "clause0"
	fID := "fid0"
	fVersion := 2
	vID0 := "vid0"
	cacheKey := "ns0:autoops:goal:fid0:2:rule0:clause0:vid0"
	cacheKeyWithoutNS := "autoops:goal:fid0:2:rule0:clause0:vid0"
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	patterns := []struct {
		desc        string
		setup       func(*eventCounterService)
		envId       *string
		orgRole     *accountproto.AccountV2_Role_Organization
		envRole     *accountproto.AccountV2_Role_Environment
		input       *ecproto.GetOpsGoalUserCountRequest
		expected    *ecproto.GetOpsGoalUserCountResponse
		expectedErr error
	}{
		{
			desc: "error: ErrOpsRuleIDRequired",
			input: &ecproto.GetOpsGoalUserCountRequest{
				EnvironmentId:  environmentId,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expectedErr: statusAutoOpsRuleIDRequired.Err(),
		},
		{
			desc: "error: ErrClauseIDRequired",
			input: &ecproto.GetOpsGoalUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expectedErr: statusClauseIDRequired.Err(),
		},
		{
			desc: "error: ErrFeatureIDRequired",
			input: &ecproto.GetOpsGoalUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expectedErr: statusFeatureIDRequired.Err(),
		},
		{
			desc: "error: ErrFeatureVersionRequired",
			input: &ecproto.GetOpsGoalUserCountRequest{
				EnvironmentId: environmentId,
				OpsRuleId:     opsRuleID,
				ClauseId:      clauseID,
				FeatureId:     fID,
				VariationId:   vID0,
			},
			expectedErr: statusFeatureVersionRequired.Err(),
		},
		{
			desc: "error: ErrVariationIDRequired",
			input: &ecproto.GetOpsGoalUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
			},
			expectedErr: statusVariationIDRequired.Err(),
		},
		{
			desc:    "error: ErrPermissionDenied",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_UNASSIGNED),
			input: &ecproto.GetOpsGoalUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success",
			orgRole: toPtr(accountproto.AccountV2_Role_Organization_MEMBER),
			envRole: toPtr(accountproto.AccountV2_Role_Environment_VIEWER),
			setup: func(s *eventCounterService) {
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
					GetUserCount(cacheKey).Return(int64(1234), nil)
			},
			input: &ecproto.GetOpsGoalUserCountRequest{
				EnvironmentId:  environmentId,
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expected: &ecproto.GetOpsGoalUserCountResponse{
				OpsRuleId: opsRuleID,
				ClauseId:  clauseID,
				Count:     1234,
			},
			expectedErr: nil,
		},
		{
			desc:  "success: without environment_id",
			envId: toPtr(""),
			setup: func(s *eventCounterService) {
				s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
					GetUserCount(cacheKeyWithoutNS).Return(int64(9876), nil)
			},
			input: &ecproto.GetOpsGoalUserCountRequest{
				OpsRuleId:      opsRuleID,
				ClauseId:       clauseID,
				FeatureId:      fID,
				FeatureVersion: int32(fVersion),
				VariationId:    vID0,
			},
			expected: &ecproto.GetOpsGoalUserCountResponse{
				OpsRuleId: opsRuleID,
				ClauseId:  clauseID,
				Count:     9876,
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			gs := newEventCounterService(t, mockController, p.envId, p.orgRole, p.envRole)
			if p.setup != nil {
				p.setup(gs)
			}
			actual, err := gs.GetOpsGoalUserCount(ctx, p.input)
			assert.Equal(t, p.expected, actual, "%s", p.desc)
			assert.Equal(t, p.expectedErr, err, "%s", p.desc)
		})
	}
}

func getRandomNumberGroup(size int) [][]float64 {
	group := make([][]float64, 0, size)
	for i := 0; i < size; i++ {
		group = append(group, getRandomNumbers())
	}
	return group
}

func getRandomNumbers() []float64 {
	size := 31
	nums := make([]float64, 0, size)
	for i := 0; i < size; i++ {
		nums = append(nums, rand.Float64())
	}
	return nums
}

func getEventCountKeysV2(vID, fID, environmentId string, timeStamps [][]int64) [][]string {
	eventCountKeys := [][]string{}
	for _, day := range timeStamps {
		hourly := []string{}
		for _, hour := range day {
			ec := newEvaluationCountkey(EventCountPrefix, fID, vID, environmentId, hour)
			hourly = append(hourly, ec)
		}
		eventCountKeys = append(eventCountKeys, hourly)
	}
	return eventCountKeys
}

func getUserCountKeysV2(vID, fID, environmentId string, timeStamps [][]int64) [][]string {
	userCountKeys := [][]string{}
	for _, day := range timeStamps {
		hourly := []string{}
		for _, hour := range day {
			ec := newEvaluationCountkey(UserCountPrefix, fID, vID, environmentId, hour)
			hourly = append(hourly, ec)
		}
		userCountKeys = append(userCountKeys, hourly)
	}
	return userCountKeys
}

func getDate(t time.Time) int64 {
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC).Unix()
}

func newEventCounterService(t *testing.T, mockController *gomock.Controller, specifiedEnvironmentId *string, specifiedOrgRole *accountproto.AccountV2_Role_Organization, specifiedEnvRole *accountproto.AccountV2_Role_Environment) *eventCounterService {
	var or accountproto.AccountV2_Role_Organization
	var er accountproto.AccountV2_Role_Environment
	var envId string
	if specifiedOrgRole != nil {
		or = *specifiedOrgRole
	} else {
		or = accountproto.AccountV2_Role_Organization_ADMIN
	}
	if specifiedEnvRole != nil {
		er = *specifiedEnvRole
	} else {
		er = accountproto.AccountV2_Role_Environment_EDITOR
	}
	if specifiedEnvironmentId != nil {
		envId = *specifiedEnvironmentId
	} else {
		envId = "ns0"
	}

	logger, err := log.NewLogger()
	require.NoError(t, err)
	metrics := metrics.NewMetrics(
		9999,
		"/metrics",
	)
	reg := metrics.DefaultRegisterer()
	accountClientMock := accountclientmock.NewMockClient(mockController)
	ar := &accountproto.GetAccountV2ByEnvironmentIDResponse{
		Account: &accountproto.AccountV2{
			Email:            "email",
			OrganizationRole: or,
			EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
				{
					EnvironmentId: envId,
					Role:          er,
				},
			},
		},
	}
	accountClientMock.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any()).Return(ar, nil).AnyTimes()
	// The daily cutover marker is absent by default, so daily ranges fall
	// back to hourly keys exactly like the pre-daily-tier read path.
	counterCacheMock := cachemock.NewMockMultiGetDeleteCountCache(mockController)
	counterCacheMock.EXPECT().
		Get(cachev3.EvaluationDailyCutoverKey).
		Return(nil, cache.ErrNotFound).
		AnyTimes()
	return &eventCounterService{
		experimentClient:        experimentclientmock.NewMockClient(mockController),
		featureClient:           featureclientmock.NewMockClient(mockController),
		accountClient:           accountClientMock,
		experimentResultStorage: opmock.NewMockExperimentResultStorage(mockController),
		evaluationCountCacher:   eccachemock.NewMockEventCounterCache(mockController),
		counterCache:            counterCacheMock,
		eventStorage:            dwhmock.NewMockEventStorage(mockController),
		metrics:                 reg,
		location:                jpLocation,
		logger:                  logger.Named("api"),
	}
}

func createContextWithToken(t *testing.T, isSystemAdmin bool) context.Context {
	t.Helper()
	token := &token.AccessToken{
		Email:         "test@example.com",
		IsSystemAdmin: isSystemAdmin,
	}
	ctx := context.TODO()
	return context.WithValue(ctx, rpc.AccessTokenKey, token)
}

func newUUID(t *testing.T) string {
	t.Helper()
	id, err := uuid.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func getFourteenDaysTimestamps() [][]int64 {
	endAt := time.Now()
	startAt := truncateDate(getStartTime(endAt, 13))
	dailyTimeStamps := getDailyTimestamps(startAt, 13)
	hourly := make([][]int64, 0, len(dailyTimeStamps))
	for _, day := range dailyTimeStamps {
		hourly = append(hourly, getOneDayTimestamps(time.Unix(day, 0).UTC()))
	}
	return hourly
}

func getTwentyFourHoursTimestamps() []int64 {
	endAt := time.Now()
	startAt := truncateHour(getStartTime(endAt, 1))
	return getOneDayTimestamps(startAt)
}

func TestGetUserCounts(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	featureID := "fID"
	environmentId := "en"
	vID := "vID"
	fourteenDaysKeys := getUserCountKeysV2(vID, featureID, environmentId, getFourteenDaysTimestamps())
	twentyFourHoursKeys := getUserCountKeysV2(vID, featureID, environmentId, [][]int64{getTwentyFourHoursTimestamps()})
	patterns := []struct {
		desc        string
		unit        ecproto.Timeseries_Unit
		keys        [][]string
		setup       func(*eventCounterService)
		expectedLen int
	}{
		{
			desc: "success: 14 days timestamp",
			unit: ecproto.Timeseries_DAY,
			keys: fourteenDaysKeys,
			setup: func(s *eventCounterService) {
				for _, day := range fourteenDaysKeys {
					s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
						CountUniqueUsers(day).Return(int64(1234), nil)
				}
			},
			expectedLen: 14,
		},
		{
			desc: "success: 24 hours timestamp",
			unit: ecproto.Timeseries_HOUR,
			keys: twentyFourHoursKeys,
			setup: func(s *eventCounterService) {
				for _, hour := range twentyFourHoursKeys[0] {
					s.evaluationCountCacher.(*eccachemock.MockEventCounterCache).EXPECT().
						GetUserCount(hour).Return(int64(1234), nil)
				}
			},
			expectedLen: 24,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			gs := newEventCounterService(t, mockController, nil, nil, nil)
			if p.setup != nil {
				p.setup(gs)
			}
			actual, _ := gs.getUserCounts(p.keys, p.unit)
			assert.Len(t, actual, p.expectedLen)
		})
	}
}

// convert to pointer
func toPtr[T any](value T) *T {
	return &value
}
