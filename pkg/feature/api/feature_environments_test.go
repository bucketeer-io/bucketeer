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
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	accountclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	envclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client/mock"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	envproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestListFeatureEnvironments(t *testing.T) {
	t.Parallel()

	const (
		// Email of the tokens created by the createContextWithToken helpers.
		callerEmail = "email"
		featureID   = "feature-0"
		projectID   = "project-0"
		orgID       = "org-0"
		devEnvID    = "env-dev"
		prodEnvID   = "env-prod"
		stgEnvID    = "env-stg"
		// An environment of an organization the caller has no account in.
		foreignEnvID = "env-foreign"

		roleViewer     = accountproto.AccountV2_Role_Environment_VIEWER
		roleEditor     = accountproto.AccountV2_Role_Environment_EDITOR
		roleUnassigned = accountproto.AccountV2_Role_Environment_UNASSIGNED
		orgMember      = accountproto.AccountV2_Role_Organization_MEMBER
		orgAdmin       = accountproto.AccountV2_Role_Organization_ADMIN
	)

	// The non-archived environments of the project, ordered by name.
	projectEnvironments := func() []*envproto.EnvironmentV2 {
		return []*envproto.EnvironmentV2{
			{Id: devEnvID, Name: "Development", UrlCode: "dev", ProjectId: projectID, OrganizationId: orgID},
			{Id: prodEnvID, Name: "Production", UrlCode: "prod", ProjectId: projectID, OrganizationId: orgID},
			{Id: stgEnvID, Name: "Staging", UrlCode: "stg", ProjectId: projectID, OrganizationId: orgID},
		}
	}
	featureEnvironment := func(id, name, urlCode string, enabled, archived bool) *featureproto.FeatureEnvironment {
		return &featureproto.FeatureEnvironment{
			EnvironmentId:      id,
			EnvironmentName:    name,
			EnvironmentUrlCode: urlCode,
			ProjectId:          projectID,
			Enabled:            enabled,
			Archived:           archived,
		}
	}
	errEnvironment := status.Error(codes.Unavailable, "environment service unavailable")
	errStorage := errors.New("storage error")

	cases := []struct {
		name string
		// A system admin token is authorized without an account lookup.
		systemAdmin bool
		orgRole     accountproto.AccountV2_Role_Organization
		// Environment roles of the caller's account. Environments missing from
		// the map have no entry in the account.
		roles map[string]accountproto.AccountV2_Role_Environment
		req   *featureproto.ListFeatureEnvironmentsRequest
		// Error returned by the environment client, if any.
		environmentErr error
		// Environment IDs the storage is expected to be queried with. Nil means
		// the storage must not be queried.
		wantQueried []string
		states      []*v2fs.FeatureEnvironmentState
		storageErr  error
		want        []*featureproto.FeatureEnvironment
		wantErr     error
	}{
		{
			name:    "rejects a caller without a role on the source environment",
			orgRole: orgMember,
			roles:   map[string]accountproto.AccountV2_Role_Environment{prodEnvID: roleEditor},
			req:     &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantErr: statusPermissionDenied.Err(),
		},
		{
			name:    "rejects a caller with an unassigned role on the source environment",
			orgRole: orgMember,
			roles: map[string]accountproto.AccountV2_Role_Environment{
				devEnvID:  roleUnassigned,
				prodEnvID: roleEditor,
			},
			req:     &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantErr: statusPermissionDenied.Err(),
		},
		{
			name:    "rejects a source environment of another organization",
			orgRole: orgMember,
			roles:   map[string]accountproto.AccountV2_Role_Environment{devEnvID: roleViewer},
			req:     &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: foreignEnvID},
			wantErr: statusUnauthenticated.Err(),
		},
		{
			name:    "rejects a request without a feature ID",
			orgRole: orgMember,
			roles:   map[string]accountproto.AccountV2_Role_Environment{devEnvID: roleViewer},
			req:     &featureproto.ListFeatureEnvironmentsRequest{EnvironmentId: devEnvID},
			wantErr: statusMissingID.Err(),
		},
		{
			name:    "member only sees the environments they hold a role in",
			orgRole: orgMember,
			roles: map[string]accountproto.AccountV2_Role_Environment{
				devEnvID:  roleViewer,
				prodEnvID: roleEditor,
			},
			req:         &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantQueried: []string{devEnvID, prodEnvID},
			states: []*v2fs.FeatureEnvironmentState{
				{EnvironmentID: prodEnvID, Enabled: false},
				{EnvironmentID: devEnvID, Enabled: true},
			},
			want: []*featureproto.FeatureEnvironment{
				featureEnvironment(devEnvID, "Development", "dev", true, false),
				featureEnvironment(prodEnvID, "Production", "prod", false, false),
			},
		},
		{
			name:    "member does not see an environment with an unassigned role",
			orgRole: orgMember,
			roles: map[string]accountproto.AccountV2_Role_Environment{
				devEnvID:  roleViewer,
				prodEnvID: roleUnassigned,
				stgEnvID:  roleViewer,
			},
			req:         &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantQueried: []string{devEnvID, stgEnvID},
			states: []*v2fs.FeatureEnvironmentState{
				{EnvironmentID: devEnvID, Enabled: true},
				{EnvironmentID: stgEnvID, Enabled: true},
			},
			want: []*featureproto.FeatureEnvironment{
				featureEnvironment(devEnvID, "Development", "dev", true, false),
				featureEnvironment(stgEnvID, "Staging", "stg", true, false),
			},
		},
		{
			name:    "environments where the flag does not exist are left out",
			orgRole: orgMember,
			roles: map[string]accountproto.AccountV2_Role_Environment{
				devEnvID:  roleEditor,
				prodEnvID: roleEditor,
				stgEnvID:  roleEditor,
			},
			req:         &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantQueried: []string{devEnvID, prodEnvID, stgEnvID},
			states: []*v2fs.FeatureEnvironmentState{
				{EnvironmentID: devEnvID, Enabled: true},
				{EnvironmentID: stgEnvID, Enabled: false, Archived: true},
			},
			want: []*featureproto.FeatureEnvironment{
				featureEnvironment(devEnvID, "Development", "dev", true, false),
				featureEnvironment(stgEnvID, "Staging", "stg", false, true),
			},
		},
		{
			name:        "organization admin sees every environment of the project",
			orgRole:     orgAdmin,
			roles:       map[string]accountproto.AccountV2_Role_Environment{},
			req:         &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantQueried: []string{devEnvID, prodEnvID, stgEnvID},
			states: []*v2fs.FeatureEnvironmentState{
				{EnvironmentID: devEnvID, Enabled: true},
				{EnvironmentID: prodEnvID, Enabled: true},
				{EnvironmentID: stgEnvID, Enabled: true},
			},
			want: []*featureproto.FeatureEnvironment{
				featureEnvironment(devEnvID, "Development", "dev", true, false),
				featureEnvironment(prodEnvID, "Production", "prod", true, false),
				featureEnvironment(stgEnvID, "Staging", "stg", true, false),
			},
		},
		{
			name:        "system admin sees every environment of the project",
			systemAdmin: true,
			req:         &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantQueried: []string{devEnvID, prodEnvID, stgEnvID},
			states: []*v2fs.FeatureEnvironmentState{
				{EnvironmentID: devEnvID, Enabled: true},
			},
			want: []*featureproto.FeatureEnvironment{
				featureEnvironment(devEnvID, "Development", "dev", true, false),
			},
		},
		{
			name:           "fails when the environments cannot be listed",
			orgRole:        orgMember,
			roles:          map[string]accountproto.AccountV2_Role_Environment{devEnvID: roleViewer},
			req:            &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			environmentErr: errEnvironment,
			wantErr:        errEnvironment,
		},
		{
			name:        "fails when the storage fails",
			orgRole:     orgMember,
			roles:       map[string]accountproto.AccountV2_Role_Environment{devEnvID: roleViewer},
			req:         &featureproto.ListFeatureEnvironmentsRequest{Id: featureID, EnvironmentId: devEnvID},
			wantQueried: []string{devEnvID},
			storageErr:  errStorage,
			wantErr:     api.NewGRPCStatus(errStorage).Err(),
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			defer mockController.Finish()

			ctx := createContextWithTokenRoleUnassigned()
			if tc.systemAdmin {
				ctx = createContextWithToken()
			}
			ctx = metadata.NewIncomingContext(ctx, metadata.MD{})

			service := createFeatureServiceNew(mockController)

			envRoles := make([]*accountproto.AccountV2_EnvironmentRole, 0, len(tc.roles))
			for envID, r := range tc.roles {
				envRoles = append(envRoles, &accountproto.AccountV2_EnvironmentRole{
					EnvironmentId: envID,
					Role:          r,
				})
			}
			accountClient := accountclientmock.NewMockClient(mockController)
			accountClient.EXPECT().
				GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any()).
				DoAndReturn(func(
					_ context.Context,
					req *accountproto.GetAccountV2ByEnvironmentIDRequest,
					_ ...grpc.CallOption,
				) (*accountproto.GetAccountV2ByEnvironmentIDResponse, error) {
					// The account is resolved in the organization that owns the
					// requested environment, so there is none for foreignEnvID.
					if req.Email != callerEmail || req.EnvironmentId == foreignEnvID {
						return nil, status.Error(codes.NotFound, "account not found")
					}
					return &accountproto.GetAccountV2ByEnvironmentIDResponse{
						Account: &accountproto.AccountV2{
							Email:            callerEmail,
							OrganizationId:   orgID,
							OrganizationRole: tc.orgRole,
							EnvironmentRoles: envRoles,
						},
					}, nil
				}).AnyTimes()
			service.accountClient = accountClient

			environmentClient := service.environmentClient.(*envclientmock.MockClient)
			featureStorage := service.featureStorage.(*mock.MockFeatureStorage)
			switch {
			case tc.environmentErr != nil:
				environmentClient.EXPECT().
					GetEnvironmentV2(gomock.Any(), gomock.Any()).
					Return(nil, tc.environmentErr)
			case tc.wantQueried != nil:
				environmentClient.EXPECT().
					GetEnvironmentV2(gomock.Any(), &envproto.GetEnvironmentV2Request{Id: tc.req.EnvironmentId}).
					Return(&envproto.GetEnvironmentV2Response{
						Environment: &envproto.EnvironmentV2{
							Id:             tc.req.EnvironmentId,
							ProjectId:      projectID,
							OrganizationId: orgID,
						},
					}, nil)
				environmentClient.EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					DoAndReturn(func(
						_ context.Context,
						req *envproto.ListEnvironmentsV2Request,
						_ ...grpc.CallOption,
					) (*envproto.ListEnvironmentsV2Response, error) {
						// Only the non-archived environments of the source
						// environment's project are listed.
						assert.Equal(t, projectID, req.ProjectId)
						assert.Equal(t, orgID, req.OrganizationId)
						require.NotNil(t, req.Archived)
						assert.False(t, req.Archived.Value)
						return &envproto.ListEnvironmentsV2Response{
							Environments: projectEnvironments(),
						}, nil
					})
			}
			if tc.wantQueried == nil {
				// A denied or failed request must not look the flag up.
				featureStorage.EXPECT().
					ListFeatureEnvironmentStates(gomock.Any(), gomock.Any(), gomock.Any()).
					Times(0)
			} else {
				featureStorage.EXPECT().
					ListFeatureEnvironmentStates(gomock.Any(), featureID, tc.wantQueried).
					Return(tc.states, tc.storageErr)
			}

			resp, err := service.ListFeatureEnvironments(ctx, tc.req)
			if tc.wantErr != nil {
				require.Error(t, err)
				assert.Equal(t, tc.wantErr.Error(), err.Error())
				assert.Nil(t, resp)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, resp.Environments)
		})
	}
}
