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

// ErrEnvironmentOutsideOrganization is returned for an environment role that
// names an environment of another organization.
var ErrEnvironmentOutsideOrganization = status.Error(
	codes.InvalidArgument, "authz: environment role refers to an environment outside the organization",
)

type environmentsInOrganization struct {
	field string
}

// EnvironmentsInOrganization rejects environment roles that name an
// environment outside the organization of the request's scope: such a role
// grants nothing, since environment access is resolved through the
// environment's own organization, but it would be stored and shown as if it
// did. Archived environments are accepted, so an existing role can be kept
// on update. The field is the repeated environment role; left empty, the
// request passes.
func EnvironmentsInOrganization(field string) Guard {
	return environmentsInOrganization{field: field}
}

func (g environmentsInOrganization) Check(ctx context.Context, access *Access) error {
	ids, err := environmentIDs(access.Request, g.field)
	if err != nil || len(ids) == 0 {
		return err
	}
	if len(access.Scopes) == 0 || access.Scopes[0].Kind != OrganizationScope {
		return fmt.Errorf("%w: EnvironmentsInOrganization needs an organization scope", ErrRule)
	}
	if access.lookups == nil {
		return fmt.Errorf("%w: EnvironmentsInOrganization needs Lookups", ErrRule)
	}
	environments, err := access.lookups.EnvironmentsOfOrganization(ctx, access.Scopes[0].ID)
	if err != nil {
		return ErrInternal
	}
	known := make(map[string]struct{}, len(environments))
	for _, id := range environments {
		known[id] = struct{}{}
	}
	for _, id := range ids {
		if _, ok := known[id]; !ok {
			return ErrEnvironmentOutsideOrganization
		}
	}
	return nil
}

// environmentIDs reads the environment_id of every element of a repeated
// message field.
func environmentIDs(req proto.Message, name string) ([]string, error) {
	m := req.ProtoReflect()
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	if fd == nil || fd.Kind() != protoreflect.MessageKind || !fd.IsList() {
		return nil, fmt.Errorf("%w: %s has no repeated message field %q", ErrRule, m.Descriptor().FullName(), name)
	}
	id := fd.Message().Fields().ByName("environment_id")
	if id == nil || id.Kind() != protoreflect.StringKind {
		return nil, fmt.Errorf("%w: %s has no environment_id", ErrRule, fd.Message().FullName())
	}
	list := m.Get(fd).List()
	ids := make([]string, 0, list.Len())
	for i := 0; i < list.Len(); i++ {
		ids = append(ids, list.Get(i).Message().Get(id).String())
	}
	return ids, nil
}
