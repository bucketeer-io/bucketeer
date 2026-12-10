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

// ErrAccountNotFound is returned for an account the caller may not see, the
// same answer as for an account that does not exist.
var ErrAccountNotFound = status.Error(codes.NotFound, "authz: account not found")

type accountVisible struct {
	field string
}

// AccountVisible is the read policy for organization members: they see their
// own account, the organization's admins and owners, and any account holding
// a role in an environment they have access to. Admins, owners, system
// admins and services see every account. A read through an environment needs
// a role there. The field is the email of the account read; an invisible or
// unknown account answers NotFound, so the read does not reveal whether it
// exists.
func AccountVisible(field string) Guard {
	return accountVisible{field: field}
}

func (g accountVisible) Check(ctx context.Context, access *Access) error {
	if access.HasSystemAdminAccess {
		return nil
	}
	if len(access.Scopes) == 0 {
		return ErrMissingScope
	}
	scope := access.Scopes[0]
	caller, err := access.Account(ctx, scope)
	if err != nil {
		return err
	}
	if caller.OrganizationRole >= accountproto.AccountV2_Role_Organization_ADMIN {
		return nil
	}
	if scope.Kind != OrganizationScope && !hasEnvironmentAccess(caller, scope.ID) {
		return ErrAccountNotFound
	}
	values, _, err := stringField(access.Request, g.field)
	if err != nil {
		return err
	}
	if len(values) != 1 {
		return fmt.Errorf("%w: %s is not a single field", ErrRule, g.field)
	}
	target, err := access.Target(ctx, values[0])
	if err != nil {
		return err
	}
	if target == nil {
		return ErrAccountNotFound
	}
	// The stored emails are compared, so the token's spelling does not matter
	// on a case-insensitive store and case-distinct accounts stay apart on a
	// case-sensitive one.
	if target.Email == caller.Email || target.OrganizationRole >= accountproto.AccountV2_Role_Organization_ADMIN {
		return nil
	}
	for _, role := range target.EnvironmentRoles {
		// An UNASSIGNED entry grants the target nothing in the environment.
		if role.Role != accountproto.AccountV2_Role_Environment_UNASSIGNED &&
			hasEnvironmentAccess(caller, role.EnvironmentId) {
			return nil
		}
	}
	return ErrAccountNotFound
}

// hasEnvironmentAccess reports whether the account holds a role granting
// access to the environment. An UNASSIGNED entry grants none.
func hasEnvironmentAccess(account *Account, environmentID string) bool {
	for _, role := range account.EnvironmentRoles {
		if role.EnvironmentId == environmentID && role.Role != accountproto.AccountV2_Role_Environment_UNASSIGNED {
			return true
		}
	}
	return false
}
