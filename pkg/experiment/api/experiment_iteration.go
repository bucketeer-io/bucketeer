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

	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

// Iterations are not served until the backend for them ships.
var statusIterationUnimplemented = status.Error(codes.Unimplemented, "experiment: iterations are not available yet")

func (s *experimentService) StartExperimentIteration(
	ctx context.Context,
	req *proto.StartExperimentIterationRequest,
) (*proto.StartExperimentIterationResponse, error) {
	return nil, statusIterationUnimplemented
}

func (s *experimentService) StopExperimentIteration(
	ctx context.Context,
	req *proto.StopExperimentIterationRequest,
) (*proto.StopExperimentIterationResponse, error) {
	return nil, statusIterationUnimplemented
}

func (s *experimentService) ListExperimentIterations(
	ctx context.Context,
	req *proto.ListExperimentIterationsRequest,
) (*proto.ListExperimentIterationsResponse, error) {
	if _, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER, req.EnvironmentId,
	); err != nil {
		return nil, err
	}
	if req.Id == "" {
		return nil, statusExperimentIDRequired.Err()
	}
	if _, err := s.experimentStorage.GetExperiment(ctx, req.Id, req.EnvironmentId); err != nil {
		if errors.Is(err, v2es.ErrExperimentNotFound) {
			return nil, statusExperimentNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	iterations, err := s.experimentStorage.ListExperimentIterations(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		s.logger.Error(
			"Failed to list experiment iterations",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
				zap.String("experimentId", req.Id),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &proto.ListExperimentIterationsResponse{Iterations: iterations}, nil
}
