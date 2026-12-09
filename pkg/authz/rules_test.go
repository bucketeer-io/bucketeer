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
	_ "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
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
			desc: "feature: no token", method: "/bucketeer.feature.FeatureService/GetFeature",
			ctx: context.Background(), req: &featureproto.GetFeatureRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "feature: a viewer reads a feature", method: "/bucketeer.feature.FeatureService/GetFeature",
			ctx: userCtx("viewer@example.com"), req: &featureproto.GetFeatureRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "feature: a caller without a role in the environment reads a feature", method: "/bucketeer.feature.FeatureService/GetFeature",
			ctx: userCtx("member@example.com"), req: &featureproto.GetFeatureRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "feature: a viewer updates a feature", method: "/bucketeer.feature.FeatureService/UpdateFeature",
			ctx: userCtx("viewer@example.com"), req: &featureproto.UpdateFeatureRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "feature: an editor updates a feature", method: "/bucketeer.feature.FeatureService/UpdateFeature",
			ctx: userCtx("editor@example.com"), req: &featureproto.UpdateFeatureRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "feature: an editor clones a feature it cannot read", method: "/bucketeer.feature.FeatureService/CloneFeature",
			ctx: userCtx("editor@example.com"), req: &featureproto.CloneFeatureRequest{EnvironmentId: "env-3", TargetEnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "feature: an editor clones a feature into an environment it only views", method: "/bucketeer.feature.FeatureService/CloneFeature",
			ctx: userCtx("editor@example.com"), req: &featureproto.CloneFeatureRequest{EnvironmentId: "env-1", TargetEnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "feature: an editor bulk clones a feature into its environment", method: "/bucketeer.feature.FeatureService/BulkCloneFeature",
			ctx: userCtx("editor@example.com"), req: &featureproto.BulkCloneFeatureRequest{EnvironmentId: "env-1", TargetEnvironmentIds: []string{"env-1"}},
		},
		{
			desc: "feature: an editor bulk clones a feature when a later target is only viewed", method: "/bucketeer.feature.FeatureService/BulkCloneFeature",
			ctx: userCtx("editor@example.com"), req: &featureproto.BulkCloneFeatureRequest{EnvironmentId: "env-1", TargetEnvironmentIds: []string{"env-1", "env-2"}},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "feature: a viewer reads a holdout group", method: "/bucketeer.feature.FeatureService/GetHoldoutGroup",
			ctx: userCtx("viewer@example.com"), req: &featureproto.GetHoldoutGroupRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "feature: a member creates a holdout group", method: "/bucketeer.feature.FeatureService/CreateHoldoutGroup",
			ctx: userCtx("member@example.com"), req: &featureproto.CreateHoldoutGroupRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "feature: an editor updates a holdout group", method: "/bucketeer.feature.FeatureService/UpdateHoldoutGroup",
			ctx: userCtx("editor@example.com"), req: &featureproto.UpdateHoldoutGroupRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "feature: an admin creates a holdout group", method: "/bucketeer.feature.FeatureService/CreateHoldoutGroup",
			ctx: userCtx("admin@example.com"), req: &featureproto.CreateHoldoutGroupRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "feature: a request without an environment", method: "/bucketeer.feature.FeatureService/GetFeature",
			ctx: userCtx("viewer@example.com"), req: &featureproto.GetFeatureRequest{},
			expectedCode: codes.InvalidArgument,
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
