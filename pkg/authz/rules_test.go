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
	coderefproto "github.com/bucketeer-io/bucketeer/v2/proto/coderef"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/insights"
	notificationproto "github.com/bucketeer-io/bucketeer/v2/proto/notification"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/push"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/subscription"
	tagproto "github.com/bucketeer-io/bucketeer/v2/proto/tag"
	teamproto "github.com/bucketeer-io/bucketeer/v2/proto/team"
)

// TestWebRules fails when a method of a web service has no row in WebRules,
// when a row names a method or a request field that does not exist, or when
// a row is not a valid composition, so Table 2 cannot drift from the
// services it covers.
func TestWebRules(t *testing.T) {
	t.Parallel()
	methods := methodsOf(t, WebServices...)
	for method := range methods {
		assert.Contains(t, WebRules, method, "%s has no rule", method)
	}
	checkRules(t, WebRules, methods)
}

// TestGatewayRules checks the rows of the RPCs the gateway serves itself the
// same way; its relayed RPCs are covered by the ViaAPIKey column of WebRules.
func TestGatewayRules(t *testing.T) {
	t.Parallel()
	checkRules(t, GatewayRules, methodsOf(t, GatewayService))
	assert.Len(t, GatewayRules, 7)
	for method, rule := range GatewayRules {
		if method == "/"+GatewayService+"/Ping" {
			assert.Equal(t, requirePublic, rule.kind, method)
			continue
		}
		assert.Equal(t, requireAPIKey, rule.kind, method)
	}
}

func methodsOf(t *testing.T, services ...string) map[string]protoreflect.MethodDescriptor {
	t.Helper()
	methods := make(map[string]protoreflect.MethodDescriptor)
	for _, name := range services {
		desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(name))
		require.NoError(t, err, name)
		svc, ok := desc.(protoreflect.ServiceDescriptor)
		require.True(t, ok, name)
		for i := 0; i < svc.Methods().Len(); i++ {
			m := svc.Methods().Get(i)
			methods["/"+name+"/"+string(m.Name())] = m
		}
	}
	return methods
}

// checkRules fails for a row that names a method outside methods, is not a
// valid composition, or names a request field that does not exist.
func checkRules(t *testing.T, rules Rules, methods map[string]protoreflect.MethodDescriptor) {
	t.Helper()
	for method, rule := range rules {
		m, ok := methods[method]
		if !assert.True(t, ok, "%s is not a method of the service", method) {
			continue
		}
		assert.NoError(t, rule.err, method)
		req, err := protoregistry.GlobalTypes.FindMessageByName(m.Input().FullName())
		require.NoError(t, err, method)
		scopes := make([]Scope, 0, len(rule.needs)+1)
		for _, n := range rule.needs {
			scopes = append(scopes, n.scope)
		}
		if rule.keyScope != nil {
			scopes = append(scopes, rule.keyScope)
		}
		for _, scope := range scopes {
			_, err := scope.Resolve(context.Background(), req.New().Interface(), fakeLookups{})
			assert.False(t, errors.Is(err, ErrRule), "%s: %v", method, err)
		}
	}
}

// TestWebRulesViaAPIKey pins the ViaAPIKey column to the roles the public
// API gateway requires today, so the column cannot drift from the gateway.
func TestWebRulesViaAPIKey(t *testing.T) {
	t.Parallel()
	read, write, admin := ReadOnlyKey, WriteKey, AdminKey
	expected := map[string]KeyRole{}
	for service, methods := range map[string]map[string]KeyRole{
		AccountService: {
			"GetMe": read, "CreateAccountV2": admin, "UpdateAccountV2": admin, "DeleteAccountV2": admin,
			"GetAccountV2": read, "GetAccountV2ByEnvironmentID": read, "ListAccountsV2": read,
		},
		AuditLogService: {"GetAuditLog": read, "ListAuditLogs": read, "ListFeatureHistory": read},
		AutoOpsService: {
			"GetAutoOpsRule": read, "ListAutoOpsRules": read, "CreateAutoOpsRule": write, "StopAutoOpsRule": write,
			"DeleteAutoOpsRule": write, "UpdateAutoOpsRule": write, "ExecuteAutoOps": write,
			"CreateProgressiveRollout": write, "GetProgressiveRollout": read, "StopProgressiveRollout": write,
			"DeleteProgressiveRollout": write, "ListProgressiveRollouts": read, "ExecuteProgressiveRollout": write,
		},
		CodeReferenceService: {
			"GetCodeReference": read, "ListCodeReferences": read, "CreateCodeReference": write,
			"UpdateCodeReference": write, "DeleteCodeReference": write,
		},
		EnvironmentService: {"GetEnvironmentV2": read, "ListEnvironmentsV2": read, "GetProject": read, "ListProjects": read},
		EventCounterService: {
			"GetExperimentEvaluationCount": read, "GetEvaluationTimeseriesCount": read, "GetExperimentResult": read,
			"ListExperimentResults": read, "GetExperimentGoalCount": read, "GetOpsEvaluationUserCount": read,
			"GetOpsGoalUserCount": read,
		},
		ExperimentService: {
			"GetGoal": read, "ListGoals": read, "CreateGoal": write, "UpdateGoal": write, "DeleteGoal": write,
			"GetExperiment": read, "ListExperiments": read, "CreateExperiment": write, "UpdateExperiment": write,
		},
		FeatureService: {
			"GetFeature": read, "ListFeatures": read, "CreateFeature": write, "UpdateFeature": write,
			"DebugEvaluateFeatures": read, "CreateSegment": write, "GetSegment": read, "ListSegments": read,
			"DeleteSegment": write, "UpdateSegment": write, "BulkUploadSegmentUsers": write,
			"CreateFlagTrigger": write, "UpdateFlagTrigger": write, "DeleteFlagTrigger": write,
			"GetFlagTrigger": read, "ListFlagTriggers": read,
		},
		PushService:         {"ListPushes": read, "CreatePush": write, "GetPush": read, "UpdatePush": write, "DeletePush": write},
		SubscriptionService: {"GetSubscription": read, "ListSubscriptions": read, "CreateSubscription": write, "DeleteSubscription": write, "UpdateSubscription": write},
		TagService:          {"ListTags": read, "CreateTag": write, "DeleteTag": write},
		TeamService:         {"CreateTeam": write, "DeleteTeam": write, "ListTeams": read},
	} {
		for method, role := range methods {
			expected["/"+service+"/"+method] = role
		}
	}
	actual := map[string]KeyRole{}
	for method, rule := range WebRules {
		if len(rule.keyRoles) == 0 {
			continue
		}
		require.Len(t, rule.keyRoles, 1, method)
		actual[method] = rule.keyRoles[0]
	}
	assert.Equal(t, expected, actual)
	assert.Len(t, actual, 80)
	listProjects := WebRules["/"+EnvironmentService+"/ListProjects"]
	assert.Equal(t, requireSystemAdmin, listProjects.kind)
	assert.Equal(t, []ScopeKind{OrganizationScope}, listProjects.keyScope.Kinds())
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
			desc: "team: no token", method: "/bucketeer.team.TeamService/ListTeams",
			ctx: context.Background(), req: &teamproto.ListTeamsRequest{OrganizationId: "org-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "team: a caller without an account in the organization lists its teams", method: "/bucketeer.team.TeamService/ListTeams",
			ctx: userCtx("nobody@example.com"), req: &teamproto.ListTeamsRequest{OrganizationId: "org-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "team: a member lists the teams", method: "/bucketeer.team.TeamService/ListTeams",
			ctx: userCtx("member@example.com"), req: &teamproto.ListTeamsRequest{OrganizationId: "org-1"},
		},
		{
			desc: "team: a member creates a team", method: "/bucketeer.team.TeamService/CreateTeam",
			ctx: userCtx("member@example.com"), req: &teamproto.CreateTeamRequest{OrganizationId: "org-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "team: an admin creates a team", method: "/bucketeer.team.TeamService/CreateTeam",
			ctx: userCtx("admin@example.com"), req: &teamproto.CreateTeamRequest{OrganizationId: "org-1"},
		},
		{
			desc: "team: a member deletes a team", method: "/bucketeer.team.TeamService/DeleteTeam",
			ctx: userCtx("member@example.com"), req: &teamproto.DeleteTeamRequest{OrganizationId: "org-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "team: an admin deletes a team", method: "/bucketeer.team.TeamService/DeleteTeam",
			ctx: userCtx("admin@example.com"), req: &teamproto.DeleteTeamRequest{OrganizationId: "org-1"},
		},
		{
			desc: "team: a request without an organization", method: "/bucketeer.team.TeamService/ListTeams",
			ctx: userCtx("member@example.com"), req: &teamproto.ListTeamsRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "notification: ListNotifications without a token", method: "/bucketeer.notification.NotificationService/ListNotifications",
			ctx: context.Background(), req: &notificationproto.ListNotificationsRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: GetNotification without a token", method: "/bucketeer.notification.NotificationService/GetNotification",
			ctx: context.Background(), req: &notificationproto.GetNotificationRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: GetNotificationUnreadCount without a token", method: "/bucketeer.notification.NotificationService/GetNotificationUnreadCount",
			ctx: context.Background(), req: &notificationproto.GetNotificationUnreadCountRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: MarkNotificationsAsRead without a token", method: "/bucketeer.notification.NotificationService/MarkNotificationsAsRead",
			ctx: context.Background(), req: &notificationproto.MarkNotificationsAsReadRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: MarkAllNotificationsAsRead without a token", method: "/bucketeer.notification.NotificationService/MarkAllNotificationsAsRead",
			ctx: context.Background(), req: &notificationproto.MarkAllNotificationsAsReadRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: ListDraftAdminNotifications without a token", method: "/bucketeer.notification.NotificationService/ListDraftAdminNotifications",
			ctx: context.Background(), req: &notificationproto.ListDraftAdminNotificationsRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: CreateAdminNotification without a token", method: "/bucketeer.notification.NotificationService/CreateAdminNotification",
			ctx: context.Background(), req: &notificationproto.CreateAdminNotificationRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: UpdateAdminNotification without a token", method: "/bucketeer.notification.NotificationService/UpdateAdminNotification",
			ctx: context.Background(), req: &notificationproto.UpdateAdminNotificationRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: PublishAdminNotification without a token", method: "/bucketeer.notification.NotificationService/PublishAdminNotification",
			ctx: context.Background(), req: &notificationproto.PublishAdminNotificationRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: DeleteAdminNotification without a token", method: "/bucketeer.notification.NotificationService/DeleteAdminNotification",
			ctx: context.Background(), req: &notificationproto.DeleteAdminNotificationRequest{},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "notification: a member calls ListNotifications", method: "/bucketeer.notification.NotificationService/ListNotifications",
			ctx: userCtx("member@example.com"), req: &notificationproto.ListNotificationsRequest{},
		},
		{
			desc: "notification: a member calls GetNotification", method: "/bucketeer.notification.NotificationService/GetNotification",
			ctx: userCtx("member@example.com"), req: &notificationproto.GetNotificationRequest{},
		},
		{
			desc: "notification: a member calls GetNotificationUnreadCount", method: "/bucketeer.notification.NotificationService/GetNotificationUnreadCount",
			ctx: userCtx("member@example.com"), req: &notificationproto.GetNotificationUnreadCountRequest{},
		},
		{
			desc: "notification: a member calls MarkNotificationsAsRead", method: "/bucketeer.notification.NotificationService/MarkNotificationsAsRead",
			ctx: userCtx("member@example.com"), req: &notificationproto.MarkNotificationsAsReadRequest{},
		},
		{
			desc: "notification: a member calls MarkAllNotificationsAsRead", method: "/bucketeer.notification.NotificationService/MarkAllNotificationsAsRead",
			ctx: userCtx("member@example.com"), req: &notificationproto.MarkAllNotificationsAsReadRequest{},
		},
		{
			desc: "notification: an admin calls ListDraftAdminNotifications", method: "/bucketeer.notification.NotificationService/ListDraftAdminNotifications",
			ctx: userCtx("admin@example.com"), req: &notificationproto.ListDraftAdminNotificationsRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "notification: a system admin calls ListDraftAdminNotifications", method: "/bucketeer.notification.NotificationService/ListDraftAdminNotifications",
			ctx: userCtx("root@example.com"), req: &notificationproto.ListDraftAdminNotificationsRequest{},
		},
		{
			desc: "notification: an admin calls CreateAdminNotification", method: "/bucketeer.notification.NotificationService/CreateAdminNotification",
			ctx: userCtx("admin@example.com"), req: &notificationproto.CreateAdminNotificationRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "notification: a system admin calls CreateAdminNotification", method: "/bucketeer.notification.NotificationService/CreateAdminNotification",
			ctx: userCtx("root@example.com"), req: &notificationproto.CreateAdminNotificationRequest{},
		},
		{
			desc: "notification: an admin calls UpdateAdminNotification", method: "/bucketeer.notification.NotificationService/UpdateAdminNotification",
			ctx: userCtx("admin@example.com"), req: &notificationproto.UpdateAdminNotificationRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "notification: a system admin calls UpdateAdminNotification", method: "/bucketeer.notification.NotificationService/UpdateAdminNotification",
			ctx: userCtx("root@example.com"), req: &notificationproto.UpdateAdminNotificationRequest{},
		},
		{
			desc: "notification: an admin calls PublishAdminNotification", method: "/bucketeer.notification.NotificationService/PublishAdminNotification",
			ctx: userCtx("admin@example.com"), req: &notificationproto.PublishAdminNotificationRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "notification: a system admin calls PublishAdminNotification", method: "/bucketeer.notification.NotificationService/PublishAdminNotification",
			ctx: userCtx("root@example.com"), req: &notificationproto.PublishAdminNotificationRequest{},
		},
		{
			desc: "notification: an admin calls DeleteAdminNotification", method: "/bucketeer.notification.NotificationService/DeleteAdminNotification",
			ctx: userCtx("admin@example.com"), req: &notificationproto.DeleteAdminNotificationRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "notification: a system admin calls DeleteAdminNotification", method: "/bucketeer.notification.NotificationService/DeleteAdminNotification",
			ctx: userCtx("root@example.com"), req: &notificationproto.DeleteAdminNotificationRequest{},
		},
		{
			desc: "coderef: no token", method: "/bucketeer.coderef.CodeReferenceService/GetCodeReference",
			ctx: context.Background(), req: &coderefproto.GetCodeReferenceRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "coderef: a viewer reads a code reference", method: "/bucketeer.coderef.CodeReferenceService/GetCodeReference",
			ctx: userCtx("viewer@example.com"), req: &coderefproto.GetCodeReferenceRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "coderef: a viewer lists the code references", method: "/bucketeer.coderef.CodeReferenceService/ListCodeReferences",
			ctx: userCtx("viewer@example.com"), req: &coderefproto.ListCodeReferencesRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "coderef: a viewer calls CreateCodeReference", method: "/bucketeer.coderef.CodeReferenceService/CreateCodeReference",
			ctx: userCtx("viewer@example.com"), req: &coderefproto.CreateCodeReferenceRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "coderef: an editor calls CreateCodeReference", method: "/bucketeer.coderef.CodeReferenceService/CreateCodeReference",
			ctx: userCtx("editor@example.com"), req: &coderefproto.CreateCodeReferenceRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "coderef: a viewer calls UpdateCodeReference", method: "/bucketeer.coderef.CodeReferenceService/UpdateCodeReference",
			ctx: userCtx("viewer@example.com"), req: &coderefproto.UpdateCodeReferenceRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "coderef: an editor calls UpdateCodeReference", method: "/bucketeer.coderef.CodeReferenceService/UpdateCodeReference",
			ctx: userCtx("editor@example.com"), req: &coderefproto.UpdateCodeReferenceRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "coderef: a viewer calls DeleteCodeReference", method: "/bucketeer.coderef.CodeReferenceService/DeleteCodeReference",
			ctx: userCtx("viewer@example.com"), req: &coderefproto.DeleteCodeReferenceRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "coderef: an editor calls DeleteCodeReference", method: "/bucketeer.coderef.CodeReferenceService/DeleteCodeReference",
			ctx: userCtx("editor@example.com"), req: &coderefproto.DeleteCodeReferenceRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "coderef: a caller without a role in the environment reads a code reference", method: "/bucketeer.coderef.CodeReferenceService/GetCodeReference",
			ctx: userCtx("member@example.com"), req: &coderefproto.GetCodeReferenceRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "coderef: an editor creates a code reference in an environment where it is a viewer", method: "/bucketeer.coderef.CodeReferenceService/CreateCodeReference",
			ctx: userCtx("editor@example.com"), req: &coderefproto.CreateCodeReferenceRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "coderef: a viewer lists the code references of another environment", method: "/bucketeer.coderef.CodeReferenceService/ListCodeReferences",
			ctx: userCtx("viewer@example.com"), req: &coderefproto.ListCodeReferencesRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "coderef: the environment is missing", method: "/bucketeer.coderef.CodeReferenceService/ListCodeReferences",
			ctx: userCtx("viewer@example.com"), req: &coderefproto.ListCodeReferencesRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "tag: no token", method: "/bucketeer.tag.TagService/ListTags",
			ctx: context.Background(), req: &tagproto.ListTagsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc:   "tag: a caller without a role in the environment lists its tags",
			method: "/bucketeer.tag.TagService/ListTags",
			ctx:    userCtx("member@example.com"), req: &tagproto.ListTagsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "tag: a member lists the organization's tags", method: "/bucketeer.tag.TagService/ListTags",
			ctx: userCtx("member@example.com"), req: &tagproto.ListTagsRequest{OrganizationId: "org-1"},
		},
		{
			desc: "tag: a viewer lists the environment's tags", method: "/bucketeer.tag.TagService/ListTags",
			ctx: userCtx("viewer@example.com"), req: &tagproto.ListTagsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "tag: a viewer creates a tag", method: "/bucketeer.tag.TagService/CreateTag",
			ctx: userCtx("viewer@example.com"), req: &tagproto.CreateTagRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "tag: an editor creates a tag", method: "/bucketeer.tag.TagService/CreateTag",
			ctx: userCtx("editor@example.com"), req: &tagproto.CreateTagRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "tag: a viewer deletes a tag", method: "/bucketeer.tag.TagService/DeleteTag",
			ctx: userCtx("viewer@example.com"), req: &tagproto.DeleteTagRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "tag: an editor deletes a tag", method: "/bucketeer.tag.TagService/DeleteTag",
			ctx: userCtx("editor@example.com"), req: &tagproto.DeleteTagRequest{EnvironmentId: "env-1"},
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
