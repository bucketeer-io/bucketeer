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

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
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
	getAccount      = "/bucketeer.account.AccountService/GetAccountV2"
	getAccountByEnv = "/bucketeer.account.AccountService/GetAccountV2ByEnvironmentID"
	// A distinct account whose email differs from the member's only by case,
	// as a case-sensitive store allows.
	caseTwin = "MEMBER@example.com"
)

// visibleAccounts is an organization where the member only has a role in
// env-a, the peer has roles in env-a and env-b, the other account only in
// env-b, and the unassigned account holds an UNASSIGNED entry in env-a.
func visibleAccounts() map[string]*accountproto.AccountV2 {
	editor := accountproto.AccountV2_Role_Environment_EDITOR
	viewer := accountproto.AccountV2_Role_Environment_VIEWER
	unassigned := accountproto.AccountV2_Role_Environment_UNASSIGNED
	member := accountproto.AccountV2_Role_Organization_MEMBER
	account := func(email string, roles ...*accountproto.AccountV2_EnvironmentRole) *accountproto.AccountV2 {
		return &accountproto.AccountV2{
			Email: email, OrganizationId: "org-1", OrganizationRole: member, EnvironmentRoles: roles,
		}
	}
	accounts := map[string]*accountproto.AccountV2{
		"member@example.com":     account("member@example.com", envRole("env-a", viewer)),
		"peer@example.com":       account("peer@example.com", envRole("env-a", editor), envRole("env-b", editor)),
		"other@example.com":      account("other@example.com", envRole("env-b", editor)),
		"unassigned@example.com": account("unassigned@example.com", envRole("env-a", unassigned), envRole("env-b", editor)),
		caseTwin:                 account(caseTwin, envRole("env-b", editor)),
		"admin@example.com":      account("admin@example.com"),
		"root@example.com":       {Email: "root@example.com", OrganizationId: "org-admin"},
	}
	accounts["admin@example.com"].OrganizationRole = accountproto.AccountV2_Role_Organization_ADMIN
	return accounts
}

func TestAccountVisible(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc        string
		caller      Caller
		method      string
		req         proto.Message
		ignoreCase  bool
		expectedErr error
	}{
		{
			desc: "member reads own account", caller: user("member@example.com"), method: getAccount,
			req: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "member@example.com"},
		},
		{
			desc: "member reads an organization admin", caller: user("member@example.com"), method: getAccount,
			req: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "admin@example.com"},
		},
		{
			desc: "member reads a peer of a shared environment regardless of role", caller: user("member@example.com"),
			method: getAccount,
			req:    &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "peer@example.com"},
		},
		{
			desc: "member cannot read an account of another environment", caller: user("member@example.com"),
			method:      getAccount,
			req:         &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "other@example.com"},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc:   "member cannot read an account whose only entry in the shared environment is unassigned",
			caller: user("member@example.com"), method: getAccount,
			req:         &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "unassigned@example.com"},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc: "member's unassigned entry grants no visibility", caller: user("unassigned@example.com"),
			method:      getAccount,
			req:         &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "member@example.com"},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc: "member reads an unknown account", caller: user("member@example.com"), method: getAccount,
			req:         &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "unknown@example.com"},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc: "member cannot read a case-distinct account of another environment", caller: user("member@example.com"),
			method:      getAccount,
			req:         &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: caseTwin},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc:   "member reads own account spelled differently on a case-insensitive store",
			caller: user("Member@Example.com"), method: getAccount, ignoreCase: true,
			req: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "member@example.com"},
		},
		{
			desc: "admin reads an account of any environment", caller: user("admin@example.com"), method: getAccount,
			req: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "other@example.com"},
		},
		{
			desc: "system admin reads any account", caller: root(), method: getAccount,
			req: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "other@example.com"},
		},
		{
			desc: "service reads any account", caller: service(), method: getAccount,
			req: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "other@example.com"},
		},
		{
			desc: "member reads a peer through a shared environment", caller: user("member@example.com"),
			method: getAccountByEnv,
			req:    &accountproto.GetAccountV2ByEnvironmentIDRequest{EnvironmentId: "env-a", Email: "peer@example.com"},
		},
		{
			desc: "member reads an organization admin through own environment", caller: user("member@example.com"),
			method: getAccountByEnv,
			req:    &accountproto.GetAccountV2ByEnvironmentIDRequest{EnvironmentId: "env-a", Email: "admin@example.com"},
		},
		{
			desc:   "member cannot read an account of another environment through own environment",
			caller: user("member@example.com"), method: getAccountByEnv,
			req:         &accountproto.GetAccountV2ByEnvironmentIDRequest{EnvironmentId: "env-a", Email: "other@example.com"},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc: "member cannot look up through an environment without a role", caller: user("member@example.com"),
			method:      getAccountByEnv,
			req:         &accountproto.GetAccountV2ByEnvironmentIDRequest{EnvironmentId: "env-b", Email: "peer@example.com"},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc:   "member cannot look up own account through an environment without a role",
			caller: user("member@example.com"), method: getAccountByEnv,
			req:         &accountproto.GetAccountV2ByEnvironmentIDRequest{EnvironmentId: "env-b", Email: "member@example.com"},
			expectedErr: ErrAccountNotFound,
		},
		{
			desc: "admin reads through any environment", caller: user("admin@example.com"), method: getAccountByEnv,
			req: &accountproto.GetAccountV2ByEnvironmentIDRequest{EnvironmentId: "env-b", Email: "other@example.com"},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			accounts := visibleAccounts()
			if p.ignoreCase {
				// A case-insensitive store cannot hold both spellings.
				delete(accounts, caseTwin)
			}
			loader := &fakeAccounts{
				accounts: accounts, systemAdmins: map[string]bool{"root@example.com": true}, ignoreCase: p.ignoreCase,
			}
			_, err := New(WebRules, loader).Authorize(context.Background(), p.caller, p.method, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

// failingTarget serves the caller from the wrapped loader and fails every
// other lookup.
type failingTarget struct {
	AccountLoader
	caller string
	err    error
}

func (f failingTarget) Account(ctx context.Context, email string, scope ScopeID) (*accountproto.AccountV2, error) {
	if email != f.caller {
		return nil, f.err
	}
	return f.AccountLoader.Account(ctx, email, scope)
}

func TestAccountVisibleFailures(t *testing.T) {
	t.Parallel()
	unavailable := status.Error(codes.Unavailable, "account service down")
	patterns := []struct {
		desc        string
		loader      AccountLoader
		access      *Access
		expectedErr error
	}{
		{
			desc:        "no scope",
			loader:      &fakeAccounts{accounts: visibleAccounts()},
			access:      &Access{Caller: user("member@example.com")},
			expectedErr: ErrMissingScope,
		},
		{
			desc: "target lookup fails",
			loader: failingTarget{
				AccountLoader: &fakeAccounts{accounts: visibleAccounts()}, caller: "member@example.com", err: unavailable,
			},
			access: &Access{
				Caller:  user("member@example.com"),
				Request: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "peer@example.com"},
				Scopes:  []ScopeID{{Kind: OrganizationScope, ID: "org-1"}},
			},
			expectedErr: ErrInternal,
		},
		{
			desc:   "field is not a string",
			loader: &fakeAccounts{accounts: visibleAccounts()},
			access: &Access{
				Caller:  user("member@example.com"),
				Request: &accountproto.GetAccountV2Request{OrganizationId: "org-1", Email: "peer@example.com"},
				Scopes:  []ScopeID{{Kind: OrganizationScope, ID: "org-1"}},
			},
			expectedErr: ErrRule,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			p.access.accounts = &accountCache{accountLoader: p.loader}
			field := "email"
			if errors.Is(p.expectedErr, ErrRule) {
				field = "unknown"
			}
			err := AccountVisible(field).Check(context.Background(), p.access)
			if errors.Is(p.expectedErr, ErrRule) {
				assert.ErrorIs(t, err, ErrRule)
				return
			}
			assert.Equal(t, p.expectedErr, err)
		})
	}
}
