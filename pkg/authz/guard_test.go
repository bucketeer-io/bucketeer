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
	createAccount = "/bucketeer.account.AccountService/CreateAccountV2"
	getAccount    = "/bucketeer.account.AccountService/GetAccountV2"
)

func environmentRoles(ids ...string) []*accountproto.AccountV2_EnvironmentRole {
	roles := make([]*accountproto.AccountV2_EnvironmentRole, 0, len(ids))
	for _, id := range ids {
		roles = append(roles, envRole(id, accountproto.AccountV2_Role_Environment_EDITOR))
	}
	return roles
}

func TestEnvironmentsInOrganization(t *testing.T) {
	t.Parallel()
	lookups := fakeLookups{environments: map[string][]string{"org-1": {"env-1", "env-2"}}}
	patterns := []struct {
		desc        string
		caller      Caller
		method      string
		req         proto.Message
		lookups     Lookups
		expectedErr error
	}{
		{
			desc:   "create with environments of the organization",
			caller: user("admin@example.com"),
			method: createAccount,
			req: &accountproto.CreateAccountV2Request{
				OrganizationId: "org-1", Email: "new@example.com", EnvironmentRoles: environmentRoles("env-1", "env-2"),
			},
			lookups: lookups,
		},
		{
			desc:    "create without environment roles",
			caller:  user("admin@example.com"),
			method:  createAccount,
			req:     &accountproto.CreateAccountV2Request{OrganizationId: "org-1", Email: "new@example.com"},
			lookups: fakeLookups{err: status.Error(codes.Unavailable, "not called")},
		},
		{
			desc:   "create with an environment of another organization",
			caller: user("admin@example.com"),
			method: createAccount,
			req: &accountproto.CreateAccountV2Request{
				OrganizationId: "org-1", Email: "new@example.com", EnvironmentRoles: environmentRoles("env-1", "env-9"),
			},
			lookups:     lookups,
			expectedErr: ErrEnvironmentOutsideOrganization,
		},
		{
			desc:   "update with an environment of another organization",
			caller: user("admin@example.com"),
			method: updateAccount,
			req: &accountproto.UpdateAccountV2Request{
				OrganizationId: "org-1", Email: "member@example.com", EnvironmentRoles: environmentRoles("env-9"),
			},
			lookups:     lookups,
			expectedErr: ErrEnvironmentOutsideOrganization,
		},
		{
			desc:   "self update keeps the check",
			caller: user("member@example.com"),
			method: updateAccount,
			req: &accountproto.UpdateAccountV2Request{
				OrganizationId: "org-1", Email: "member@example.com", EnvironmentRoles: environmentRoles("env-9"),
			},
			lookups:     lookups,
			expectedErr: ErrEnvironmentOutsideOrganization,
		},
		{
			desc:   "service keeps the check",
			caller: service(),
			method: createAccount,
			req: &accountproto.CreateAccountV2Request{
				OrganizationId: "org-1", Email: "new@example.com", EnvironmentRoles: environmentRoles("env-9"),
			},
			lookups:     lookups,
			expectedErr: ErrEnvironmentOutsideOrganization,
		},
		{
			desc:   "lookup fails",
			caller: user("admin@example.com"),
			method: createAccount,
			req: &accountproto.CreateAccountV2Request{
				OrganizationId: "org-1", Email: "new@example.com", EnvironmentRoles: environmentRoles("env-1"),
			},
			lookups:     fakeLookups{err: status.Error(codes.Unavailable, "environment service down")},
			expectedErr: ErrInternal,
		},
		{
			desc:   "no lookups",
			caller: user("admin@example.com"),
			method: createAccount,
			req: &accountproto.CreateAccountV2Request{
				OrganizationId: "org-1", Email: "new@example.com", EnvironmentRoles: environmentRoles("env-1"),
			},
			expectedErr: status.Error(codes.Internal, "authz: authz: invalid rule: EnvironmentsInOrganization needs Lookups"),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			opts := []Option{}
			if p.lookups != nil {
				opts = append(opts, WithLookups(p.lookups))
			}
			authorizer := New(WebRules, &fakeAccounts{accounts: testAccounts(), systemAdmins: map[string]bool{
				"root@example.com": true,
			}}, opts...)
			_, err := authorizer.Authorize(context.Background(), p.caller, p.method, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestEnvironmentIDs(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc        string
		req         proto.Message
		field       string
		expected    []string
		expectedErr string
	}{
		{
			desc:     "environment roles",
			req:      &accountproto.CreateAccountV2Request{EnvironmentRoles: environmentRoles("env-1", "env-2")},
			field:    "environment_roles",
			expected: []string{"env-1", "env-2"},
		},
		{
			desc:     "empty",
			req:      &accountproto.CreateAccountV2Request{},
			field:    "environment_roles",
			expected: []string{},
		},
		{
			desc:        "not a repeated message",
			req:         &accountproto.CreateAccountV2Request{},
			field:       "email",
			expectedErr: "authz: invalid rule: bucketeer.account.CreateAccountV2Request has no repeated message field \"email\"",
		},
		{
			desc:        "unknown field",
			req:         &accountproto.GetAccountV2Request{},
			field:       "unknown",
			expectedErr: "authz: invalid rule: bucketeer.account.GetAccountV2Request has no repeated message field \"unknown\"",
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			actual, err := environmentIDs(p.req, p.field)
			if p.expectedErr != "" {
				assert.EqualError(t, err, p.expectedErr)
				assert.True(t, errors.Is(err, ErrRule))
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}
