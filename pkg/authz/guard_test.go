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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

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

const (
	createAccount  = "/bucketeer.account.AccountService/CreateAccountV2"
	enableAccount  = "/bucketeer.account.AccountService/EnableAccountV2"
	disableAccount = "/bucketeer.account.AccountService/DisableAccountV2"
	deleteAccount  = "/bucketeer.account.AccountService/DeleteAccountV2"
)

const (
	member = accountproto.AccountV2_Role_Organization_MEMBER
	admin  = accountproto.AccountV2_Role_Organization_ADMIN
	owner  = accountproto.AccountV2_Role_Organization_OWNER
)

func createReq(role accountproto.AccountV2_Role_Organization) *accountproto.CreateAccountV2Request {
	return &accountproto.CreateAccountV2Request{
		OrganizationId:   "org-1",
		Email:            "new@example.com",
		OrganizationRole: role,
	}
}

func updateReq(email string, grant *accountproto.AccountV2_Role_Organization) *accountproto.UpdateAccountV2Request {
	req := &accountproto.UpdateAccountV2Request{OrganizationId: "org-1", Email: email}
	if grant != nil {
		req.OrganizationRole = &accountproto.UpdateAccountV2Request_OrganizationRoleValue{Role: *grant}
	}
	return req
}

func grant(role accountproto.AccountV2_Role_Organization) *accountproto.AccountV2_Role_Organization {
	return &role
}

// TestRoleGuards runs the account rows of WebRules: the target's role and the
// granted role must not be above the caller's.
func TestRoleGuards(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc        string
		caller      Caller
		systemAdmin bool
		method      string
		req         proto.Message
		expectedErr error
	}{
		{
			desc:   "admin creates a member",
			caller: user("admin@example.com"),
			method: createAccount,
			req:    createReq(member),
		},
		{
			desc:   "admin creates an admin",
			caller: user("admin@example.com"),
			method: createAccount,
			req:    createReq(admin),
		},
		{
			desc:        "admin cannot create an owner",
			caller:      user("admin@example.com"),
			method:      createAccount,
			req:         createReq(owner),
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "owner creates an owner",
			caller: user("owner@example.com"),
			method: createAccount,
			req:    createReq(owner),
		},
		{
			desc:   "API key of an owner creates an admin",
			caller: relayed("owner@example.com"),
			method: createAccount,
			req:    createReq(admin),
		},
		{
			desc:        "API key of an owner cannot create an owner",
			caller:      relayed("owner@example.com"),
			method:      createAccount,
			req:         createReq(owner),
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:        "system admin who is an organization admin creates an owner",
			caller:      user("admin@example.com"),
			systemAdmin: true,
			method:      createAccount,
			req:         createReq(owner),
		},
		{
			desc:   "service identity creates an owner",
			caller: service(),
			method: createAccount,
			req:    createReq(owner),
		},
		{
			desc:   "admin disables a member",
			caller: user("admin@example.com"),
			method: disableAccount,
			req:    &accountproto.DisableAccountV2Request{OrganizationId: "org-1", Email: "member@example.com"},
		},
		{
			desc:        "admin cannot disable an owner",
			caller:      user("admin@example.com"),
			method:      disableAccount,
			req:         &accountproto.DisableAccountV2Request{OrganizationId: "org-1", Email: "owner@example.com"},
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "owner disables an owner",
			caller: user("owner@example.com"),
			method: disableAccount,
			req:    &accountproto.DisableAccountV2Request{OrganizationId: "org-1", Email: "owner@example.com"},
		},
		{
			desc:        "API key of an owner cannot delete an owner",
			caller:      relayed("owner@example.com"),
			method:      deleteAccount,
			req:         &accountproto.DeleteAccountV2Request{OrganizationId: "org-1", Email: "owner@example.com"},
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "admin deletes an admin",
			caller: user("admin@example.com"),
			method: deleteAccount,
			req:    &accountproto.DeleteAccountV2Request{OrganizationId: "org-1", Email: "admin@example.com"},
		},
		{
			desc:   "admin acts on an account that does not exist",
			caller: user("admin@example.com"),
			method: deleteAccount,
			req:    &accountproto.DeleteAccountV2Request{OrganizationId: "org-1", Email: "nobody@example.com"},
		},
		{
			desc:   "admin enables a disabled admin",
			caller: user("admin@example.com"),
			method: enableAccount,
			req:    &accountproto.EnableAccountV2Request{OrganizationId: "org-1", Email: "disabled@example.com"},
		},
		{
			desc:        "admin cannot enable a disabled owner",
			caller:      user("admin@example.com"),
			method:      enableAccount,
			req:         &accountproto.EnableAccountV2Request{OrganizationId: "org-1", Email: "founder@example.com"},
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:        "admin cannot update an owner",
			caller:      user("admin@example.com"),
			method:      updateAccount,
			req:         updateReq("owner@example.com", nil),
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "admin promotes a member to admin",
			caller: user("admin@example.com"),
			method: updateAccount,
			req:    updateReq("member@example.com", grant(admin)),
		},
		{
			desc:        "admin cannot promote a member to owner",
			caller:      user("admin@example.com"),
			method:      updateAccount,
			req:         updateReq("member@example.com", grant(owner)),
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:        "admin cannot promote themselves to owner",
			caller:      user("admin@example.com"),
			method:      updateAccount,
			req:         updateReq("admin@example.com", grant(owner)),
			expectedErr: ErrPermissionDenied,
		},
		{
			desc:   "owner promotes a member to owner",
			caller: user("owner@example.com"),
			method: updateAccount,
			req:    updateReq("member@example.com", grant(owner)),
		},
		{
			desc:   "member updates their own account",
			caller: user("member@example.com"),
			method: updateAccount,
			req:    updateReq("member@example.com", nil),
		},
		{
			desc:   "member keeps their own role",
			caller: user("member@example.com"),
			method: updateAccount,
			req:    updateReq("member@example.com", grant(member)),
		},
		{
			desc:        "member cannot grant themselves admin",
			caller:      user("member@example.com"),
			method:      updateAccount,
			req:         updateReq("member@example.com", grant(admin)),
			expectedErr: ErrPermissionDenied,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			loader := &fakeAccounts{
				accounts:     testAccounts(),
				systemAdmins: map[string]bool{p.caller.Email: p.systemAdmin},
			}
			editor, err := New(WebRules, loader).Authorize(context.Background(), p.caller, p.method, p.req)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expectedErr == nil, editor != nil)
		})
	}
}

func TestRoleGuardsFailures(t *testing.T) {
	t.Parallel()
	rules := Rules{
		createAccount: Need(AccountManage, InOrg("organization_id")).Guard(GrantedRoleNotAboveCaller("email")),
		deleteAccount: Need(AccountManage, InOrg("organization_id")).Guard(TargetRoleNotAboveCaller("email")),
	}
	patterns := []struct {
		desc      string
		method    string
		req       proto.Message
		loaderErr error
	}{
		{
			desc:   "rule names a field that is not a role",
			method: createAccount,
			req:    createReq(member),
		},
		{
			desc:      "target lookup fails",
			method:    deleteAccount,
			req:       &accountproto.DeleteAccountV2Request{OrganizationId: "org-1", Email: "member@example.com"},
			loaderErr: status.Error(codes.Unavailable, "down"),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			loader := &fakeAccounts{accounts: testAccounts(), targetErr: p.loaderErr, caller: "admin@example.com"}
			editor, err := New(rules, loader).Authorize(context.Background(), user("admin@example.com"), p.method, p.req)
			require.Error(t, err)
			assert.Equal(t, codes.Internal, status.Code(err))
			assert.Nil(t, editor)
		})
	}
}

func TestOrganizationRoleField(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc         string
		req          proto.Message
		field        string
		expectedRole accountproto.AccountV2_Role_Organization
		expectedSet  bool
		expectedErr  error
	}{
		{
			desc:         "enum field",
			req:          createReq(admin),
			field:        "organization_role",
			expectedRole: admin,
			expectedSet:  true,
		},
		{
			desc:         "wrapped role",
			req:          updateReq("member@example.com", grant(owner)),
			field:        "organization_role",
			expectedRole: owner,
			expectedSet:  true,
		},
		{
			desc:  "wrapped role left unset",
			req:   updateReq("member@example.com", nil),
			field: "organization_role",
		},
		{
			desc:        "string field",
			req:         createReq(admin),
			field:       "email",
			expectedErr: ErrRule,
		},
		{
			desc:        "repeated message field",
			req:         createReq(admin),
			field:       "environment_roles",
			expectedErr: ErrRule,
		},
		{
			desc:        "message without a role",
			req:         updateReq("member@example.com", nil),
			field:       "name",
			expectedErr: ErrRule,
		},
		{
			desc:        "unknown field",
			req:         createReq(admin),
			field:       "role",
			expectedErr: ErrRule,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			role, set, err := organizationRoleField(p.req, p.field)
			assert.True(t, errors.Is(err, p.expectedErr), "got %v", err)
			assert.Equal(t, p.expectedRole, role)
			assert.Equal(t, p.expectedSet, set)
		})
	}
}
