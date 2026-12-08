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
	"fmt"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

// Target returns the account of email in the organization of the request's
// scope, disabled or not, or nil when there is none.
func (a *Access) Target(ctx context.Context, email string) (*Account, error) {
	if len(a.Scopes) == 0 {
		return nil, ErrMissingScope
	}
	return a.accounts.target(ctx, email, a.Scopes[0])
}

// target loads the account of another user, nil when there is none.
func (c *accountCache) target(ctx context.Context, email string, scope ScopeID) (*Account, error) {
	if c.accountLoader == nil {
		return nil, ErrInternal
	}
	account, err := c.accountLoader.Account(ctx, email, scope)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, nil
		}
		return nil, ErrInternal
	}
	if account == nil {
		return nil, nil
	}
	return &Account{AccountV2: account}, nil
}

type noPrivilegeChange struct{}

// NoPrivilegeChange holds when an UpdateAccountV2 request leaves the
// organization role, the environment roles and the disabled state of the
// caller's own account as they are: with Self, a member updates its profile
// and nothing else. Environment roles left empty count as unchanged.
func NoPrivilegeChange() Condition {
	return noPrivilegeChange{}
}

func (noPrivilegeChange) Holds(ctx context.Context, access *Access) (bool, error) {
	req, ok := access.Request.(*accountproto.UpdateAccountV2Request)
	if !ok {
		return false, fmt.Errorf(
			"%w: NoPrivilegeChange does not apply to %s", ErrRule, access.Request.ProtoReflect().Descriptor().FullName(),
		)
	}
	if len(access.Scopes) == 0 {
		return false, ErrMissingScope
	}
	account, err := access.Account(ctx, access.Scopes[0])
	if err != nil {
		return false, err
	}
	if req.OrganizationRole != nil && req.OrganizationRole.Role != account.OrganizationRole {
		return false, nil
	}
	if req.Disabled != nil && req.Disabled.Value != account.Disabled {
		return false, nil
	}
	return len(req.EnvironmentRoles) == 0 || sameEnvironmentRoles(req.EnvironmentRoles, account.EnvironmentRoles), nil
}

func sameEnvironmentRoles(requested, existing []*accountproto.AccountV2_EnvironmentRole) bool {
	if len(requested) != len(existing) {
		return false
	}
	roles := make(map[string]accountproto.AccountV2_Role_Environment, len(existing))
	for _, r := range existing {
		roles[r.EnvironmentId] = r.Role
	}
	for _, r := range requested {
		if role, ok := roles[r.EnvironmentId]; !ok || role != r.Role {
			return false
		}
	}
	return true
}
