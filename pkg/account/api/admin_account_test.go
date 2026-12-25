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
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/metadata"

	"github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"

	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	ecmock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
)

func TestGetMeMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	lang := "ja"
	ctx := context.TODO()
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{lang},
	})
	org := environmentproto.Organization{Id: "org0"}

	patterns := []struct {
		desc        string
		ctx         context.Context
		setup       func(*AccountService)
		input       *accountproto.GetMeRequest
		expected    *accountproto.GetMeResponse
		expectedErr error
	}{
		{
			desc:        "errUnauthenticated",
			ctx:         context.Background(),
			setup:       nil,
			input:       &accountproto.GetMeRequest{},
			expected:    nil,
			expectedErr: statusUnauthenticated.Err(),
		},
		{
			desc:        "errInvalidEmail",
			ctx:         createContextWithInvalidEmailToken(t),
			setup:       nil,
			input:       &accountproto.GetMeRequest{},
			expected:    nil,
			expectedErr: statusInvalidEmail.Err(),
		},
		{
			desc: "errInternal",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListProjects(
					gomock.Any(),
					gomock.Any(),
				).Return(
					nil,
					pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal"),
				)
			},
			input:       &accountproto.GetMeRequest{},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal")).Err(),
		},
		{
			desc: "err: account is disabled",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListProjects(
					gomock.Any(),
					gomock.Any(),
				).Return(
					&environmentproto.ListProjectsResponse{
						Projects: getProjects(t),
						Cursor:   "",
					},
					nil,
				)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListEnvironmentsV2(
					gomock.Any(),
					gomock.Any(),
				).Return(
					&environmentproto.ListEnvironmentsV2Response{
						Environments: getEnvironments(t),
						Cursor:       "",
					},
					nil,
				)
				s.environmentClient.(*ecmock.MockClient).EXPECT().GetOrganization(
					gomock.Any(), gomock.Any(),
				).Return(
					&environmentproto.GetOrganizationResponse{
						Organization: &org,
					},
					nil,
				)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(&domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            "bucketeer@example.com",
						FirstName:        "test",
						LastName:         "test",
						Language:         "en",
						AvatarImageUrl:   "",
						OrganizationId:   "org0",
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
							{
								EnvironmentId: "ns0",
								Role:          accountproto.AccountV2_Role_Environment_EDITOR,
							},
						},
						Disabled: true,
					},
				}, nil)
			},
			input: &accountproto.GetMeRequest{
				OrganizationId: "org0",
			},
			expected:    nil,
			expectedErr: statusUnauthenticated.Err(),
		},
		{
			desc: "err: account not found",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListProjects(
					gomock.Any(),
					gomock.Any(),
				).Return(
					&environmentproto.ListProjectsResponse{
						Projects: getProjects(t),
						Cursor:   "",
					},
					nil,
				)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListEnvironmentsV2(
					gomock.Any(),
					gomock.Any(),
				).Return(
					&environmentproto.ListEnvironmentsV2Response{
						Environments: getEnvironments(t),
						Cursor:       "",
					},
					nil,
				)
				s.environmentClient.(*ecmock.MockClient).EXPECT().GetOrganization(
					gomock.Any(), gomock.Any(),
				).Return(
					&environmentproto.GetOrganizationResponse{
						Organization: &org,
					},
					nil,
				)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, v2as.ErrAccountNotFound)
			},
			input: &accountproto.GetMeRequest{
				OrganizationId: "org0",
			},
			expected:    nil,
			expectedErr: statusUnauthenticated.Err(),
		},
		{
			desc: "success",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListProjects(
					gomock.Any(),
					gomock.Any(),
				).Return(
					&environmentproto.ListProjectsResponse{
						Projects: getProjects(t),
						Cursor:   "",
					},
					nil,
				)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListEnvironmentsV2(
					gomock.Any(),
					gomock.Any(),
				).Return(
					&environmentproto.ListEnvironmentsV2Response{
						Environments: getEnvironments(t),
						Cursor:       "",
					},
					nil,
				)
				s.environmentClient.(*ecmock.MockClient).EXPECT().GetOrganization(
					gomock.Any(), gomock.Any(),
				).Return(
					&environmentproto.GetOrganizationResponse{
						Organization: &org,
					},
					nil,
				)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(&domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            "bucketeer@example.com",
						AvatarImageUrl:   "",
						OrganizationId:   "org0",
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
							{
								EnvironmentId: "ns0",
								Role:          accountproto.AccountV2_Role_Environment_EDITOR,
							},
						},
						Disabled:  false,
						CreatedAt: 0,
						UpdatedAt: 0,
						LastSeen:  456,
						SearchFilters: []*accountproto.SearchFilter{
							{
								Id: "search-filter-id",
							},
						},
						FirstName: "test",
						LastName:  "test",
						Language:  "en",
					},
				}, nil).Times(2)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().UpdateAccountV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			input: &accountproto.GetMeRequest{
				OrganizationId: "org0",
			},
			expected: &accountproto.GetMeResponse{
				Account: &accountproto.ConsoleAccount{
					Email:            "bucketeer@example.com",
					FirstName:        "test",
					LastName:         "test",
					Language:         "en",
					AvatarUrl:        "",
					Organization:     &org,
					OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
					EnvironmentRoles: []*accountproto.ConsoleAccount_EnvironmentRole{
						{
							Environment: &environmentproto.EnvironmentV2{
								Id:        "ns0",
								Name:      "ns0",
								ProjectId: "pj0",
							},
							Project: &environmentproto.Project{
								Id: "pj0",
							},
							Role: accountproto.AccountV2_Role_Environment_EDITOR,
						},
						{
							Environment: &environmentproto.EnvironmentV2{
								Id:        "ns1",
								Name:      "ns1",
								ProjectId: "pj0",
							},
							Project: &environmentproto.Project{
								Id: "pj0",
							},
							Role: accountproto.AccountV2_Role_Environment_EDITOR,
						},
					},
					SearchFilters: []*accountproto.SearchFilter{
						{
							Id: "search-filter-id",
						},
					},
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: system admin updates last seen for organization",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				envClient := s.environmentClient.(*ecmock.MockClient)
				accountStorage := s.accountStorage.(*accstoragemock.MockAccountStorage)
				email := "bucketeer@example.com"
				sysAdminOrgID := "sys-org"
				projects := getProjects(t)
				environments := getEnvironments(t)
				sysAdminAccount := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						Name:             "System Admin",
						AvatarImageUrl:   "avatar.png",
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						SearchFilters: []*accountproto.SearchFilter{
							{Id: "filter-id"},
						},
						FirstName: "System",
						LastName:  "Admin",
						Language:  "en",
						LastSeen:  123,
					},
				}
				orgAccount := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						OrganizationId:   org.Id,
						OrganizationRole: accountproto.AccountV2_Role_Organization_OWNER,
						LastSeen:         0,
						UpdatedAt:        0,
					},
				}
				sysAdminAccountForUpdate := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						LastSeen:         123,
						UpdatedAt:        123,
					},
				}

				gomock.InOrder(
					envClient.EXPECT().ListProjects(
						gomock.Any(),
						gomock.Any(),
					).Return(
						&environmentproto.ListProjectsResponse{
							Projects: projects,
							Cursor:   "",
						},
						nil,
					),
					envClient.EXPECT().ListEnvironmentsV2(
						gomock.Any(),
						gomock.Any(),
					).Return(
						&environmentproto.ListEnvironmentsV2Response{
							Environments: environments,
							Cursor:       "",
						},
						nil,
					),
					envClient.EXPECT().GetOrganization(
						gomock.Any(), gomock.Any(),
					).Return(
						&environmentproto.GetOrganizationResponse{
							Organization: &org,
						},
						nil,
					),
					accountStorage.EXPECT().GetAccountsWithOrganization(
						gomock.Any(), email,
					).Return(inSystemAdminOrg(sysAdminAccount, false, false), nil),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(orgAccount, nil),
					accountStorage.EXPECT().UpdateAccountV2(
						gomock.Any(), gomock.AssignableToTypeOf(&domain.AccountV2{}),
					).DoAndReturn(
						func(_ context.Context, acc *domain.AccountV2) error {
							assert.Equal(t, org.Id, acc.OrganizationId)
							assert.Greater(t, acc.LastSeen, orgAccount.LastSeen)
							assert.Greater(t, acc.UpdatedAt, orgAccount.UpdatedAt)
							return nil
						},
					),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, sysAdminOrgID,
					).Return(sysAdminAccountForUpdate, nil),
					accountStorage.EXPECT().UpdateAccountV2(
						gomock.Any(), gomock.AssignableToTypeOf(&domain.AccountV2{}),
					).DoAndReturn(
						func(_ context.Context, acc *domain.AccountV2) error {
							assert.Equal(t, sysAdminOrgID, acc.OrganizationId)
							assert.Greater(t, acc.LastSeen, sysAdminAccountForUpdate.LastSeen)
							assert.Greater(t, acc.UpdatedAt, sysAdminAccountForUpdate.UpdatedAt)
							return nil
						},
					),
					// membership check: system admin has an account in the requested org
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(orgAccount, nil),
				)
			},
			input: &accountproto.GetMeRequest{
				OrganizationId: "org0",
			},
			expected: &accountproto.GetMeResponse{
				Account: &accountproto.ConsoleAccount{
					Email:            "bucketeer@example.com",
					Name:             "System Admin",
					AvatarUrl:        "avatar.png",
					IsSystemAdmin:    true,
					Organization:     &org,
					OrganizationRole: accountproto.AccountV2_Role_Organization_OWNER,
					EnvironmentRoles: []*accountproto.ConsoleAccount_EnvironmentRole{
						{
							Environment: &environmentproto.EnvironmentV2{
								Id:        "ns0",
								Name:      "ns0",
								ProjectId: "pj0",
							},
							Project: &environmentproto.Project{
								Id: "pj0",
							},
							Role: accountproto.AccountV2_Role_Environment_EDITOR,
						},
						{
							Environment: &environmentproto.EnvironmentV2{
								Id:        "ns1",
								Name:      "ns1",
								ProjectId: "pj0",
							},
							Project: &environmentproto.Project{
								Id: "pj0",
							},
							Role: accountproto.AccountV2_Role_Environment_EDITOR,
						},
					},
					SearchFilters: []*accountproto.SearchFilter{
						{
							Id: "filter-id",
						},
					},
					FirstName: "System",
					LastName:  "Admin",
					Language:  "en",
					LastSeen:  123,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: system admin missing organization account",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				envClient := s.environmentClient.(*ecmock.MockClient)
				accountStorage := s.accountStorage.(*accstoragemock.MockAccountStorage)
				email := "bucketeer@example.com"
				sysAdminOrgID := "sys-org"
				projects := getProjects(t)
				environments := getEnvironments(t)
				sysAdminAccount := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						Name:             "System Admin",
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						SearchFilters: []*accountproto.SearchFilter{
							{Id: "filter-id"},
						},
						FirstName: "System",
						LastName:  "Admin",
						Language:  "en",
						LastSeen:  456,
					},
				}
				sysAdminAccountForUpdate := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						LastSeen:         456,
						UpdatedAt:        456,
					},
				}

				gomock.InOrder(
					envClient.EXPECT().ListProjects(
						gomock.Any(),
						gomock.Any(),
					).Return(
						&environmentproto.ListProjectsResponse{
							Projects: projects,
							Cursor:   "",
						},
						nil,
					),
					envClient.EXPECT().ListEnvironmentsV2(
						gomock.Any(),
						gomock.Any(),
					).Return(
						&environmentproto.ListEnvironmentsV2Response{
							Environments: environments,
							Cursor:       "",
						},
						nil,
					),
					envClient.EXPECT().GetOrganization(
						gomock.Any(), gomock.Any(),
					).Return(
						&environmentproto.GetOrganizationResponse{
							Organization: &org,
						},
						nil,
					),
					accountStorage.EXPECT().GetAccountsWithOrganization(
						gomock.Any(), email,
					).Return(inSystemAdminOrg(sysAdminAccount, false, false), nil),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(nil, v2as.ErrAccountNotFound),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, sysAdminOrgID,
					).Return(sysAdminAccountForUpdate, nil),
					accountStorage.EXPECT().UpdateAccountV2(
						gomock.Any(), gomock.AssignableToTypeOf(&domain.AccountV2{}),
					).DoAndReturn(
						func(_ context.Context, acc *domain.AccountV2) error {
							assert.Equal(t, sysAdminOrgID, acc.OrganizationId)
							assert.Greater(t, acc.LastSeen, sysAdminAccountForUpdate.LastSeen)
							assert.Greater(t, acc.UpdatedAt, sysAdminAccountForUpdate.UpdatedAt)
							return nil
						},
					),
					// membership check: system admin has no account in the requested org
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(nil, v2as.ErrAccountNotFound),
				)
			},
			input: &accountproto.GetMeRequest{
				OrganizationId: "org0",
			},
			expected: &accountproto.GetMeResponse{
				Account: &accountproto.ConsoleAccount{
					Email:         "bucketeer@example.com",
					Name:          "System Admin",
					IsSystemAdmin: true,
					Organization:  &org,
					// not a member: viewer-only access
					OrganizationRole: accountproto.AccountV2_Role_Organization_UNASSIGNED,
					EnvironmentRoles: []*accountproto.ConsoleAccount_EnvironmentRole{
						{
							Environment: &environmentproto.EnvironmentV2{
								Id:        "ns0",
								Name:      "ns0",
								ProjectId: "pj0",
							},
							Project: &environmentproto.Project{
								Id: "pj0",
							},
							Role: accountproto.AccountV2_Role_Environment_VIEWER,
						},
						{
							Environment: &environmentproto.EnvironmentV2{
								Id:        "ns1",
								Name:      "ns1",
								ProjectId: "pj0",
							},
							Project: &environmentproto.Project{
								Id: "pj0",
							},
							Role: accountproto.AccountV2_Role_Environment_VIEWER,
						},
					},
					SearchFilters: []*accountproto.SearchFilter{
						{
							Id: "filter-id",
						},
					},
					FirstName: "System",
					LastName:  "Admin",
					Language:  "en",
					LastSeen:  456,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "err: system admin org membership lookup fails with unexpected error",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				envClient := s.environmentClient.(*ecmock.MockClient)
				accountStorage := s.accountStorage.(*accstoragemock.MockAccountStorage)
				email := "bucketeer@example.com"
				sysAdminOrgID := "sys-org"
				projects := getProjects(t)
				environments := getEnvironments(t)
				sysAdminAccount := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						Name:             "System Admin",
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						LastSeen:         456,
					},
				}
				sysAdminAccountForUpdate := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						LastSeen:         456,
						UpdatedAt:        456,
					},
				}
				unexpectedErr := pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "db is down")
				gomock.InOrder(
					envClient.EXPECT().ListProjects(
						gomock.Any(),
						gomock.Any(),
					).Return(
						&environmentproto.ListProjectsResponse{
							Projects: projects,
							Cursor:   "",
						},
						nil,
					),
					envClient.EXPECT().ListEnvironmentsV2(
						gomock.Any(),
						gomock.Any(),
					).Return(
						&environmentproto.ListEnvironmentsV2Response{
							Environments: environments,
							Cursor:       "",
						},
						nil,
					),
					envClient.EXPECT().GetOrganization(
						gomock.Any(), gomock.Any(),
					).Return(
						&environmentproto.GetOrganizationResponse{
							Organization: &org,
						},
						nil,
					),
					accountStorage.EXPECT().GetAccountsWithOrganization(
						gomock.Any(), email,
					).Return(inSystemAdminOrg(sysAdminAccount, false, false), nil),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(nil, v2as.ErrAccountNotFound),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, sysAdminOrgID,
					).Return(sysAdminAccountForUpdate, nil),
					accountStorage.EXPECT().UpdateAccountV2(
						gomock.Any(), gomock.AssignableToTypeOf(&domain.AccountV2{}),
					).Return(nil),
					// membership check: unexpected storage error propagates to the client
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(nil, unexpectedErr),
				)
			},
			input: &accountproto.GetMeRequest{
				OrganizationId: "org0",
			},
			expected: nil,
			expectedErr: api.NewGRPCStatus(
				pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "db is down"),
			).Err(),
		},
		{
			// Regression: a system admin joined as a non-admin member with editor access
			// on ns0 only must still see ns1 (as viewer), since system admins always have
			// read access to every environment in the org.
			desc: "success: system admin non-admin member sees all envs with member role applied",
			ctx:  createContextWithDefaultToken(t, true),
			setup: func(s *AccountService) {
				envClient := s.environmentClient.(*ecmock.MockClient)
				accountStorage := s.accountStorage.(*accstoragemock.MockAccountStorage)
				email := "bucketeer@example.com"
				sysAdminOrgID := "sys-org"
				projects := getProjects(t)
				environments := getEnvironments(t)
				sysAdminAccount := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						Name:             "System Admin",
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						LastSeen:         456,
					},
				}
				sysAdminAccountForUpdate := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						OrganizationId:   sysAdminOrgID,
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
						LastSeen:         456,
						UpdatedAt:        456,
					},
				}
				memberOrgAccount := &domain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:            email,
						OrganizationId:   org.Id,
						OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
						EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
							{
								EnvironmentId: "ns0",
								Role:          accountproto.AccountV2_Role_Environment_EDITOR,
							},
						},
					},
				}
				gomock.InOrder(
					envClient.EXPECT().ListProjects(
						gomock.Any(), gomock.Any(),
					).Return(
						&environmentproto.ListProjectsResponse{Projects: projects, Cursor: ""},
						nil,
					),
					envClient.EXPECT().ListEnvironmentsV2(
						gomock.Any(), gomock.Any(),
					).Return(
						&environmentproto.ListEnvironmentsV2Response{Environments: environments, Cursor: ""},
						nil,
					),
					envClient.EXPECT().GetOrganization(
						gomock.Any(), gomock.Any(),
					).Return(
						&environmentproto.GetOrganizationResponse{Organization: &org},
						nil,
					),
					accountStorage.EXPECT().GetAccountsWithOrganization(
						gomock.Any(), email,
					).Return(inSystemAdminOrg(sysAdminAccount, false, false), nil),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(memberOrgAccount, nil),
					accountStorage.EXPECT().UpdateAccountV2(
						gomock.Any(), gomock.AssignableToTypeOf(&domain.AccountV2{}),
					).Return(nil),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, sysAdminOrgID,
					).Return(sysAdminAccountForUpdate, nil),
					accountStorage.EXPECT().UpdateAccountV2(
						gomock.Any(), gomock.AssignableToTypeOf(&domain.AccountV2{}),
					).Return(nil),
					accountStorage.EXPECT().GetAccountV2(
						gomock.Any(), email, org.Id,
					).Return(memberOrgAccount, nil),
				)
			},
			input: &accountproto.GetMeRequest{OrganizationId: "org0"},
			expected: &accountproto.GetMeResponse{
				Account: &accountproto.ConsoleAccount{
					Email:            "bucketeer@example.com",
					Name:             "System Admin",
					IsSystemAdmin:    true,
					Organization:     &org,
					OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
					EnvironmentRoles: []*accountproto.ConsoleAccount_EnvironmentRole{
						{
							Environment: &environmentproto.EnvironmentV2{
								Id: "ns0", Name: "ns0", ProjectId: "pj0",
							},
							Project: &environmentproto.Project{Id: "pj0"},
							Role:    accountproto.AccountV2_Role_Environment_EDITOR,
						},
						{
							Environment: &environmentproto.EnvironmentV2{
								Id: "ns1", Name: "ns1", ProjectId: "pj0",
							},
							Project: &environmentproto.Project{Id: "pj0"},
							Role:    accountproto.AccountV2_Role_Environment_VIEWER,
						},
					},
				},
			},
			expectedErr: nil,
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := createAccountService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			p.ctx = metadata.NewIncomingContext(p.ctx, metadata.MD{
				"accept-language": []string{lang},
			})
			actual, err := service.GetMe(p.ctx, p.input)
			assert.Equal(t, p.expectedErr, err, p.desc)
			if actual != nil {
				assert.Greater(t, actual.Account.LastSeen, int64(0), "LastSeen should be set")
				assert.Less(t, actual.Account.LastSeen, time.Now().Unix()+1, "LastSeen should not be in the future")

				actualAccount := actual.Account
				actualAccount.LastSeen = 0
				// TestGetMePermissions checks the permissions.
				actualAccount.OrganizationPermissions = nil
				for _, r := range actualAccount.EnvironmentRoles {
					r.Permissions = nil
				}
				expectedAccount := p.expected.Account
				expectedAccount.LastSeen = 0
				assert.Equal(t, expectedAccount, actualAccount, p.desc)
			}
		})
	}
}

// getMeLookups serves the lookups GetMe makes for org0: the projects and
// environments of getProjects / getEnvironments, the organization, the
// caller's accounts with their organizations (nil for none) and the caller's
// account in org0 (nil for none).
func getMeLookups(t *testing.T, s *AccountService, accounts []*domain.AccountWithOrganization, member *domain.AccountV2) {
	envClient := s.environmentClient.(*ecmock.MockClient)
	accountStorage := s.accountStorage.(*accstoragemock.MockAccountStorage)
	envClient.EXPECT().ListProjects(gomock.Any(), gomock.Any()).
		Return(&environmentproto.ListProjectsResponse{Projects: getProjects(t)}, nil).AnyTimes()
	envClient.EXPECT().ListEnvironmentsV2(gomock.Any(), gomock.Any()).
		Return(&environmentproto.ListEnvironmentsV2Response{Environments: getEnvironments(t)}, nil).AnyTimes()
	envClient.EXPECT().GetOrganization(gomock.Any(), gomock.Any()).
		Return(&environmentproto.GetOrganizationResponse{Organization: &environmentproto.Organization{Id: "org0"}}, nil).
		AnyTimes()
	accountStorage.EXPECT().GetAccountsWithOrganization(gomock.Any(), gomock.Any()).Return(accounts, nil).AnyTimes()
	for _, a := range accounts {
		accountStorage.EXPECT().GetAccountV2(gomock.Any(), gomock.Any(), a.OrganizationId).
			Return(&domain.AccountV2{AccountV2: a.AccountV2}, nil).AnyTimes()
	}
	if member == nil {
		accountStorage.EXPECT().GetAccountV2(gomock.Any(), gomock.Any(), "org0").
			Return(nil, v2as.ErrAccountNotFound).AnyTimes()
	} else {
		accountStorage.EXPECT().GetAccountV2(gomock.Any(), gomock.Any(), "org0").Return(member, nil).AnyTimes()
	}
	accountStorage.EXPECT().UpdateAccountV2(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
}

// inSystemAdminOrg lists account as the caller's only account, held in a
// system admin organization that is disabled or archived as given.
func inSystemAdminOrg(account *domain.AccountV2, disabled, archived bool) []*domain.AccountWithOrganization {
	return []*domain.AccountWithOrganization{{
		AccountV2: account.AccountV2,
		Organization: &environmentproto.Organization{
			Id: account.OrganizationId, SystemAdmin: true, Disabled: disabled, Archived: archived,
		},
	}}
}

func TestGetMePermissions(t *testing.T) {
	t.Parallel()
	email := "bucketeer@example.com"
	accountOf := func(orgID string, role accountproto.AccountV2_Role_Organization, envRoles ...*accountproto.AccountV2_EnvironmentRole) *domain.AccountV2 {
		return &domain.AccountV2{AccountV2: &accountproto.AccountV2{
			Email: email, OrganizationId: orgID, OrganizationRole: role, EnvironmentRoles: envRoles,
		}}
	}
	ns0Editor := &accountproto.AccountV2_EnvironmentRole{
		EnvironmentId: "ns0", Role: accountproto.AccountV2_Role_Environment_EDITOR,
	}
	patterns := []struct {
		desc          string
		systemAdmin   bool
		sysAdmin      []*domain.AccountWithOrganization
		member        *domain.AccountV2
		isSystemAdmin bool
		orgHolds      []string
		orgLacks      []string
		envHolds      map[string][]string
		envLacks      map[string][]string
		expectedEnvs  []string
	}{
		{
			desc:         "member with an editor role writes only there",
			member:       accountOf("org0", accountproto.AccountV2_Role_Organization_MEMBER, ns0Editor),
			orgHolds:     []string{"account:read"},
			orgLacks:     []string{"account:manage"},
			envHolds:     map[string][]string{"ns0": {"feature:read", "feature:write"}},
			expectedEnvs: []string{"ns0"},
		},
		{
			desc:         "admin manages the organization and writes every environment",
			member:       accountOf("org0", accountproto.AccountV2_Role_Organization_ADMIN),
			orgHolds:     []string{"account:read", "account:manage"},
			envHolds:     map[string][]string{"ns0": {"feature:write"}, "ns1": {"feature:write"}},
			expectedEnvs: []string{"ns0", "ns1"},
		},
		{
			desc:          "system admin without an account reads every environment",
			systemAdmin:   true,
			sysAdmin:      inSystemAdminOrg(accountOf("sys-org", accountproto.AccountV2_Role_Organization_ADMIN), false, false),
			isSystemAdmin: true,
			orgHolds:      []string{"account:read"},
			orgLacks:      []string{"account:manage"},
			envHolds:      map[string][]string{"ns0": {"feature:read"}, "ns1": {"feature:read"}},
			envLacks:      map[string][]string{"ns0": {"feature:write"}, "ns1": {"feature:write"}},
			expectedEnvs:  []string{"ns0", "ns1"},
		},
		{
			desc:          "system admin who is a member writes where the member role allows",
			systemAdmin:   true,
			sysAdmin:      inSystemAdminOrg(accountOf("sys-org", accountproto.AccountV2_Role_Organization_ADMIN), false, false),
			member:        accountOf("org0", accountproto.AccountV2_Role_Organization_MEMBER, ns0Editor),
			isSystemAdmin: true,
			orgHolds:      []string{"account:read"},
			orgLacks:      []string{"account:manage"},
			envHolds:      map[string][]string{"ns0": {"feature:write"}, "ns1": {"feature:read"}},
			envLacks:      map[string][]string{"ns1": {"feature:write"}},
			expectedEnvs:  []string{"ns0", "ns1"},
		},
		{
			desc:         "system admin of a disabled organization is only a member",
			systemAdmin:  true,
			sysAdmin:     inSystemAdminOrg(accountOf("sys-org", accountproto.AccountV2_Role_Organization_ADMIN), true, false),
			member:       accountOf("org0", accountproto.AccountV2_Role_Organization_MEMBER, ns0Editor),
			orgHolds:     []string{"account:read"},
			orgLacks:     []string{"account:manage"},
			envHolds:     map[string][]string{"ns0": {"feature:write"}},
			expectedEnvs: []string{"ns0"},
		},
		{
			desc:         "system admin of an archived organization is only a member",
			systemAdmin:  true,
			sysAdmin:     inSystemAdminOrg(accountOf("sys-org", accountproto.AccountV2_Role_Organization_ADMIN), false, true),
			member:       accountOf("org0", accountproto.AccountV2_Role_Organization_MEMBER, ns0Editor),
			orgHolds:     []string{"account:read"},
			orgLacks:     []string{"account:manage"},
			envHolds:     map[string][]string{"ns0": {"feature:write"}},
			expectedEnvs: []string{"ns0"},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			defer mockController.Finish()
			service := createAccountService(t, mockController, nil)
			getMeLookups(t, service, p.sysAdmin, p.member)
			ctx := metadata.NewIncomingContext(createContextWithDefaultToken(t, p.systemAdmin), metadata.MD{})

			resp, err := service.GetMe(ctx, &accountproto.GetMeRequest{OrganizationId: "org0"})
			require.NoError(t, err)
			assert.Equal(t, p.isSystemAdmin, resp.Account.IsSystemAdmin)
			for _, permission := range p.orgHolds {
				assert.Contains(t, resp.Account.OrganizationPermissions, permission)
			}
			for _, permission := range p.orgLacks {
				assert.NotContains(t, resp.Account.OrganizationPermissions, permission)
			}
			envs := make([]string, 0, len(resp.Account.EnvironmentRoles))
			for _, r := range resp.Account.EnvironmentRoles {
				envs = append(envs, r.Environment.Id)
				for _, permission := range p.envHolds[r.Environment.Id] {
					assert.Contains(t, r.Permissions, permission, r.Environment.Id)
				}
				for _, permission := range p.envLacks[r.Environment.Id] {
					assert.NotContains(t, r.Permissions, permission, r.Environment.Id)
				}
			}
			assert.ElementsMatch(t, p.expectedEnvs, envs)
		})
	}
}

func TestGetMyOrganizationsMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithDefaultToken(t, true)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*AccountService)
		input       *accountproto.GetMyOrganizationsRequest
		expected    *accountproto.GetMyOrganizationsResponse
		expectedErr error
	}{
		{
			desc: "errInternal: GetAccountsWithOrganization",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal"))
			},
			input:       &accountproto.GetMyOrganizationsRequest{},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal")).Err(),
		},
		{
			desc: "errInternal: GetOrganizations from environment service",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "org0",
							SystemAdmin: true,
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
				}, nil)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListOrganizations(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal"))
			},
			input:       &accountproto.GetMyOrganizationsRequest{},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{}, nil)
			},
			input:       &accountproto.GetMyOrganizationsRequest{},
			expected:    &accountproto.GetMyOrganizationsResponse{Organizations: []*environmentproto.Organization{}},
			expectedErr: nil,
		},
		{
			desc: "success: a disabled account in the system admin organization lists only the enabled ones",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "org0",
							SystemAdmin: true,
						},
						AccountV2: &accountproto.AccountV2{
							Email:    "bucketeer@example.com",
							Disabled: true,
						},
					},
					{
						Organization: &environmentproto.Organization{
							Id: "org1",
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
				}, nil)
			},
			input: &accountproto.GetMyOrganizationsRequest{},
			expected: &accountproto.GetMyOrganizationsResponse{Organizations: []*environmentproto.Organization{
				{
					Id: "org1",
				},
			}},
			expectedErr: nil,
		},
		{
			desc: "success: an enabled account in a disabled system admin organization lists only the enabled ones",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "org0",
							SystemAdmin: true,
							Disabled:    true,
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
					{
						Organization: &environmentproto.Organization{
							Id: "org1",
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
				}, nil)
			},
			input: &accountproto.GetMyOrganizationsRequest{},
			expected: &accountproto.GetMyOrganizationsResponse{Organizations: []*environmentproto.Organization{
				{
					Id: "org1",
				},
			}},
			expectedErr: nil,
		},
		{
			desc: "success: an enabled account in an archived system admin organization lists only the enabled ones",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "org0",
							SystemAdmin: true,
							Archived:    true,
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
					{
						Organization: &environmentproto.Organization{
							Id: "org1",
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
				}, nil)
			},
			input: &accountproto.GetMyOrganizationsRequest{},
			expected: &accountproto.GetMyOrganizationsResponse{Organizations: []*environmentproto.Organization{
				{
					Id: "org1",
				},
			}},
			expectedErr: nil,
		},
		{
			desc: "success: including system admin organization",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "org0",
							SystemAdmin: true,
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
				}, nil)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListOrganizations(
					gomock.Any(), gomock.Any(),
				).Return(&environmentproto.ListOrganizationsResponse{
					Organizations: []*environmentproto.Organization{
						{
							Id:          "org0",
							SystemAdmin: true,
						},
					},
				}, nil)
			},
			input: &accountproto.GetMyOrganizationsRequest{},
			expected: &accountproto.GetMyOrganizationsResponse{Organizations: []*environmentproto.Organization{
				{
					Id:          "org0",
					SystemAdmin: true,
				},
			}},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := createAccountService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			actual, err := service.GetMyOrganizations(ctx, p.input)
			assert.Equal(t, p.expectedErr, err, p.desc)
			assert.Equal(t, p.expected, actual, p.desc)
		})
	}
}

func TestGetMyOrganizationsByEmailMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithDefaultEditor(t, true)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*AccountService)
		input       *accountproto.GetMyOrganizationsByEmailRequest
		expected    *accountproto.GetMyOrganizationsResponse
		expectedErr error
	}{
		{
			desc:        "errBadRequest: Invalid email format",
			input:       &accountproto.GetMyOrganizationsByEmailRequest{Email: "bucketeer"},
			expected:    nil,
			expectedErr: statusInvalidEmail.Err(),
		},
		{
			desc: "errInternal: GetAccountsWithOrganization",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal"))
			},
			input:       &accountproto.GetMyOrganizationsByEmailRequest{Email: "bucketeer@example.com"},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal")).Err(),
		},
		{
			desc: "errInternal: GetOrganizations from environment service",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "org0",
							SystemAdmin: true,
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
				}, nil)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListOrganizations(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal"))
			},
			input:       &accountproto.GetMyOrganizationsByEmailRequest{Email: "bucketeer@example.com"},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{}, nil)
			},
			input:       &accountproto.GetMyOrganizationsByEmailRequest{Email: "bucketeer@example.com"},
			expected:    &accountproto.GetMyOrganizationsResponse{Organizations: []*environmentproto.Organization{}},
			expectedErr: nil,
		},
		{
			desc: "success: including system admin organization",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), gomock.Any(),
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "org0",
							SystemAdmin: true,
						},
						AccountV2: &accountproto.AccountV2{
							Email: "bucketeer@example.com",
						},
					},
				}, nil)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListOrganizations(
					gomock.Any(), gomock.Any(),
				).Return(&environmentproto.ListOrganizationsResponse{
					Organizations: []*environmentproto.Organization{
						{
							Id:          "org0",
							SystemAdmin: true,
						},
					},
				}, nil)
			},
			input: &accountproto.GetMyOrganizationsByEmailRequest{Email: "bucketeer@example.com"},
			expected: &accountproto.GetMyOrganizationsResponse{Organizations: []*environmentproto.Organization{
				{
					Id:          "org0",
					SystemAdmin: true,
				},
			}},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := createAccountService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			actual, err := service.GetMyOrganizationsByEmail(ctx, p.input)
			assert.Equal(t, p.expectedErr, err, p.desc)
			assert.Equal(t, p.expected, actual, p.desc)
		})
	}
}

func TestGetMyOrganizationsAdminRole(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithDefaultToken(t, true)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*AccountService)
		email       string
		expected    []*environmentproto.Organization
		expectedErr error
	}{
		{
			desc: "success: organization admin gets organization included",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "admin@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:       "org1",
							Name:     "Organization 1",
							Disabled: false,
							Archived: false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "admin@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
							Disabled:         false,
						},
					},
				}, nil)
			},
			email: "admin@example.com",
			expected: []*environmentproto.Organization{
				{
					Id:       "org1",
					Name:     "Organization 1",
					Disabled: false,
					Archived: false,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: member with environment roles gets organization included",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "member@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:       "org1",
							Name:     "Organization 1",
							Disabled: false,
							Archived: false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "member@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
							EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
								{
									EnvironmentId: "env1",
									Role:          accountproto.AccountV2_Role_Environment_EDITOR,
								},
							},
							Disabled: false,
						},
					},
				}, nil)
			},
			email: "member@example.com",
			expected: []*environmentproto.Organization{
				{
					Id:       "org1",
					Name:     "Organization 1",
					Disabled: false,
					Archived: false,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: member with unassigned roles gets organization included",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "member@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:       "org1",
							Name:     "Organization 1",
							Disabled: false,
							Archived: false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "member@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
							EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
								{
									EnvironmentId: "env1",
									Role:          accountproto.AccountV2_Role_Environment_UNASSIGNED,
								},
							},
							Disabled: false,
						},
					},
				}, nil)
			},
			email: "member@example.com",
			expected: []*environmentproto.Organization{
				{
					Id:       "org1",
					Name:     "Organization 1",
					Disabled: false,
					Archived: false,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "success: disabled admin account gets organization excluded",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "admin@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:       "org1",
							Name:     "Organization 1",
							Disabled: false,
							Archived: false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "admin@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
							Disabled:         true,
						},
					},
				}, nil)
			},
			email:       "admin@example.com",
			expected:    []*environmentproto.Organization{},
			expectedErr: nil,
		},
		{
			desc: "success: admin in disabled organization gets organization excluded",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "admin@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:       "org1",
							Name:     "Organization 1",
							Disabled: true,
							Archived: false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "admin@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
							Disabled:         false,
						},
					},
				}, nil)
			},
			email:       "admin@example.com",
			expected:    []*environmentproto.Organization{},
			expectedErr: nil,
		},
		{
			desc: "success: admin in archived organization gets organization excluded",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "admin@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:       "org1",
							Name:     "Organization 1",
							Disabled: false,
							Archived: true,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "admin@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
							Disabled:         false,
						},
					},
				}, nil)
			},
			email:       "admin@example.com",
			expected:    []*environmentproto.Organization{},
			expectedErr: nil,
		},
		{
			desc: "success: multiple organizations with mixed admin/member roles",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "user@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:       "org1",
							Name:     "Organization 1",
							Disabled: false,
							Archived: false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "user@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
							Disabled:         false,
						},
					},
					{
						Organization: &environmentproto.Organization{
							Id:       "org2",
							Name:     "Organization 2",
							Disabled: false,
							Archived: false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "user@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
							EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
								{
									EnvironmentId: "env1",
									Role:          accountproto.AccountV2_Role_Environment_VIEWER,
								},
							},
							Disabled: false,
						},
					},
				}, nil)
			},
			email: "user@example.com",
			expected: []*environmentproto.Organization{
				{
					Id:       "org1",
					Name:     "Organization 1",
					Disabled: false,
					Archived: false,
				},
				{
					Id:       "org2",
					Name:     "Organization 2",
					Disabled: false,
					Archived: false,
				},
			},
			expectedErr: nil,
		},
		{
			desc: "error: GetAccountsWithOrganization fails",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "user@example.com",
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal"))
			},
			email:       "user@example.com",
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AccountPackageName, "internal")).Err(),
		},
		{
			desc: "success: system admin gets all organizations",
			setup: func(s *AccountService) {
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountsWithOrganization(
					gomock.Any(), "sysadmin@example.com",
				).Return([]*domain.AccountWithOrganization{
					{
						Organization: &environmentproto.Organization{
							Id:          "system-org",
							Name:        "System Admin Org",
							SystemAdmin: true,
							Disabled:    false,
							Archived:    false,
						},
						AccountV2: &accountproto.AccountV2{
							Email:            "sysadmin@example.com",
							OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
							Disabled:         false,
						},
					},
				}, nil)
				s.environmentClient.(*ecmock.MockClient).EXPECT().ListOrganizations(
					gomock.Any(), gomock.Any(),
				).Return(&environmentproto.ListOrganizationsResponse{
					Organizations: []*environmentproto.Organization{
						{
							Id:          "system-org",
							Name:        "System Admin Org",
							SystemAdmin: true,
							Disabled:    false,
							Archived:    false,
						},
						{
							Id:       "regular-org",
							Name:     "Regular Org",
							Disabled: false,
							Archived: false,
						},
					},
				}, nil)
			},
			email: "sysadmin@example.com",
			expected: []*environmentproto.Organization{
				{
					Id:          "system-org",
					Name:        "System Admin Org",
					SystemAdmin: true,
					Disabled:    false,
					Archived:    false,
				},
				{
					Id:       "regular-org",
					Name:     "Regular Org",
					Disabled: false,
					Archived: false,
				},
			},
			expectedErr: nil,
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := createAccountService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			actual, err := service.getMyOrganizations(ctx, p.email)
			assert.Equal(t, p.expectedErr, err, p.desc)
			assert.Equal(t, p.expected, actual, p.desc)
		})
	}
}

func getProjects(t *testing.T) []*environmentproto.Project {
	t.Helper()
	return []*environmentproto.Project{
		{Id: "pj0"},
	}
}

func getEnvironments(t *testing.T) []*environmentproto.EnvironmentV2 {
	t.Helper()
	return []*environmentproto.EnvironmentV2{
		{Id: "ns0", Name: "ns0", ProjectId: "pj0"},
		{Id: "ns1", Name: "ns1", ProjectId: "pj0"},
	}
}
