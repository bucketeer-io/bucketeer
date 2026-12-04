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

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

var (
	ErrUnauthenticated  = status.Error(codes.Unauthenticated, "authz: unauthenticated")
	ErrPermissionDenied = status.Error(codes.PermissionDenied, "authz: permission denied")
	ErrMissingScope     = status.Error(codes.InvalidArgument, "authz: request has no environment or organization")
	ErrInternal         = status.Error(codes.Internal, "authz: internal")
	// ErrNoRule is returned for a method Table 2 has no row for.
	ErrNoRule = status.Error(codes.PermissionDenied, "authz: no rule for method")
	// ErrKeyScope is returned for a request that reaches outside the environment
	// or organization its API key was issued for.
	ErrKeyScope = status.Error(codes.PermissionDenied, "authz: outside the scope of the API key")
	// ErrRule marks a rule that cannot be applied to its request, such as a
	// scope field the request does not have.
	ErrRule = errors.New("authz: invalid rule")
)

// denial is ErrPermissionDenied with the permission the caller lacked and the
// scope it was checked in, for the logs; the client sees ErrPermissionDenied.
type denial struct {
	permission Permission
	scope      ScopeID
}

func (d *denial) Error() string              { return ErrPermissionDenied.Error() }
func (d *denial) GRPCStatus() *status.Status { return status.Convert(ErrPermissionDenied) }
func (d *denial) Is(target error) bool       { return target == ErrPermissionDenied }

// internalError is ErrInternal with its cause, for the logs; the client sees ErrInternal.
type internalError struct {
	cause error
}

func (e *internalError) Error() string              { return ErrInternal.Error() + ": " + e.cause.Error() }
func (e *internalError) GRPCStatus() *status.Status { return status.Convert(ErrInternal) }
func (e *internalError) Is(target error) bool       { return target == ErrInternal }
func (e *internalError) Unwrap() error              { return e.cause }

// Rules is Table 2: the requirement of every RPC, keyed by full method name
// ("/bucketeer.feature.FeatureService/UpdateFeature").
type Rules map[string]Requirement

// Account is the caller's account in one organization, as the authorizer
// loaded it.
type Account struct {
	*accountproto.AccountV2
}

// AccountLoader fetches the caller's accounts. Both methods return a
// NotFound status when the caller has no such account.
type AccountLoader interface {
	// Account is the caller's account in the organization that owns scope.
	Account(ctx context.Context, email string, scope ScopeID) (*accountproto.AccountV2, error)
	// SystemAdmin is the caller's account in a system admin organization.
	SystemAdmin(ctx context.Context, email string) (*accountproto.AccountV2, error)
}

// Authorizer applies Table 1 and Table 2 to a request.
type Authorizer struct {
	rules    Rules
	accounts AccountLoader
	lookups  Lookups
}

type Option func(*Authorizer)

// WithLookups provides the lookups that scopes such as InOrgOfProject need.
func WithLookups(lookups Lookups) Option {
	return func(a *Authorizer) {
		a.lookups = lookups
	}
}

func New(rules Rules, accounts AccountLoader, opts ...Option) *Authorizer {
	a := &Authorizer{rules: rules, accounts: accounts}
	for _, o := range opts {
		o(a)
	}
	return a
}

// Rule returns the requirement of method.
func (a *Authorizer) Rule(method string) (Requirement, bool) {
	r, ok := a.rules[method]
	return r, ok
}

// Authorize decides whether caller may invoke method with req and returns
// the editor the handler acts as. The editor is nil for a public method.
// The error is a gRPC status: Unauthenticated for an anonymous caller or a
// non-member, PermissionDenied for an insufficient role, or the error a
// guard returned.
func (a *Authorizer) Authorize(
	ctx context.Context,
	caller Caller,
	method string,
	req proto.Message,
) (*eventproto.Editor, error) {
	rule, ok := a.rules[method]
	if !ok {
		return nil, ErrNoRule
	}
	if rule.err != nil {
		return nil, statusOf(rule.err)
	}
	if rule.kind == requirePublic {
		return nil, nil
	}
	if rule.kind == requireAPIKey {
		return authorizeKey(caller, rule)
	}
	if caller.Email == "" && caller.Service == "" {
		return nil, ErrUnauthenticated
	}
	if caller.PublicAPI != nil {
		if err := admitRelayed(caller, rule); err != nil {
			return nil, err
		}
	}
	hasFullAccess := caller.HasFullAccess()
	access := &Access{
		Method:               method,
		Request:              req,
		Caller:               caller,
		HasSystemAdminAccess: hasFullAccess,
		accounts:             &accountCache{accountLoader: a.accounts},
	}
	var admin *Account
	if !hasFullAccess && caller.PublicAPI == nil {
		var err error
		if admin, err = access.accounts.systemAdmin(ctx, caller.Email); err != nil {
			return nil, err
		}
		access.HasSystemAdminAccess = admin != nil
	}
	switch rule.kind {
	case requireAuthenticated:
		return editorOf(access, admin, nil), nil
	case requireSystemAdmin:
		if caller.Key != nil {
			return a.authorizeKeyScope(ctx, access, rule.keyScope)
		}
		if !access.HasSystemAdminAccess {
			return nil, ErrPermissionDenied
		}
		return editorOf(access, admin, nil), nil
	}
	// A service identity skips the permission checks, but not the guards:
	// owner protection and the like apply whoever calls.
	if hasFullAccess && len(rule.guards) == 0 {
		return editorOf(access, nil, nil), nil
	}
	// The editor carries the account of the last scope checked: the target
	// of a clone, as the handlers choose today.
	var target *Account
	for _, n := range rule.needs {
		scopes, err := n.scope.Resolve(ctx, req, a.lookups)
		if err != nil {
			return nil, statusOf(err)
		}
		access.Scopes = append(access.Scopes, scopes...)
		if hasFullAccess {
			continue
		}
		for _, scope := range scopes {
			acc, err := a.check(ctx, access, n, scope)
			if err != nil {
				return nil, err
			}
			if caller.Key != nil && !caller.Key.covers(scope, acc) {
				return nil, ErrKeyScope
			}
			if acc != nil {
				target = acc
			}
		}
	}
	if len(access.Scopes) == 0 {
		return nil, ErrMissingScope
	}
	for _, g := range rule.guards {
		if err := g.Check(ctx, access); err != nil {
			return nil, statusOf(err)
		}
	}
	return editorOf(access, admin, target), nil
}

// authorizeKey decides a row the gateway serves itself: the request needs a
// key of one of the row's roles, and no account.
func authorizeKey(caller Caller, rule Requirement) (*eventproto.Editor, error) {
	if caller.Key == nil {
		return nil, ErrUnauthenticated
	}
	if !rule.AcceptsKey(caller.Key.Role) {
		return nil, ErrPermissionDenied
	}
	return &eventproto.Editor{Email: caller.Email, PublicApiEditor: caller.PublicAPI}, nil
}

// admitRelayed decides whether a request the gateway relayed may go on to
// the checks of the maintainer. With the key known, the row must list a role
// the key passes; without it (before RFC 0050 step 8) only a Need row can be
// judged as the maintainer.
func admitRelayed(caller Caller, rule Requirement) error {
	if caller.Key == nil {
		if rule.kind != requirePermission {
			return ErrPermissionDenied
		}
		return nil
	}
	if !rule.AcceptsKey(caller.Key.Role) {
		return ErrPermissionDenied
	}
	return nil
}

// authorizeKeyScope decides a SystemAdminOnly row for a key: the key stands
// in for the system admin within its scope, and the maintainer must be an
// active member there.
func (a *Authorizer) authorizeKeyScope(ctx context.Context, access *Access, scope Scope) (*eventproto.Editor, error) {
	scopes, err := scope.Resolve(ctx, access.Request, a.lookups)
	if err != nil {
		return nil, statusOf(err)
	}
	if len(scopes) == 0 {
		return nil, ErrMissingScope
	}
	access.Scopes = scopes
	var target *Account
	for _, s := range scopes {
		if target, err = access.Account(ctx, s); err != nil {
			return nil, err
		}
		if !access.Caller.Key.covers(s, target) {
			return nil, ErrKeyScope
		}
	}
	return editorOf(access, nil, target), nil
}

// check decides one need in one scope. A member's account is loaded first
// so a disabled or unknown account is rejected whatever the rule says; a
// system admin's is loaded only when the permission needs membership.
func (a *Authorizer) check(ctx context.Context, access *Access, n need, scope ScopeID) (*Account, error) {
	var account *Account
	if !access.HasSystemAdminAccess {
		var err error
		if account, err = access.Account(ctx, scope); err != nil {
			return nil, err
		}
	}
	if access.HasSystemAdminAccess && readableBySystemAdmin(n.permission) {
		return account, nil
	}
	for _, alternative := range n.alternatives {
		ok, err := holds(ctx, access, alternative)
		if err != nil {
			return nil, statusOf(err)
		}
		if ok {
			return account, nil
		}
	}
	if account == nil {
		var err error
		if account, err = access.Account(ctx, scope); err != nil {
			return nil, err
		}
	}
	if !granted(account.AccountV2, scope, n.permission) {
		return nil, &denial{permission: n.permission, scope: scope}
	}
	return account, nil
}

func holds(ctx context.Context, access *Access, conditions []Condition) (bool, error) {
	for _, c := range conditions {
		ok, err := c.Holds(ctx, access)
		if err != nil || !ok {
			return false, err
		}
	}
	return true, nil
}

// statusOf keeps gRPC statuses as they are and hides anything else, such as
// an ErrRule, behind Internal.
func statusOf(err error) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	return &internalError{cause: err}
}

// editorOf names the editor from the account of the scope checked, or from
// the system admin account.
func editorOf(access *Access, admin, target *Account) *eventproto.Editor {
	editor := &eventproto.Editor{
		Email:           access.Caller.Email,
		IsAdmin:         access.HasSystemAdminAccess,
		PublicApiEditor: access.Caller.PublicAPI,
	}
	named := target
	if named == nil {
		named = admin
	}
	if named != nil {
		editor.Name = (&accdomain.AccountV2{AccountV2: named.AccountV2}).GetAccountFullName()
	}
	if target != nil {
		editor.EnvironmentRoles = target.EnvironmentRoles
		editor.OrganizationRole = target.OrganizationRole
	}
	return editor
}

// accountCache loads each scope's account once per request.
type accountCache struct {
	accountLoader AccountLoader
	loaded        map[ScopeID]*Account
}

func (c *accountCache) get(ctx context.Context, email string, scope ScopeID) (*Account, error) {
	if account, ok := c.loaded[scope]; ok {
		return account, nil
	}
	if c.accountLoader == nil {
		return nil, ErrInternal
	}
	account, err := active(c.accountLoader.Account(ctx, email, scope))
	if err != nil {
		return nil, err
	}
	if c.loaded == nil {
		c.loaded = make(map[ScopeID]*Account)
	}
	c.loaded[scope] = account
	return account, nil
}

// systemAdmin returns the caller's system admin account, or nil when the
// caller has none or it is disabled.
func (c *accountCache) systemAdmin(ctx context.Context, email string) (*Account, error) {
	if c.accountLoader == nil {
		return nil, ErrInternal
	}
	account, err := active(c.accountLoader.SystemAdmin(ctx, email))
	if errors.Is(err, ErrUnauthenticated) {
		return nil, nil
	}
	return account, err
}

// active maps a loader result to an active account, ErrUnauthenticated for
// a missing or disabled one, or ErrInternal with the loader's error as the cause.
func active(account *accountproto.AccountV2, err error) (*Account, error) {
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, ErrUnauthenticated
		}
		return nil, &internalError{cause: err}
	}
	if account == nil || account.Disabled {
		return nil, ErrUnauthenticated
	}
	return &Account{AccountV2: account}, nil
}

type editorContextKey struct{}

// WithEditor stores the editor the authorizer produced for the handler.
func WithEditor(ctx context.Context, editor *eventproto.Editor) context.Context {
	return context.WithValue(ctx, editorContextKey{}, editor)
}

// EditorFrom returns the editor stored by WithEditor, or nil.
func EditorFrom(ctx context.Context) *eventproto.Editor {
	editor, _ := ctx.Value(editorContextKey{}).(*eventproto.Editor)
	return editor
}
