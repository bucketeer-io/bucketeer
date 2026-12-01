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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

const (
	disableAccount = "/bucketeer.account.AccountService/DisableAccountV2"
	deleteAccount  = "/bucketeer.account.AccountService/DeleteAccountV2"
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

// ownerAccounts is an organization with two active owners, a disabled owner
// and an admin.
func ownerAccounts() map[string]*accountproto.AccountV2 {
	owner := accountproto.AccountV2_Role_Organization_OWNER
	return map[string]*accountproto.AccountV2{
		"owner@example.com":    {Email: "owner@example.com", OrganizationId: "org-1", OrganizationRole: owner},
		"co-owner@example.com": {Email: "co-owner@example.com", OrganizationId: "org-1", OrganizationRole: owner},
		"retired@example.com":  {Email: "retired@example.com", OrganizationId: "org-1", OrganizationRole: owner, Disabled: true},
		"admin@example.com": {
			Email: "admin@example.com", OrganizationId: "org-1",
			OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
		},
	}
}

func TestNotLastOwner(t *testing.T) {
	t.Parallel()
	owner := Caller{Email: "owner@example.com"}
	disable := func(email string) proto.Message {
		return &accountproto.DisableAccountV2Request{OrganizationId: "org-1", Email: email}
	}
	update := func(email string, role *accountproto.AccountV2_Role_Organization, disabled *bool) proto.Message {
		req := &accountproto.UpdateAccountV2Request{OrganizationId: "org-1", Email: email, Name: wrapperspb.String("Name")}
		if role != nil {
			req.OrganizationRole = &accountproto.UpdateAccountV2Request_OrganizationRoleValue{Role: *role}
		}
		if disabled != nil {
			req.Disabled = wrapperspb.Bool(*disabled)
		}
		return req
	}
	admin := accountproto.AccountV2_Role_Organization_ADMIN
	ownerRole := accountproto.AccountV2_Role_Organization_OWNER
	yes := true
	patterns := []struct {
		desc        string
		caller      Caller
		method      string
		req         proto.Message
		without     string
		countErr    error
		expectedErr error
	}{
		{
			desc: "disable an owner while another remains", caller: owner, method: disableAccount,
			req: disable("co-owner@example.com"),
		},
		{
			desc: "disable the last owner; a disabled owner does not count", caller: owner, method: disableAccount,
			req: disable("owner@example.com"), without: "co-owner@example.com", expectedErr: ErrLastOwner,
		},
		{
			desc: "delete the last owner", caller: owner, method: deleteAccount,
			req:     &accountproto.DeleteAccountV2Request{OrganizationId: "org-1", Email: "owner@example.com"},
			without: "co-owner@example.com", expectedErr: ErrLastOwner,
		},
		{
			desc: "demote the last owner", caller: owner, method: updateAccount,
			req: update("owner@example.com", &admin, nil), without: "co-owner@example.com", expectedErr: ErrLastOwner,
		},
		{
			desc: "disable the last owner through an update", caller: owner, method: updateAccount,
			req: update("owner@example.com", nil, &yes), without: "co-owner@example.com", expectedErr: ErrLastOwner,
		},
		{
			desc: "update the profile of the last owner", caller: owner, method: updateAccount,
			req: update("owner@example.com", nil, nil), without: "co-owner@example.com",
		},
		{
			desc: "keep the role of the last owner", caller: owner, method: updateAccount,
			req: update("owner@example.com", &ownerRole, nil), without: "co-owner@example.com",
		},
		{
			desc: "demote an admin", caller: owner, method: updateAccount,
			req: update("admin@example.com", &admin, nil), without: "co-owner@example.com",
		},
		{
			desc: "disable a disabled owner", caller: owner, method: disableAccount,
			req: disable("retired@example.com"), without: "co-owner@example.com",
		},
		{
			desc: "unknown target is left to the handler", caller: owner, method: disableAccount,
			req: disable("nobody@example.com"), without: "co-owner@example.com",
		},
		{
			desc: "a service is held to it too", caller: Caller{Service: LegacyService}, method: deleteAccount,
			req:     &accountproto.DeleteAccountV2Request{OrganizationId: "org-1", Email: "owner@example.com"},
			without: "co-owner@example.com", expectedErr: ErrLastOwner,
		},
		{
			desc: "count fails", caller: owner, method: disableAccount, req: disable("owner@example.com"),
			countErr: status.Error(codes.Unavailable, "down"), expectedErr: ErrInternal,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			accounts := ownerAccounts()
			delete(accounts, p.without)
			authorizer := New(WebRules, &fakeAccounts{accounts: accounts, countErr: p.countErr})
			_, err := authorizer.Authorize(context.Background(), p.caller, p.method, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestNotLastOwnerRule(t *testing.T) {
	t.Parallel()
	disable := &accountproto.DisableAccountV2Request{OrganizationId: "org-1", Email: "owner@example.com"}
	organization := []ScopeID{{Kind: OrganizationScope, ID: "org-1"}}
	patterns := []struct {
		desc        string
		req         proto.Message
		scopes      []ScopeID
		expectedErr error
	}{
		{desc: "no scope", req: disable, expectedErr: ErrMissingScope},
		{desc: "environment scope", req: disable, scopes: []ScopeID{{Kind: EnvironmentScope, ID: "env-1"}}, expectedErr: ErrRule},
		{desc: "another request", req: &accountproto.GetAccountV2Request{}, scopes: organization, expectedErr: ErrRule},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			access := &Access{
				Request:  p.req,
				Scopes:   p.scopes,
				accounts: &accountCache{accountLoader: &fakeAccounts{accounts: ownerAccounts()}},
			}
			err := NotLastOwner("email").Check(context.Background(), access)
			assert.ErrorIs(t, err, p.expectedErr)
		})
	}
}
