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

package authz

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accountstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	envdomain "github.com/bucketeer-io/bucketeer/v2/pkg/environment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	environmentstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
)

func TestAccountLoader(t *testing.T) {
	t.Parallel()
	account := &accountproto.AccountV2{Email: "viewer@example.com"}
	storageErr := errors.New("storage")
	patterns := []struct {
		desc         string
		scope        ScopeID
		setup        func(*accountstoragemock.MockAccountStorage)
		expected     *accountproto.AccountV2
		expectedCode codes.Code
		expectedErr  error
	}{
		{
			desc:  "organization scope loads by organization",
			scope: ScopeID{Kind: OrganizationScope, ID: "org-1"},
			setup: func(s *accountstoragemock.MockAccountStorage) {
				s.EXPECT().GetAccountV2(gomock.Any(), "viewer@example.com", "org-1").
					Return(&accdomain.AccountV2{AccountV2: account}, nil)
			},
			expected: account,
		},
		{
			desc:  "environment scope loads by environment",
			scope: ScopeID{Kind: EnvironmentScope, ID: "env-1"},
			setup: func(s *accountstoragemock.MockAccountStorage) {
				s.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), "viewer@example.com", "env-1").
					Return(&accdomain.AccountV2{AccountV2: account}, nil)
			},
			expected: account,
		},
		{
			desc:  "organization of environment loads by environment",
			scope: ScopeID{Kind: OrganizationOfEnvironmentScope, ID: "env-1"},
			setup: func(s *accountstoragemock.MockAccountStorage) {
				s.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), "viewer@example.com", "env-1").
					Return(&accdomain.AccountV2{AccountV2: account}, nil)
			},
			expected: account,
		},
		{
			desc:  "no account in the organization",
			scope: ScopeID{Kind: OrganizationScope, ID: "org-1"},
			setup: func(s *accountstoragemock.MockAccountStorage) {
				s.EXPECT().GetAccountV2(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, v2as.ErrAccountNotFound)
			},
			expectedCode: codes.NotFound,
		},
		{
			desc:  "no account in the environment",
			scope: ScopeID{Kind: EnvironmentScope, ID: "env-1"},
			setup: func(s *accountstoragemock.MockAccountStorage) {
				s.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, v2as.ErrAccountNotFound)
			},
			expectedCode: codes.NotFound,
		},
		{
			desc:  "storage error",
			scope: ScopeID{Kind: OrganizationScope, ID: "org-1"},
			setup: func(s *accountstoragemock.MockAccountStorage) {
				s.EXPECT().GetAccountV2(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, storageErr)
			},
			expectedCode: codes.Unknown,
			expectedErr:  storageErr,
		},
		{
			desc:         "unknown scope kind",
			scope:        ScopeID{Kind: ScopeKind(0), ID: "x"},
			setup:        func(*accountstoragemock.MockAccountStorage) {},
			expectedCode: codes.Internal,
			expectedErr:  status.Error(codes.Internal, "authz: no account lookup for the ScopeKind(0) scope"),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := accountstoragemock.NewMockAccountStorage(gomock.NewController(t))
			p.setup(storage)
			actual, err := NewAccountLoader(storage).Account(context.Background(), "viewer@example.com", p.scope)
			assert.Equal(t, p.expectedCode, status.Code(err))
			if p.expectedErr != nil {
				assert.Equal(t, p.expectedErr, err)
			}
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestAccountLoaderSystemAdmin(t *testing.T) {
	t.Parallel()
	withOrg := func(account *accountproto.AccountV2, org *environmentproto.Organization) *accdomain.AccountWithOrganization {
		return &accdomain.AccountWithOrganization{AccountV2: account, Organization: org}
	}
	admin := &accountproto.AccountV2{Email: "admin@example.com", OrganizationId: "org-admin"}
	admin2 := &accountproto.AccountV2{Email: "admin@example.com", OrganizationId: "org-admin-2"}
	member := &accountproto.AccountV2{Email: "admin@example.com", OrganizationId: "org-1"}
	adminOrg := &environmentproto.Organization{Id: "org-admin", SystemAdmin: true}
	adminOrg2 := &environmentproto.Organization{Id: "org-admin-2", SystemAdmin: true}
	org := &environmentproto.Organization{Id: "org-1"}
	storageErr := errors.New("storage")
	patterns := []struct {
		desc         string
		accounts     []*accdomain.AccountWithOrganization
		err          error
		expected     *accountproto.AccountV2
		expectedCode codes.Code
	}{
		{
			desc:     "the account of the system admin organization",
			accounts: []*accdomain.AccountWithOrganization{withOrg(member, org), withOrg(admin, adminOrg)},
			expected: admin,
		},
		{
			desc:     "the smallest organization ID of two system admin organizations",
			accounts: []*accdomain.AccountWithOrganization{withOrg(admin2, adminOrg2), withOrg(admin, adminOrg)},
			expected: admin,
		},
		{
			desc:         "no system admin organization",
			accounts:     []*accdomain.AccountWithOrganization{withOrg(member, org)},
			expectedCode: codes.NotFound,
		},
		{
			desc: "disabled system admin organization",
			accounts: []*accdomain.AccountWithOrganization{
				withOrg(admin, &environmentproto.Organization{Id: "org-admin", SystemAdmin: true, Disabled: true}),
			},
			expectedCode: codes.NotFound,
		},
		{
			desc: "archived system admin organization",
			accounts: []*accdomain.AccountWithOrganization{
				withOrg(admin, &environmentproto.Organization{Id: "org-admin", SystemAdmin: true, Archived: true}),
			},
			expectedCode: codes.NotFound,
		},
		{
			desc: "disabled account",
			accounts: []*accdomain.AccountWithOrganization{
				withOrg(&accountproto.AccountV2{Email: "admin@example.com", OrganizationId: "org-admin", Disabled: true}, adminOrg),
			},
			expectedCode: codes.NotFound,
		},
		{
			desc:         "no account",
			expectedCode: codes.NotFound,
		},
		{
			desc:         "storage error",
			err:          storageErr,
			expectedCode: codes.Unknown,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := accountstoragemock.NewMockAccountStorage(gomock.NewController(t))
			storage.EXPECT().GetAccountsWithOrganization(gomock.Any(), "admin@example.com").Return(p.accounts, p.err)
			actual, err := NewAccountLoader(storage).SystemAdmin(context.Background(), "admin@example.com")
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestLookups(t *testing.T) {
	t.Parallel()
	storageErr := errors.New("storage")
	patterns := []struct {
		desc         string
		project      *envdomain.Project
		err          error
		expected     string
		expectedCode codes.Code
	}{
		{
			desc:     "organization of the project",
			project:  &envdomain.Project{Project: &environmentproto.Project{Id: "proj-1", OrganizationId: "org-1"}},
			expected: "org-1",
		},
		{
			desc:         "unknown project",
			err:          v2es.ErrProjectNotFound,
			expectedCode: codes.NotFound,
		},
		{
			desc:         "storage error",
			err:          storageErr,
			expectedCode: codes.Unknown,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := environmentstoragemock.NewMockProjectStorage(gomock.NewController(t))
			storage.EXPECT().GetProject(gomock.Any(), "proj-1").Return(p.project, p.err)
			actual, err := NewLookups(storage, nil).OrganizationOfProject(context.Background(), "proj-1")
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestEnvironmentsOfOrganization(t *testing.T) {
	t.Parallel()
	unavailable := errors.New("environment storage down")
	page := func(from, to int) []*environmentproto.EnvironmentV2 {
		environments := make([]*environmentproto.EnvironmentV2, 0, to-from)
		for i := from; i < to; i++ {
			environments = append(environments, &environmentproto.EnvironmentV2{
				Id: "env-" + strconv.Itoa(i), Archived: i%2 == 0,
			})
		}
		return environments
	}
	params := func(cursor string) v2es.ListEnvironmentsV2Params {
		return v2es.ListEnvironmentsV2Params{
			OrganizationID: "org-1", PageSize: environmentPageSize, Cursor: cursor,
		}
	}
	patterns := []struct {
		desc        string
		setup       func(*environmentstoragemock.MockEnvironmentStorage)
		expected    int
		expectedErr error
	}{
		{
			desc: "one page, archived included",
			setup: func(s *environmentstoragemock.MockEnvironmentStorage) {
				s.EXPECT().ListEnvironmentsV2(gomock.Any(), params("")).Return(page(0, 3), 3, int64(3), nil)
			},
			expected: 3,
		},
		{
			desc: "no environments",
			setup: func(s *environmentstoragemock.MockEnvironmentStorage) {
				s.EXPECT().ListEnvironmentsV2(gomock.Any(), params("")).Return(page(0, 0), 0, int64(0), nil)
			},
		},
		{
			desc: "two pages",
			setup: func(s *environmentstoragemock.MockEnvironmentStorage) {
				s.EXPECT().ListEnvironmentsV2(gomock.Any(), params("")).
					Return(page(0, environmentPageSize), environmentPageSize, int64(environmentPageSize+1), nil)
				s.EXPECT().ListEnvironmentsV2(gomock.Any(), params("500")).
					Return(page(environmentPageSize, environmentPageSize+1), environmentPageSize+1,
						int64(environmentPageSize+1), nil)
			},
			expected: environmentPageSize + 1,
		},
		{
			desc: "environment storage fails",
			setup: func(s *environmentstoragemock.MockEnvironmentStorage) {
				s.EXPECT().ListEnvironmentsV2(gomock.Any(), gomock.Any()).Return(nil, 0, int64(0), unavailable)
			},
			expectedErr: unavailable,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			storage := environmentstoragemock.NewMockEnvironmentStorage(gomock.NewController(t))
			p.setup(storage)
			actual, err := NewLookups(nil, storage).EnvironmentsOfOrganization(context.Background(), "org-1")
			assert.Equal(t, p.expectedErr, err)
			assert.Len(t, actual, p.expected)
			for i, id := range actual {
				assert.Equal(t, "env-"+strconv.Itoa(i), id)
			}
		})
	}
}
