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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

func TestTarget(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc        string
		email       string
		loaderErr   error
		expected    *Account
		expectedErr error
	}{
		{
			desc:     "member",
			email:    "editor@example.com",
			expected: &Account{AccountV2: testAccounts()["editor@example.com"]},
		},
		{
			desc:     "disabled member",
			email:    "disabled@example.com",
			expected: &Account{AccountV2: testAccounts()["disabled@example.com"]},
		},
		{
			desc:  "no account",
			email: "nobody@example.com",
		},
		{
			desc:        "lookup fails",
			email:       "editor@example.com",
			loaderErr:   status.Error(codes.Unavailable, "down"),
			expectedErr: ErrInternal,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			loader := &fakeAccounts{accounts: testAccounts(), err: p.loaderErr}
			access := &Access{
				Scopes:   []ScopeID{{Kind: OrganizationScope, ID: "org-1"}},
				accounts: &accountCache{accountLoader: loader},
			}
			account, err := access.Target(context.Background(), p.email)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, account)
		})
	}
}

func selfUpdate(role accountproto.AccountV2_Role_Organization) *accountproto.UpdateAccountV2Request {
	return &accountproto.UpdateAccountV2Request{
		OrganizationId:   "org-1",
		Email:            "editor@example.com",
		OrganizationRole: &accountproto.UpdateAccountV2Request_OrganizationRoleValue{Role: role},
	}
}

// TestNoPrivilegeChange runs the UpdateAccountV2 row of WebRules for a member
// without account:manage: only a self update that keeps the privilege fields
// passes.
func TestNoPrivilegeChange(t *testing.T) {
	t.Parallel()
	viewer := accountproto.AccountV2_Role_Environment_VIEWER
	editor := accountproto.AccountV2_Role_Environment_EDITOR
	patterns := []struct {
		desc        string
		caller      Caller
		req         *accountproto.UpdateAccountV2Request
		expectedErr error
	}{
		{
			desc:   "profile only",
			caller: user("editor@example.com"),
			req:    &accountproto.UpdateAccountV2Request{OrganizationId: "org-1", Email: "editor@example.com"},
		},
		{
			desc:   "same organization role",
			caller: user("editor@example.com"),
			req:    selfUpdate(accountproto.AccountV2_Role_Organization_MEMBER),
		},
		{
			desc:   "same environment roles in another order",
			caller: user("editor@example.com"),
			req: &accountproto.UpdateAccountV2Request{
				OrganizationId:   "org-1",
				Email:            "editor@example.com",
				EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{envRole("env-2", viewer), envRole("env-1", editor)},
			},
		},
		{
			desc:   "enabled as it is",
			caller: user("editor@example.com"),
			req: &accountproto.UpdateAccountV2Request{
				OrganizationId: "org-1",
				Email:          "editor@example.com",
				Disabled:       wrapperspb.Bool(false),
			},
		},
		{
			desc:        "organization role change",
			caller:      user("editor@example.com"),
			req:         selfUpdate(accountproto.AccountV2_Role_Organization_ADMIN),
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "environment role change",
			caller: user("editor@example.com"),
			req: &accountproto.UpdateAccountV2Request{
				OrganizationId:   "org-1",
				Email:            "editor@example.com",
				EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{envRole("env-1", editor), envRole("env-2", editor)},
			},
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "environment role dropped",
			caller: user("editor@example.com"),
			req: &accountproto.UpdateAccountV2Request{
				OrganizationId:   "org-1",
				Email:            "editor@example.com",
				EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{envRole("env-1", editor)},
			},
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "disabled",
			caller: user("editor@example.com"),
			req: &accountproto.UpdateAccountV2Request{
				OrganizationId: "org-1",
				Email:          "editor@example.com",
				Disabled:       wrapperspb.Bool(true),
			},
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:        "another member's profile",
			caller:      user("editor@example.com"),
			req:         &accountproto.UpdateAccountV2Request{OrganizationId: "org-1", Email: "member@example.com"},
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "admin changes a member's role without the condition",
			caller: user("admin@example.com"),
			req:    selfUpdate(accountproto.AccountV2_Role_Organization_ADMIN),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			loader := &fakeAccounts{accounts: testAccounts(), systemAdmins: map[string]bool{}}
			editor, err := New(WebRules, loader).Authorize(context.Background(), p.caller, updateAccount, p.req)
			assert.ErrorIs(t, err, p.expectedErr)
			assert.Equal(t, p.expectedErr == nil, editor != nil)
		})
	}
}

func TestNoPrivilegeChangeOnAnotherRequest(t *testing.T) {
	t.Parallel()
	const createAccount = "/bucketeer.account.AccountService/CreateAccountV2"
	rules := Rules{createAccount: Need(AccountManage, InOrg("organization_id")).Or(NoPrivilegeChange())}
	loader := &fakeAccounts{accounts: testAccounts(), systemAdmins: map[string]bool{}}
	req := &accountproto.CreateAccountV2Request{OrganizationId: "org-1", Email: "new@example.com"}
	editor, err := New(rules, loader).Authorize(context.Background(), user("member@example.com"), createAccount, req)
	require.Error(t, err)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.Nil(t, editor)
}
