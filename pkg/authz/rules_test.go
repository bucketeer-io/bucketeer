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
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	aichatproto "github.com/bucketeer-io/bucketeer/v2/proto/aichat"
	auditlogproto "github.com/bucketeer-io/bucketeer/v2/proto/auditlog"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/auth"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	coderefproto "github.com/bucketeer-io/bucketeer/v2/proto/coderef"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	eventcounterproto "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	_ "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
	insightsproto "github.com/bucketeer-io/bucketeer/v2/proto/insights"
	notificationproto "github.com/bucketeer-io/bucketeer/v2/proto/notification"
	pushproto "github.com/bucketeer-io/bucketeer/v2/proto/push"
	subscriptionproto "github.com/bucketeer-io/bucketeer/v2/proto/subscription"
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
		{method: "/bucketeer.environment.EnvironmentService/CreateDemoOrganization", kind: requirePublic},
		{method: "/bucketeer.experiment.ExperimentService/StartExperimentIteration", isNeed: true, scopes: []ScopeKind{EnvironmentScope}},
		{method: "/bucketeer.experiment.ExperimentService/StopExperimentIteration", isNeed: true, scopes: []ScopeKind{EnvironmentScope}},
		{method: "/bucketeer.experiment.ExperimentService/ListExperimentIterations", isNeed: true, scopes: []ScopeKind{EnvironmentScope}},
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
		{
			desc: "experiment: no token", method: "/bucketeer.experiment.ExperimentService/GetGoal",
			ctx: context.Background(), req: &experimentproto.GetGoalRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "experiment: a viewer reads a goal", method: "/bucketeer.experiment.ExperimentService/GetGoal",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.GetGoalRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: a caller without a role in the environment lists its goals", method: "/bucketeer.experiment.ExperimentService/ListGoals",
			ctx: userCtx("member@example.com"), req: &experimentproto.ListGoalsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: a viewer creates a goal", method: "/bucketeer.experiment.ExperimentService/CreateGoal",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.CreateGoalRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: an editor creates a goal", method: "/bucketeer.experiment.ExperimentService/CreateGoal",
			ctx: userCtx("editor@example.com"), req: &experimentproto.CreateGoalRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: a viewer updates a goal", method: "/bucketeer.experiment.ExperimentService/UpdateGoal",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.UpdateGoalRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: an editor updates a goal", method: "/bucketeer.experiment.ExperimentService/UpdateGoal",
			ctx: userCtx("editor@example.com"), req: &experimentproto.UpdateGoalRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: an editor deletes a goal of an environment it only views", method: "/bucketeer.experiment.ExperimentService/DeleteGoal",
			ctx: userCtx("editor@example.com"), req: &experimentproto.DeleteGoalRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: a viewer lists the experiments", method: "/bucketeer.experiment.ExperimentService/ListExperiments",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.ListExperimentsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: a caller without a role in the environment reads an experiment", method: "/bucketeer.experiment.ExperimentService/GetExperiment",
			ctx: userCtx("member@example.com"), req: &experimentproto.GetExperimentRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: a viewer creates an experiment", method: "/bucketeer.experiment.ExperimentService/CreateExperiment",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.CreateExperimentRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: a viewer updates an experiment", method: "/bucketeer.experiment.ExperimentService/UpdateExperiment",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.UpdateExperimentRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: an editor updates an experiment", method: "/bucketeer.experiment.ExperimentService/UpdateExperiment",
			ctx: userCtx("editor@example.com"), req: &experimentproto.UpdateExperimentRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: an editor deletes an experiment of an environment it only views", method: "/bucketeer.experiment.ExperimentService/DeleteExperiment",
			ctx: userCtx("editor@example.com"), req: &experimentproto.DeleteExperimentRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: a request without an environment", method: "/bucketeer.experiment.ExperimentService/CreateExperiment",
			ctx: userCtx("editor@example.com"), req: &experimentproto.CreateExperimentRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "experiment: a viewer calls StartExperimentIteration", method: "/bucketeer.experiment.ExperimentService/StartExperimentIteration",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.StartExperimentIterationRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: an editor calls StartExperimentIteration", method: "/bucketeer.experiment.ExperimentService/StartExperimentIteration",
			ctx: userCtx("editor@example.com"), req: &experimentproto.StartExperimentIterationRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: a viewer calls StopExperimentIteration", method: "/bucketeer.experiment.ExperimentService/StopExperimentIteration",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.StopExperimentIterationRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "experiment: an editor calls StopExperimentIteration", method: "/bucketeer.experiment.ExperimentService/StopExperimentIteration",
			ctx: userCtx("editor@example.com"), req: &experimentproto.StopExperimentIterationRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: a viewer lists the experiment iterations", method: "/bucketeer.experiment.ExperimentService/ListExperimentIterations",
			ctx: userCtx("viewer@example.com"), req: &experimentproto.ListExperimentIterationsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "experiment: a caller without a role in the environment lists the experiment iterations", method: "/bucketeer.experiment.ExperimentService/ListExperimentIterations",
			ctx: userCtx("member@example.com"), req: &experimentproto.ListExperimentIterationsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "autoops: no token", method: "/bucketeer.autoops.AutoOpsService/GetAutoOpsRule",
			ctx: context.Background(), req: &autoopsproto.GetAutoOpsRuleRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "autoops: a viewer reads a rule", method: "/bucketeer.autoops.AutoOpsService/GetAutoOpsRule",
			ctx: userCtx("viewer@example.com"), req: &autoopsproto.GetAutoOpsRuleRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "autoops: a caller without a role in the environment lists its rules", method: "/bucketeer.autoops.AutoOpsService/ListAutoOpsRules",
			ctx: userCtx("member@example.com"), req: &autoopsproto.ListAutoOpsRulesRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "autoops: a viewer creates a rule", method: "/bucketeer.autoops.AutoOpsService/CreateAutoOpsRule",
			ctx: userCtx("viewer@example.com"), req: &autoopsproto.CreateAutoOpsRuleRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "autoops: an editor creates a rule", method: "/bucketeer.autoops.AutoOpsService/CreateAutoOpsRule",
			ctx: userCtx("editor@example.com"), req: &autoopsproto.CreateAutoOpsRuleRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "autoops: an editor executes a rule of an environment it only views", method: "/bucketeer.autoops.AutoOpsService/ExecuteAutoOps",
			ctx: userCtx("editor@example.com"), req: &autoopsproto.ExecuteAutoOpsRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "autoops: a viewer lists the ops counts", method: "/bucketeer.autoops.AutoOpsService/ListOpsCounts",
			ctx: userCtx("viewer@example.com"), req: &autoopsproto.ListOpsCountsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "autoops: a viewer lists the progressive rollouts", method: "/bucketeer.autoops.AutoOpsService/ListProgressiveRollouts",
			ctx: userCtx("viewer@example.com"), req: &autoopsproto.ListProgressiveRolloutsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "autoops: a caller without a role in the environment reads a progressive rollout", method: "/bucketeer.autoops.AutoOpsService/GetProgressiveRollout",
			ctx: userCtx("member@example.com"), req: &autoopsproto.GetProgressiveRolloutRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "autoops: a viewer creates a progressive rollout", method: "/bucketeer.autoops.AutoOpsService/CreateProgressiveRollout",
			ctx: userCtx("viewer@example.com"), req: &autoopsproto.CreateProgressiveRolloutRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "autoops: an editor stops a progressive rollout", method: "/bucketeer.autoops.AutoOpsService/StopProgressiveRollout",
			ctx: userCtx("editor@example.com"), req: &autoopsproto.StopProgressiveRolloutRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "autoops: an editor deletes a progressive rollout of an environment it only views", method: "/bucketeer.autoops.AutoOpsService/DeleteProgressiveRollout",
			ctx: userCtx("editor@example.com"), req: &autoopsproto.DeleteProgressiveRolloutRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "autoops: a request without an environment", method: "/bucketeer.autoops.AutoOpsService/GetProgressiveRollout",
			ctx: userCtx("viewer@example.com"), req: &autoopsproto.GetProgressiveRolloutRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "eventcounter: no token", method: "/bucketeer.eventcounter.EventCounterService/GetExperimentResult",
			ctx: context.Background(), req: &eventcounterproto.GetExperimentResultRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "eventcounter: a viewer reads the experiment evaluation count", method: "/bucketeer.eventcounter.EventCounterService/GetExperimentEvaluationCount",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.GetExperimentEvaluationCountRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "eventcounter: a caller without a role in the environment reads the experiment evaluation count", method: "/bucketeer.eventcounter.EventCounterService/GetExperimentEvaluationCount",
			ctx: userCtx("member@example.com"), req: &eventcounterproto.GetExperimentEvaluationCountRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "eventcounter: a viewer reads the evaluation timeseries count", method: "/bucketeer.eventcounter.EventCounterService/GetEvaluationTimeseriesCount",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.GetEvaluationTimeseriesCountRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "eventcounter: a viewer reads an experiment result of another environment", method: "/bucketeer.eventcounter.EventCounterService/GetExperimentResult",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.GetExperimentResultRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "eventcounter: a viewer lists the experiment results", method: "/bucketeer.eventcounter.EventCounterService/ListExperimentResults",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.ListExperimentResultsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "eventcounter: a viewer reads the experiment goal count", method: "/bucketeer.eventcounter.EventCounterService/GetExperimentGoalCount",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.GetExperimentGoalCountRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "eventcounter: a viewer reads the ops evaluation user count", method: "/bucketeer.eventcounter.EventCounterService/GetOpsEvaluationUserCount",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.GetOpsEvaluationUserCountRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "eventcounter: a viewer reads the ops goal user count", method: "/bucketeer.eventcounter.EventCounterService/GetOpsGoalUserCount",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.GetOpsGoalUserCountRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "eventcounter: a request without an environment", method: "/bucketeer.eventcounter.EventCounterService/GetOpsGoalUserCount",
			ctx: userCtx("viewer@example.com"), req: &eventcounterproto.GetOpsGoalUserCountRequest{},
			expectedCode: codes.InvalidArgument,
		},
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
		{
			desc: "aichat: no token", method: "/bucketeer.aichat.AIChatService/GetSuggestions",
			ctx: context.Background(), req: &aichatproto.GetSuggestionsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "aichat: a caller without a role in the environment reads the suggestions", method: "/bucketeer.aichat.AIChatService/GetSuggestions",
			ctx: userCtx("member@example.com"), req: &aichatproto.GetSuggestionsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "aichat: a viewer reads the suggestions", method: "/bucketeer.aichat.AIChatService/GetSuggestions",
			ctx: userCtx("viewer@example.com"), req: &aichatproto.GetSuggestionsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "aichat: a request without an environment", method: "/bucketeer.aichat.AIChatService/GetSuggestions",
			ctx: userCtx("viewer@example.com"), req: &aichatproto.GetSuggestionsRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "subscription: no token", method: "/bucketeer.subscription.SubscriptionService/GetSubscription",
			ctx: context.Background(), req: &subscriptionproto.GetSubscriptionRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "subscription: an admin lists the admin subscriptions", method: "/bucketeer.subscription.SubscriptionService/ListAdminSubscriptions",
			ctx: userCtx("admin@example.com"), req: &subscriptionproto.ListAdminSubscriptionsRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "subscription: a system admin lists the admin subscriptions", method: "/bucketeer.subscription.SubscriptionService/ListAdminSubscriptions",
			ctx: userCtx("root@example.com"), req: &subscriptionproto.ListAdminSubscriptionsRequest{},
		},
		{
			desc: "subscription: an admin creates an admin subscription", method: "/bucketeer.subscription.SubscriptionService/CreateAdminSubscription",
			ctx: userCtx("admin@example.com"), req: &subscriptionproto.CreateAdminSubscriptionRequest{},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "subscription: a viewer reads a subscription", method: "/bucketeer.subscription.SubscriptionService/GetSubscription",
			ctx: userCtx("viewer@example.com"), req: &subscriptionproto.GetSubscriptionRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "subscription: a caller without a role in the environment reads a subscription", method: "/bucketeer.subscription.SubscriptionService/GetSubscription",
			ctx: userCtx("member@example.com"), req: &subscriptionproto.GetSubscriptionRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "subscription: a member lists the organization's subscriptions", method: "/bucketeer.subscription.SubscriptionService/ListSubscriptions",
			ctx: userCtx("member@example.com"), req: &subscriptionproto.ListSubscriptionsRequest{OrganizationId: "org-1"},
		},
		{
			desc: "subscription: a viewer creates a subscription", method: "/bucketeer.subscription.SubscriptionService/CreateSubscription",
			ctx: userCtx("viewer@example.com"), req: &subscriptionproto.CreateSubscriptionRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "subscription: an editor creates a subscription", method: "/bucketeer.subscription.SubscriptionService/CreateSubscription",
			ctx: userCtx("editor@example.com"), req: &subscriptionproto.CreateSubscriptionRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "subscription: an editor deletes a subscription of an environment it only views", method: "/bucketeer.subscription.SubscriptionService/DeleteSubscription",
			ctx: userCtx("editor@example.com"), req: &subscriptionproto.DeleteSubscriptionRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "subscription: a request without a scope", method: "/bucketeer.subscription.SubscriptionService/GetSubscription",
			ctx: userCtx("viewer@example.com"), req: &subscriptionproto.GetSubscriptionRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "insights: no token", method: "/bucketeer.insights.InsightsService/GetInsightsMonthlySummary",
			ctx: context.Background(), req: &insightsproto.GetInsightsMonthlySummaryRequest{EnvironmentIds: []string{"env-1"}},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "insights: a viewer reads the monthly summary", method: "/bucketeer.insights.InsightsService/GetInsightsMonthlySummary",
			ctx: userCtx("viewer@example.com"), req: &insightsproto.GetInsightsMonthlySummaryRequest{EnvironmentIds: []string{"env-1"}},
		},
		{
			desc: "insights: a caller without a role in the environment reads the monthly summary", method: "/bucketeer.insights.InsightsService/GetInsightsMonthlySummary",
			ctx: userCtx("member@example.com"), req: &insightsproto.GetInsightsMonthlySummaryRequest{EnvironmentIds: []string{"env-1"}},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "insights: an editor reads the latency of both environments", method: "/bucketeer.insights.InsightsService/GetInsightsLatency",
			ctx: userCtx("editor@example.com"), req: &insightsproto.GetInsightsTimeSeriesRequest{EnvironmentIds: []string{"env-1", "env-2"}},
		},
		{
			desc: "insights: a viewer reads the requests of an environment it cannot see", method: "/bucketeer.insights.InsightsService/GetInsightsRequests",
			ctx: userCtx("viewer@example.com"), req: &insightsproto.GetInsightsTimeSeriesRequest{EnvironmentIds: []string{"env-1", "env-2"}},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "insights: a viewer reads the evaluations", method: "/bucketeer.insights.InsightsService/GetInsightsEvaluations",
			ctx: userCtx("viewer@example.com"), req: &insightsproto.GetInsightsTimeSeriesRequest{EnvironmentIds: []string{"env-1"}},
		},
		{
			desc: "insights: a viewer reads the error rates", method: "/bucketeer.insights.InsightsService/GetInsightsErrorRates",
			ctx: userCtx("viewer@example.com"), req: &insightsproto.GetInsightsTimeSeriesRequest{EnvironmentIds: []string{"env-1"}},
		},
		{
			desc: "insights: a request without environments", method: "/bucketeer.insights.InsightsService/GetInsightsErrorRates",
			ctx: userCtx("viewer@example.com"), req: &insightsproto.GetInsightsTimeSeriesRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "push: no token", method: "/bucketeer.push.PushService/ListPushes",
			ctx: context.Background(), req: &pushproto.ListPushesRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "push: a caller without a role in the environment lists its pushes", method: "/bucketeer.push.PushService/ListPushes",
			ctx: userCtx("member@example.com"), req: &pushproto.ListPushesRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "push: a member lists the organization's pushes", method: "/bucketeer.push.PushService/ListPushes",
			ctx: userCtx("member@example.com"), req: &pushproto.ListPushesRequest{OrganizationId: "org-1"},
		},
		{
			desc: "push: a viewer lists the environment's pushes", method: "/bucketeer.push.PushService/ListPushes",
			ctx: userCtx("viewer@example.com"), req: &pushproto.ListPushesRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "push: a viewer reads a push of another environment", method: "/bucketeer.push.PushService/GetPush",
			ctx: userCtx("viewer@example.com"), req: &pushproto.GetPushRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "push: a viewer creates a push", method: "/bucketeer.push.PushService/CreatePush",
			ctx: userCtx("viewer@example.com"), req: &pushproto.CreatePushRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "push: an editor creates a push", method: "/bucketeer.push.PushService/CreatePush",
			ctx: userCtx("editor@example.com"), req: &pushproto.CreatePushRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "push: an editor updates a push", method: "/bucketeer.push.PushService/UpdatePush",
			ctx: userCtx("editor@example.com"), req: &pushproto.UpdatePushRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "push: an editor deletes a push of an environment it only views", method: "/bucketeer.push.PushService/DeletePush",
			ctx: userCtx("editor@example.com"), req: &pushproto.DeletePushRequest{EnvironmentId: "env-2"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "push: a request without a scope", method: "/bucketeer.push.PushService/ListPushes",
			ctx: userCtx("viewer@example.com"), req: &pushproto.ListPushesRequest{},
			expectedCode: codes.InvalidArgument,
		},
		{
			desc: "auditlog: no token", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: context.Background(), req: &auditlogproto.ListAuditLogsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "auditlog: a viewer lists the environment's logs", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("viewer@example.com"), req: &auditlogproto.ListAuditLogsRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "auditlog: a caller without a role in the environment lists its logs", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("member@example.com"), req: &auditlogproto.ListAuditLogsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "auditlog: an admin lists the organization's logs", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("admin@example.com"), req: &auditlogproto.ListAuditLogsRequest{OrganizationId: "org-1"},
		},
		{
			desc: "auditlog: a member lists the organization's logs", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("member@example.com"), req: &auditlogproto.ListAuditLogsRequest{OrganizationId: "org-1"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "auditlog: an admin reads a log of the organization's environment", method: "/bucketeer.auditlog.AuditLogService/GetAuditLog",
			ctx: userCtx("admin@example.com"), req: &auditlogproto.GetAuditLogRequest{OrganizationId: "org-1", EnvironmentId: "env-1"},
		},
		{
			desc: "auditlog: an admin reads a log of another organization's environment", method: "/bucketeer.auditlog.AuditLogService/GetAuditLog",
			ctx: userCtx("admin@example.com"), req: &auditlogproto.GetAuditLogRequest{OrganizationId: "org-1", EnvironmentId: "env-9"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "auditlog: an admin lists the logs of another organization's environment", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("admin@example.com"), req: &auditlogproto.ListAuditLogsRequest{OrganizationId: "org-1", EnvironmentId: "env-9"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "auditlog: a member of the other organization reads a log with the organization's scope", method: "/bucketeer.auditlog.AuditLogService/GetAuditLog",
			ctx: userCtx("member@other.example.com"), req: &auditlogproto.GetAuditLogRequest{OrganizationId: "org-2", EnvironmentId: "env-9"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "auditlog: a member of the other organization lists the logs of its environment", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("member@other.example.com"), req: &auditlogproto.ListAuditLogsRequest{EnvironmentId: "env-9"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "auditlog: a viewer of the other organization reads a log of its environment", method: "/bucketeer.auditlog.AuditLogService/GetAuditLog",
			ctx: userCtx("viewer@other.example.com"), req: &auditlogproto.GetAuditLogRequest{EnvironmentId: "env-9"},
		},
		{
			desc: "auditlog: a viewer of the other organization lists the logs of its environment", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("viewer@other.example.com"), req: &auditlogproto.ListAuditLogsRequest{EnvironmentId: "env-9"},
		},
		{
			desc: "auditlog: a viewer of the other organization lists the logs of this organization's environment", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("viewer@other.example.com"), req: &auditlogproto.ListAuditLogsRequest{EnvironmentId: "env-1"},
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "auditlog: an admin who is a member of the other organization reads its environment's log", method: "/bucketeer.auditlog.AuditLogService/GetAuditLog",
			ctx: userCtx("multi-member@example.com"), req: &auditlogproto.GetAuditLogRequest{OrganizationId: "org-1", EnvironmentId: "env-9"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "auditlog: an admin who is a member of the other organization lists its environment's logs", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("multi-member@example.com"), req: &auditlogproto.ListAuditLogsRequest{OrganizationId: "org-1", EnvironmentId: "env-9"},
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "auditlog: an admin who is a viewer of the other organization's environment reads its log", method: "/bucketeer.auditlog.AuditLogService/GetAuditLog",
			ctx: userCtx("multi-viewer@example.com"), req: &auditlogproto.GetAuditLogRequest{OrganizationId: "org-1", EnvironmentId: "env-9"},
		},
		{
			desc: "auditlog: an admin who is a viewer of the other organization's environment lists its logs", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("multi-viewer@example.com"), req: &auditlogproto.ListAuditLogsRequest{OrganizationId: "org-1", EnvironmentId: "env-9"},
		},
		{
			desc: "auditlog: a system admin lists the organization's logs", method: "/bucketeer.auditlog.AuditLogService/ListAuditLogs",
			ctx: userCtx("root@example.com"), req: &auditlogproto.ListAuditLogsRequest{OrganizationId: "org-1"},
		},
		{
			desc: "auditlog: a viewer lists the feature history", method: "/bucketeer.auditlog.AuditLogService/ListFeatureHistory",
			ctx: userCtx("viewer@example.com"), req: &auditlogproto.ListFeatureHistoryRequest{EnvironmentId: "env-1"},
		},
		{
			desc: "auditlog: a caller without a role in the environment lists the feature history", method: "/bucketeer.auditlog.AuditLogService/ListFeatureHistory",
			ctx: userCtx("member@example.com"), req: &auditlogproto.ListFeatureHistoryRequest{EnvironmentId: "env-1"},
			expectedCode: codes.PermissionDenied,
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
			accounts := &fakeAccounts{
				accounts:             otherOrganizationAccounts(testAccounts()),
				organizationAccounts: multiOrganizationAccounts(),
				environments:         map[string]string{"env-9": "org-2"},
				systemAdmins:         map[string]bool{"root@example.com": true},
			}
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

// TestEnforcedWebRulesStream checks the stream RPCs of the enforced services:
// the first received message is authorized before the handler sees it.
func TestEnforcedWebRulesStream(t *testing.T) {
	t.Parallel()
	req := &aichatproto.ChatRequest{EnvironmentId: "env-1"}
	patterns := []struct {
		desc         string
		ctx          context.Context
		expectedRecv int
		expectedCode codes.Code
	}{
		{desc: "aichat: no token", ctx: context.Background(), expectedCode: codes.Unauthenticated},
		{desc: "aichat: a caller without a role in the environment chats", ctx: userCtx("member@example.com"),
			expectedCode: codes.PermissionDenied},
		{desc: "aichat: a viewer chats", ctx: userCtx("viewer@example.com"), expectedRecv: 1},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			accounts := &fakeAccounts{accounts: testAccounts()}
			interceptor := NewInterceptor(New(WebRules, accounts), EnforcedWebServices, zap.NewNop())
			received := 0
			handler := func(_ interface{}, ss grpc.ServerStream) error {
				for {
					if err := ss.RecvMsg(&aichatproto.ChatRequest{}); err != nil {
						if errors.Is(err, io.EOF) {
							return nil
						}
						return err
					}
					received++
					assert.Equal(t, CallerFromContext(ss.Context()).Email, EditorFrom(ss.Context()).GetEmail())
				}
			}
			stream := &fakeStream{ctx: p.ctx, msgs: []proto.Message{req}}
			err := interceptor.Stream()(nil, stream, &grpc.StreamServerInfo{FullMethod: "/bucketeer.aichat.AIChatService/Chat"}, handler)
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expectedRecv, received)
		})
	}
}

// multiOrganizationAccounts are callers who are admins of org-1 and, in org-2,
// a member without a role in env-9 or a viewer of env-9.
func multiOrganizationAccounts() map[string]map[string]*accountproto.AccountV2 {
	admin := func(email string) *accountproto.AccountV2 {
		return &accountproto.AccountV2{
			Email:            email,
			Name:             email,
			OrganizationId:   "org-1",
			OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
		}
	}
	return map[string]map[string]*accountproto.AccountV2{
		"org-1": {
			"multi-member@example.com": admin("multi-member@example.com"),
			"multi-viewer@example.com": admin("multi-viewer@example.com"),
		},
		"org-2": {
			"multi-member@example.com": {
				Email:            "multi-member@example.com",
				Name:             "multi-member@example.com",
				OrganizationId:   "org-2",
				OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
			},
			"multi-viewer@example.com": {
				Email:            "multi-viewer@example.com",
				Name:             "multi-viewer@example.com",
				OrganizationId:   "org-2",
				OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
				EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{envRole("env-9", accountproto.AccountV2_Role_Environment_VIEWER)},
			},
		},
	}
}

// otherOrganizationAccounts adds a member and a viewer of org-2, whose
// environment is env-9, to accounts.
func otherOrganizationAccounts(accounts map[string]*accountproto.AccountV2) map[string]*accountproto.AccountV2 {
	accounts["member@other.example.com"] = &accountproto.AccountV2{
		Email:            "member@other.example.com",
		Name:             "Other Member",
		OrganizationId:   "org-2",
		OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
	}
	accounts["viewer@other.example.com"] = &accountproto.AccountV2{
		Email:            "viewer@other.example.com",
		Name:             "Other Viewer",
		OrganizationId:   "org-2",
		OrganizationRole: accountproto.AccountV2_Role_Organization_MEMBER,
		EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{envRole("env-9", accountproto.AccountV2_Role_Environment_VIEWER)},
	}
	return accounts
}
