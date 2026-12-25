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

package api

import (
	"github.com/bucketeer-io/bucketeer/v2/pkg/authz"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

// relayTargets maps each RPC the gateway relays to the web RPC that serves
// it under the same name. The web row of Table 2 names the API key role the
// relay requires, so the gateway keeps no role list of its own.
var relayTargets = relayTable(map[string][]string{
	authz.AccountService: {
		"GetMe", "CreateAccountV2", "UpdateAccountV2",
		"GetAccountV2", "GetAccountV2ByEnvironmentID", "ListAccountsV2",
	},
	authz.AuditLogService: {"GetAuditLog", "ListAuditLogs", "ListFeatureHistory"},
	authz.AutoOpsService: {
		"GetAutoOpsRule", "ListAutoOpsRules", "CreateAutoOpsRule", "StopAutoOpsRule",
		"DeleteAutoOpsRule", "UpdateAutoOpsRule", "ExecuteAutoOps",
		"CreateProgressiveRollout", "GetProgressiveRollout", "StopProgressiveRollout",
		"DeleteProgressiveRollout", "ListProgressiveRollouts", "ExecuteProgressiveRollout",
	},
	authz.CodeReferenceService: {
		"GetCodeReference", "ListCodeReferences", "CreateCodeReference",
		"UpdateCodeReference", "DeleteCodeReference",
	},
	authz.EnvironmentService: {"GetEnvironmentV2", "ListEnvironmentsV2", "GetProject", "ListProjects"},
	authz.EventCounterService: {
		"GetExperimentEvaluationCount", "GetEvaluationTimeseriesCount", "GetExperimentResult",
		"ListExperimentResults", "GetExperimentGoalCount", "GetOpsEvaluationUserCount",
		"GetOpsGoalUserCount",
	},
	authz.ExperimentService: {
		"GetGoal", "ListGoals", "CreateGoal", "UpdateGoal", "DeleteGoal",
		"GetExperiment", "ListExperiments", "CreateExperiment", "UpdateExperiment",
	},
	authz.FeatureService: {
		"GetFeature", "ListFeatures", "CreateFeature", "UpdateFeature",
		"DebugEvaluateFeatures", "CreateSegment", "GetSegment", "ListSegments",
		"DeleteSegment", "UpdateSegment", "BulkUploadSegmentUsers",
		"CreateFlagTrigger", "UpdateFlagTrigger", "DeleteFlagTrigger",
		"GetFlagTrigger", "ListFlagTriggers",
	},
	authz.PushService: {"ListPushes", "CreatePush", "GetPush", "UpdatePush"},
	authz.SubscriptionService: {
		"GetSubscription", "ListSubscriptions", "CreateSubscription", "DeleteSubscription", "UpdateSubscription",
	},
	authz.TagService:  {"ListTags", "CreateTag", "DeleteTag"},
	authz.TeamService: {"CreateTeam", "DeleteTeam", "ListTeams"},
})

func relayTable(byService map[string][]string) map[string]string {
	targets := make(map[string]string)
	for service, methods := range byService {
		for _, method := range methods {
			targets[method] = "/" + service + "/" + method
		}
	}
	return targets
}

// acceptsKey reports whether Table 2 lets the API key call the gateway RPC
// named by method: by the gateway's own row for the RPCs it serves, or by the
// API key column of the web RPC it relays the call to.
func acceptsKey(method string, key *accountproto.APIKey) bool {
	role, ok := authz.KeyRoleOf(key.Role)
	if !ok {
		return false
	}
	if rule, ok := authz.GatewayRules["/"+authz.GatewayService+"/"+method]; ok {
		return rule.AcceptsKey(role)
	}
	target, ok := relayTargets[method]
	if !ok {
		return false
	}
	return authz.WebRules[target].AcceptsKey(role)
}
