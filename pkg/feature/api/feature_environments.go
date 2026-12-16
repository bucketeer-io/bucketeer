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

	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/role"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	envproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// ListFeatureEnvironments lists the environments in the project of the given
// environment where the feature flag exists and the caller has access.
//
// The caller needs the viewer role on the given environment. Every other
// environment is filtered by the caller's roles before the flag is looked up,
// so the response never reveals whether the flag exists in an environment the
// caller cannot access.
func (s *FeatureService) ListFeatureEnvironments(
	ctx context.Context,
	req *featureproto.ListFeatureEnvironmentsRequest,
) (*featureproto.ListFeatureEnvironmentsResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := validateListFeatureEnvironmentsRequest(req); err != nil {
		return nil, err
	}
	projectEnvironments, err := s.listProjectEnvironments(ctx, req.EnvironmentId)
	if err != nil {
		s.logger.Error(
			"Failed to list the environments of the project",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("id", req.Id),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	environments := make([]*envproto.EnvironmentV2, 0, len(projectEnvironments))
	environmentIDs := make([]string, 0, len(projectEnvironments))
	for _, e := range projectEnvironments {
		if !canAccessEnvironment(editor, e.Id) {
			continue
		}
		environments = append(environments, e)
		environmentIDs = append(environmentIDs, e.Id)
	}
	states, err := s.featureStorage.ListFeatureEnvironmentStates(ctx, req.Id, environmentIDs)
	if err != nil {
		s.logger.Error(
			"Failed to list the environments of the feature",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("id", req.Id),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	stateByEnvironmentID := make(map[string]*v2fs.FeatureEnvironmentState, len(states))
	for _, state := range states {
		stateByEnvironmentID[state.EnvironmentID] = state
	}
	featureEnvironments := make([]*featureproto.FeatureEnvironment, 0, len(states))
	for _, e := range environments {
		state, ok := stateByEnvironmentID[e.Id]
		if !ok {
			continue
		}
		featureEnvironments = append(featureEnvironments, &featureproto.FeatureEnvironment{
			EnvironmentId:      e.Id,
			EnvironmentName:    e.Name,
			EnvironmentUrlCode: e.UrlCode,
			ProjectId:          e.ProjectId,
			Enabled:            state.Enabled,
			Archived:           state.Archived,
		})
	}
	return &featureproto.ListFeatureEnvironmentsResponse{
		Environments: featureEnvironments,
	}, nil
}

// listProjectEnvironments lists the non-archived environments of the project
// that the given environment belongs to, ordered by name.
func (s *FeatureService) listProjectEnvironments(
	ctx context.Context,
	environmentID string,
) ([]*envproto.EnvironmentV2, error) {
	envResp, err := s.environmentClient.GetEnvironmentV2(ctx, &envproto.GetEnvironmentV2Request{
		Id: environmentID,
	})
	if err != nil {
		return nil, err
	}
	environment := envResp.Environment
	var environments []*envproto.EnvironmentV2
	cursor := ""
	for {
		resp, err := s.environmentClient.ListEnvironmentsV2(ctx, &envproto.ListEnvironmentsV2Request{
			PageSize:       listRequestSize,
			Cursor:         cursor,
			OrderBy:        envproto.ListEnvironmentsV2Request_NAME,
			OrderDirection: envproto.ListEnvironmentsV2Request_ASC,
			ProjectId:      environment.ProjectId,
			OrganizationId: environment.OrganizationId,
			Archived:       wrapperspb.Bool(false),
		})
		if err != nil {
			return nil, err
		}
		environments = append(environments, resp.Environments...)
		size := len(resp.Environments)
		if size == 0 || size < listRequestSize {
			return environments, nil
		}
		cursor = resp.Cursor
	}
}

// canAccessEnvironment reports whether the editor may see the environment.
// System admins and the organization's admins and owners see every
// environment. Members only see the environments they hold a role in.
func canAccessEnvironment(editor *eventproto.Editor, environmentID string) bool {
	if editor.IsAdmin ||
		editor.OrganizationRole >= accountproto.AccountV2_Role_Organization_ADMIN {
		return true
	}
	return role.HasEnvironmentAccess(editor, environmentID)
}
