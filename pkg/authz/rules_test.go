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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/bucketeer-io/bucketeer/v2/proto/account"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/aichat"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/auditlog"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/auth"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/coderef"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/insights"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/notification"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/push"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/subscription"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/tag"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/team"
)

// TestWebRules fails when a method of a web service has no row in WebRules,
// when a row names a method or a request field that does not exist, or when
// a row is not a valid composition, so Table 2 cannot drift from the
// services it covers.
func TestWebRules(t *testing.T) {
	t.Parallel()
	methods := make(map[string]protoreflect.MethodDescriptor)
	for _, name := range WebServices {
		desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		require.NoError(t, err, name)
		svc, ok := desc.(protoreflect.ServiceDescriptor)
		require.True(t, ok, name)
		for i := 0; i < svc.Methods().Len(); i++ {
			m := svc.Methods().Get(i)
			methods["/"+name+"/"+string(m.Name())] = m
		}
	}
	for method := range methods {
		assert.Contains(t, WebRules, method, "%s has no rule", method)
	}
	for method, rule := range WebRules {
		m, ok := methods[method]
		if !assert.True(t, ok, "%s is not a method of a web service", method) {
			continue
		}
		assert.NoError(t, rule.err, method)
		req, err := protoregistry.GlobalTypes.FindMessageByName(m.Input().FullName())
		require.NoError(t, err, method)
		for _, n := range rule.needs {
			_, err := n.scope.Resolve(context.Background(), req.New().Interface(), fakeLookups{})
			assert.False(t, errors.Is(err, ErrRule), "%s: %v", method, err)
		}
	}
}

func TestWebRulesSpotChecks(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		method  string
		isNeed  bool
		scopes  []ScopeKind
		kind    requirementKind
		guarded bool
	}{
		{method: "/bucketeer.feature.FeatureService/UpdateFeature", isNeed: true, scopes: []ScopeKind{EnvironmentScope}},
		{method: "/bucketeer.feature.FeatureService/BulkCloneFeature", isNeed: true,
			scopes: []ScopeKind{EnvironmentScope, EnvironmentScope}},
		{method: "/bucketeer.feature.FeatureService/CreateHoldoutGroup", isNeed: true,
			scopes: []ScopeKind{OrganizationOfEnvironmentScope}},
		{method: "/bucketeer.feature.FeatureService/FlagTriggerWebhook", kind: requirePublic},
		{method: "/bucketeer.account.AccountService/GetMe", isNeed: true, scopes: []ScopeKind{OrganizationScope}},
		{method: "/bucketeer.account.AccountService/GetMyOrganizations", kind: requireAuthenticated},
		{method: "/bucketeer.account.AccountService/GetEnvironmentAPIKey", kind: requireSystemAdmin},
		{method: "/bucketeer.environment.EnvironmentService/CreateOrganization", kind: requireSystemAdmin},
		{method: "/bucketeer.environment.EnvironmentService/ExchangeDemoToken", kind: requirePublic},
		{method: "/bucketeer.environment.EnvironmentService/CreateDemoOrganization", kind: requirePublic},
		{method: "/bucketeer.auth.AuthService/SignIn", kind: requirePublic},
	}
	for _, p := range patterns {
		t.Run(p.method[strings.LastIndex(p.method, "/")+1:], func(t *testing.T) {
			rule, ok := WebRules[p.method]
			require.True(t, ok)
			assert.Equal(t, p.kind, rule.kind)
			if !p.isNeed {
				assert.Empty(t, rule.needs)
				return
			}
			require.Len(t, rule.needs, len(p.scopes))
			for i, n := range rule.needs {
				assert.Equal(t, []ScopeKind{p.scopes[i]}, n.scope.Kinds())
			}
		})
	}
}

// TestEnforcedWebRules runs the production WebRules through the interceptor
// for the services in EnforcedWebServices: a caller without the role is
// rejected before the handler, and one with it reaches the handler.
func TestEnforcedWebRules(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc         string
		method       string
		ctx          context.Context
		req          interface{}
		expectedCode codes.Code
	}{
		{
			desc: "environment: no token", method: "/bucketeer.environment.EnvironmentService/ListEnvironmentsV2",
			ctx: context.Background(), req: &environmentproto.ListEnvironmentsV2Request{OrganizationId: "org-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "environment: a member reads an environment of its organization", method: "/bucketeer.environment.EnvironmentService/GetEnvironmentV2",
			ctx: userCtx("member@example.com"), req: &environmentproto.GetEnvironmentV2Request{Id: "env-1"},
		},
		{
			desc: "environment: a caller without an account in the organization lists its environments", method: "/bucketeer.environment.EnvironmentService/ListEnvironmentsV2",
			ctx: userCtx("nobody@example.com"), req: &environmentproto.ListEnvironmentsV2Request{OrganizationId: "org-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "environment: a request without an organization", method: "/bucketeer.environment.EnvironmentService/ListEnvironmentsV2",
			ctx: userCtx("member@example.com"), req: &environmentproto.ListEnvironmentsV2Request{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "environment: a member creates an environment", method: "/bucketeer.environment.EnvironmentService/CreateEnvironmentV2",
			ctx: userCtx("member@example.com"), req: &environmentproto.CreateEnvironmentV2Request{ProjectId: "proj-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "environment: an admin creates an environment in a project of its organization", method: "/bucketeer.environment.EnvironmentService/CreateEnvironmentV2",
			ctx: userCtx("admin@example.com"), req: &environmentproto.CreateEnvironmentV2Request{ProjectId: "proj-1"},
		},
		{
			desc: "environment: an admin creates an environment in an unknown project", method: "/bucketeer.environment.EnvironmentService/CreateEnvironmentV2",
			ctx: userCtx("admin@example.com"), req: &environmentproto.CreateEnvironmentV2Request{ProjectId: "proj-2"},
			expectedCode: codes.NotFound,
		},
		{
			desc: "environment: a member updates an environment", method: "/bucketeer.environment.EnvironmentService/UpdateEnvironmentV2",
			ctx: userCtx("member@example.com"), req: &environmentproto.UpdateEnvironmentV2Request{Id: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "environment: an admin archives an environment", method: "/bucketeer.environment.EnvironmentService/ArchiveEnvironmentV2",
			ctx: userCtx("admin@example.com"), req: &environmentproto.ArchiveEnvironmentV2Request{Id: "env-1"},
		},
		{
			desc: "environment: a member lists the projects of its organization", method: "/bucketeer.environment.EnvironmentService/ListProjectsV2",
			ctx: userCtx("member@example.com"), req: &environmentproto.ListProjectsV2Request{OrganizationId: "org-1"},
		},
		{
			desc: "environment: an admin lists every project", method: "/bucketeer.environment.EnvironmentService/ListProjects",
			ctx: userCtx("admin@example.com"), req: &environmentproto.ListProjectsRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "environment: a system admin lists every project", method: "/bucketeer.environment.EnvironmentService/ListProjects",
			ctx: userCtx("root@example.com"), req: &environmentproto.ListProjectsRequest{},
		},
		{
			desc: "environment: a member reads its organization", method: "/bucketeer.environment.EnvironmentService/GetOrganization",
			ctx: userCtx("member@example.com"), req: &environmentproto.GetOrganizationRequest{Id: "org-1"},
		},
		{
			desc: "environment: an admin updates the organization", method: "/bucketeer.environment.EnvironmentService/UpdateOrganization",
			ctx: userCtx("admin@example.com"), req: &environmentproto.UpdateOrganizationRequest{Id: "org-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "environment: an owner updates the organization", method: "/bucketeer.environment.EnvironmentService/UpdateOrganization",
			ctx: userCtx("root@example.com"), req: &environmentproto.UpdateOrganizationRequest{Id: "org-admin"},
		},
		{
			desc: "environment: an admin creates an organization", method: "/bucketeer.environment.EnvironmentService/CreateOrganization",
			ctx: userCtx("admin@example.com"), req: &environmentproto.CreateOrganizationRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "environment: the public API relays a member creating a project", method: "/bucketeer.environment.EnvironmentService/CreateProject",
			ctx: serviceCtx("member@example.com"), req: &environmentproto.CreateProjectRequest{OrganizationId: "org-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "environment: the public API relays an admin creating a project", method: "/bucketeer.environment.EnvironmentService/CreateProject",
			ctx: serviceCtx("admin@example.com"), req: &environmentproto.CreateProjectRequest{OrganizationId: "org-1"},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			accounts := &fakeAccounts{accounts: testAccounts(), systemAdmins: map[string]bool{"root@example.com": true}}
			authorizer := New(WebRules, accounts, WithLookups(fakeLookups{"proj-1": "org-1"}))
			interceptor := NewInterceptor(authorizer, EnforcedWebServices, zap.NewNop())
			handled := false
			handler := func(ctx context.Context, req interface{}) (interface{}, error) {
				handled = true
				assert.Equal(t, CallerFromContext(ctx).Email, EditorFrom(ctx).GetEmail())
				return nil, nil
			}
			_, err := interceptor.Unary()(p.ctx, p.req, &grpc.UnaryServerInfo{FullMethod: p.method}, handler)
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expectedCode == codes.OK, handled)
		})
	}
}
