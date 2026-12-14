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
	"google.golang.org/protobuf/reflect/protoreflect"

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

type targetRoleGuard struct {
	field string
}

// TargetRoleNotAboveCaller rejects a request that acts on an account whose
// organization role is above the caller's own. The account is the one named
// by the email field of the request, in the organization of the request's
// scope; a request naming no account passes, and the handler answers NotFound.
func TargetRoleNotAboveCaller(field string) Guard {
	return targetRoleGuard{field: field}
}

func (g targetRoleGuard) Check(ctx context.Context, access *Access) error {
	values, repeated, err := stringField(access.Request, g.field)
	if err != nil {
		return err
	}
	if repeated {
		return fmt.Errorf("%w: %s is repeated", ErrRule, g.field)
	}
	target, err := access.Target(ctx, values[0])
	if err != nil || target == nil {
		return err
	}
	return access.manages(ctx, target.OrganizationRole)
}

type grantedRoleGuard struct {
	field string
}

// GrantedRoleNotAboveCaller rejects a request that assigns an organization
// role above the caller's own. The field is the role, or a message that
// wraps it in a role field; a request that leaves it unset passes.
func GrantedRoleNotAboveCaller(field string) Guard {
	return grantedRoleGuard{field: field}
}

func (g grantedRoleGuard) Check(ctx context.Context, access *Access) error {
	role, set, err := organizationRoleField(access.Request, g.field)
	if err != nil || !set {
		return err
	}
	return access.manages(ctx, role)
}

// manages rejects a role the caller may not assign or act on. Organization
// roles are ordered MEMBER < ADMIN < OWNER and a caller manages the roles up
// to its own; a system admin manages every role. A public API key acts as its
// maintainer but never touches OWNER, whatever the maintainer's role.
func (a *Access) manages(ctx context.Context, role accountproto.AccountV2_Role_Organization) error {
	if a.Caller.PublicAPI != nil && role == accountproto.AccountV2_Role_Organization_OWNER {
		return ErrPermissionDenied
	}
	if a.HasSystemAdminAccess {
		return nil
	}
	if len(a.Scopes) == 0 {
		return ErrMissingScope
	}
	caller, err := a.Account(ctx, a.Scopes[0])
	if err != nil {
		return err
	}
	if role > caller.OrganizationRole {
		return ErrPermissionDenied
	}
	return nil
}

var organizationRoleName = accountproto.AccountV2_Role_Organization(0).Descriptor().FullName()

// organizationRoleField reads the organization role of a request field: an
// enum, or a message whose role field is the enum. set is false when a
// message field is absent.
func organizationRoleField(
	req proto.Message,
	name string,
) (role accountproto.AccountV2_Role_Organization, set bool, err error) {
	m := req.ProtoReflect()
	wrapper := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	fd := wrapper
	if fd != nil && fd.Kind() == protoreflect.MessageKind && !fd.IsList() {
		fd = fd.Message().Fields().ByName("role")
	}
	if fd == nil || fd.Kind() != protoreflect.EnumKind || fd.IsList() || fd.Enum().FullName() != organizationRoleName {
		return 0, false, fmt.Errorf("%w: %s has no organization role field %q", ErrRule, m.Descriptor().FullName(), name)
	}
	if fd != wrapper {
		if !m.Has(wrapper) {
			return 0, false, nil
		}
		m = m.Get(wrapper).Message()
	}
	return accountproto.AccountV2_Role_Organization(m.Get(fd).Enum()), true, nil
}
