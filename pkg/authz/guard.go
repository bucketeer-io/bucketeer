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
	"google.golang.org/protobuf/proto"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

// ErrLastOwner is returned for a request that would leave the organization
// without an active owner.
var ErrLastOwner = status.Error(codes.PermissionDenied, "authz: the organization needs an active owner")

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

type notLastOwner struct {
	field string
}

// NotLastOwner denies disabling, deleting or demoting the last active owner
// of the organization: the account named by the string field of the
// request, in the organization of the request's scope.
func NotLastOwner(field string) Guard {
	return notLastOwner{field: field}
}

func (g notLastOwner) Check(ctx context.Context, access *Access) error {
	removes, err := removesOwnership(access.Request)
	if err != nil || !removes {
		return err
	}
	if len(access.Scopes) == 0 {
		return ErrMissingScope
	}
	scope := access.Scopes[0]
	if scope.Kind != OrganizationScope {
		return fmt.Errorf("%w: NotLastOwner needs an organization scope, not %s", ErrRule, scope.Kind)
	}
	values, repeated, err := stringField(access.Request, g.field)
	if err != nil {
		return err
	}
	if repeated {
		return fmt.Errorf("%w: %s is a list", ErrRule, g.field)
	}
	target, err := access.Target(ctx, values[0])
	if err != nil {
		return err
	}
	if target == nil || target.Disabled || target.OrganizationRole != accountproto.AccountV2_Role_Organization_OWNER {
		return nil
	}
	owners, err := access.accounts.activeOwners(ctx, scope.ID)
	if err != nil {
		return err
	}
	if owners < 2 {
		return ErrLastOwner
	}
	return nil
}

// removesOwnership says whether the request takes the OWNER role, or the
// account itself, away from its target.
func removesOwnership(req proto.Message) (bool, error) {
	switch r := req.(type) {
	case *accountproto.UpdateAccountV2Request:
		demotes := r.OrganizationRole != nil && r.OrganizationRole.Role != accountproto.AccountV2_Role_Organization_OWNER
		return r.GetDisabled().GetValue() || demotes, nil
	case *accountproto.DisableAccountV2Request, *accountproto.DeleteAccountV2Request:
		return true, nil
	default:
		return false, fmt.Errorf(
			"%w: NotLastOwner does not apply to %s", ErrRule, req.ProtoReflect().Descriptor().FullName(),
		)
	}
}

// activeOwners counts the enabled OWNER accounts of the organization.
func (c *accountCache) activeOwners(ctx context.Context, organizationID string) (int, error) {
	if c.accountLoader == nil {
		return 0, ErrInternal
	}
	owners, err := c.accountLoader.CountActiveOwners(ctx, organizationID)
	if err != nil {
		return 0, ErrInternal
	}
	return owners, nil
}
