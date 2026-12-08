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
	"context"
	"regexp"
	"strconv"

	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/uuid"
	envproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	maxPageSizePerRequest   = 100
	maxSegmentUsersDataSize = 2000000 // 2MB
	// Segment rule limits
	maxSegmentRules       = 20
	maxSegmentRuleClauses = 10
	// Scheduled flag change limits
	maxSchedulesPerFlag          = 50
	maxChangesPerSchedule        = 50
	minScheduleGapBetweenMinutes = 5
	maxScheduleTimeDays          = 365
)

var featureIDRegex = regexp.MustCompile("^[a-zA-Z0-9-]+$")

func validateCreateFeatureRequest(
	req *featureproto.CreateFeatureRequest,
) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	if !featureIDRegex.MatchString(req.Id) {
		return statusInvalidID.Err()
	}
	if req.Name == "" {
		return statusMissingName.Err()
	}
	variationSize := len(req.Variations)
	if variationSize < 2 {
		return statusMissingFeatureVariations.Err()
	}
	if len(req.Tags) == 0 {
		return statusMissingFeatureTags.Err()
	}
	if req.DefaultOnVariationIndex == nil {
		return statusMissingDefaultOnVariation.Err()
	}
	if int(req.DefaultOnVariationIndex.Value) >= variationSize {
		return statusInvalidDefaultOnVariation.Err()
	}
	if req.DefaultOffVariationIndex == nil {
		return statusMissingDefaultOffVariation.Err()
	}
	if int(req.DefaultOffVariationIndex.Value) >= variationSize {
		return statusInvalidDefaultOffVariation.Err()
	}
	return nil
}

func validateCreateSegmentRequest(
	req *featureproto.CreateSegmentRequest,
) error {
	if req.Name == "" {
		return statusMissingName.Err()
	}
	return validateSegmentRules(req.Rules)
}

// validateSegmentRules enforces the segment rule constraints:
// no strategy, no SEGMENT/FEATURE_FLAG operators (no nesting, no flag cycles),
// at least one clause per rule with attribute and values set,
// unique uuid rule/clause ids, and rule/clause count limits.
// Rule and clause ids must be generated before calling this function.
func validateSegmentRules(rules []*featureproto.Rule) error {
	if len(rules) > maxSegmentRules {
		return statusExceededMaxSegmentRules.Err()
	}
	ruleIDs := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		if rule == nil {
			return statusSegmentRuleRequired.Err()
		}
		if err := uuid.ValidateUUID(rule.Id); err != nil {
			return statusInvalidSegmentRuleID.Err()
		}
		if _, ok := ruleIDs[rule.Id]; ok {
			return statusDuplicateSegmentRuleID.Err()
		}
		ruleIDs[rule.Id] = struct{}{}
		if rule.Strategy != nil {
			return statusSegmentRuleStrategyNotAllowed.Err()
		}
		if len(rule.Clauses) == 0 {
			return statusSegmentRuleClauseRequired.Err()
		}
		if len(rule.Clauses) > maxSegmentRuleClauses {
			return statusExceededMaxSegmentRuleClauses.Err()
		}
		clauseIDs := make(map[string]struct{}, len(rule.Clauses))
		for _, clause := range rule.Clauses {
			if clause == nil {
				return statusSegmentRuleClauseRequired.Err()
			}
			if err := uuid.ValidateUUID(clause.Id); err != nil {
				return statusInvalidSegmentRuleClauseID.Err()
			}
			if _, ok := clauseIDs[clause.Id]; ok {
				return statusDuplicateSegmentRuleClauseID.Err()
			}
			clauseIDs[clause.Id] = struct{}{}
			// No nesting in phase 1: SEGMENT is rejected to avoid segment cycles,
			// and FEATURE_FLAG to avoid flag -> segment -> flag cycles.
			if clause.Operator == featureproto.Clause_SEGMENT ||
				clause.Operator == featureproto.Clause_FEATURE_FLAG {
				return statusSegmentRuleOperatorNotAllowed.Err()
			}
			if clause.Attribute == "" {
				return statusSegmentRuleClauseAttributeRequired.Err()
			}
			if len(clause.Values) == 0 {
				return statusSegmentRuleClauseValuesRequired.Err()
			}
		}
	}
	return nil
}

func validateGetSegmentRequest(req *featureproto.GetSegmentRequest) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	return nil
}

// validateListPagination checks the page_size and cursor of a list request.
// Both become the LIMIT and OFFSET of the list query, which the database
// rejects when negative, so a negative page size or a cursor that is not a
// non-negative integer is reported as an invalid argument.
func validateListPagination(pageSize int64, cursor string) error {
	if pageSize < 0 {
		return statusInvalidPageSize.Err()
	}
	if cursor == "" {
		return nil
	}
	if offset, err := strconv.Atoi(cursor); err != nil || offset < 0 {
		return statusInvalidCursor.Err()
	}
	return nil
}

func validateListSegmentsRequest(req *featureproto.ListSegmentsRequest) error {
	if req.PageSize > maxPageSizePerRequest {
		return statusExceededMaxPageSizePerRequest.Err()
	}
	return validateListPagination(req.PageSize, req.Cursor)
}

func validateDeleteSegmentRequest(req *featureproto.DeleteSegmentRequest) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	return nil
}

func validateUpdateSegmentRequest(
	req *featureproto.UpdateSegmentRequest,
) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	if req.Name != nil && req.Name.Value == "" {
		return statusMissingName.Err()
	}
	if req.Rules != nil {
		return validateSegmentRules(req.Rules.Values)
	}
	return nil
}

func validateSegmentUserState(state featureproto.SegmentUser_State) error {
	switch state {
	case featureproto.SegmentUser_INCLUDED:
		return nil
	default:
		return statusUnknownSegmentUserState.Err()
	}
}

func validateListSegmentUsersRequest(req *featureproto.ListSegmentUsersRequest) error {
	if req.SegmentId == "" {
		return statusMissingSegmentID.Err()
	}
	if req.PageSize > maxPageSizePerRequest {
		return statusExceededMaxPageSizePerRequest.Err()
	}
	return validateListPagination(req.PageSize, req.Cursor)
}

func validateBulkUploadSegmentUsersRequest(
	req *featureproto.BulkUploadSegmentUsersRequest,
) error {
	if req.SegmentId == "" {
		return statusMissingSegmentID.Err()
	}
	if len(req.Data) == 0 {
		return statusMissingSegmentUsersData.Err()
	}
	if len(req.Data) > maxSegmentUsersDataSize {
		return statusExceededMaxSegmentUsersDataSize.Err()
	}
	return validateSegmentUserState(req.State)
}

func validateBulkDownloadSegmentUsersRequest(
	req *featureproto.BulkDownloadSegmentUsersRequest,
) error {
	if req.SegmentId == "" {
		return statusMissingSegmentID.Err()
	}
	return validateSegmentUserState(req.State)
}

func validateEvaluateFeatures(req *featureproto.EvaluateFeaturesRequest) error {
	if req.User == nil {
		return statusMissingUser.Err()
	}
	if req.User.Id == "" {
		return statusMissingUserID.Err()
	}
	return nil
}

func validateDebugEvaluateFeatures(req *featureproto.DebugEvaluateFeaturesRequest) error {
	if len(req.Users) == 0 {
		return statusMissingUser.Err()
	}

	for _, user := range req.Users {
		if user.Id == "" {
			return statusMissingUserID.Err()
		}
	}

	if len(req.FeatureIds) == 0 {
		return statusMissingFeatureIDs.Err()
	}

	return nil
}

func validateGetFeatureRequest(req *featureproto.GetFeatureRequest) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	return nil
}

func validateListFeatureEnvironmentsRequest(req *featureproto.ListFeatureEnvironmentsRequest) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	return nil
}

func validateGetFeaturesRequest(req *featureproto.GetFeaturesRequest) error {
	if len(req.Ids) == 0 {
		return statusMissingIDs.Err()
	}
	for _, id := range req.Ids {
		if id == "" {
			return statusMissingIDs.Err()
		}
	}
	return nil
}

func validateDeleteFeatureRequest(req *featureproto.DeleteFeatureRequest) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	return nil
}

func validateCloneFeatureRequest(req *featureproto.CloneFeatureRequest) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	if req.TargetEnvironmentId == req.EnvironmentId {
		return statusIncorrectDestinationEnvironment.Err()
	}
	return nil
}

func validateBulkCloneFeatureRequest(req *featureproto.BulkCloneFeatureRequest) error {
	if req.Id == "" {
		return statusMissingID.Err()
	}
	if req.EnvironmentId == "" {
		return statusMissingEnvironmentID.Err()
	}
	if len(req.TargetEnvironmentIds) == 0 {
		return statusMissingTargetEnvironments.Err()
	}
	seen := make(map[string]struct{}, len(req.TargetEnvironmentIds))
	for _, targetEnvID := range req.TargetEnvironmentIds {
		if targetEnvID == "" {
			return statusMissingTargetEnvironments.Err()
		}
		if targetEnvID == req.EnvironmentId {
			return statusIncorrectDestinationEnvironment.Err()
		}
		if _, ok := seen[targetEnvID]; ok {
			return statusDuplicateTargetEnvironments.Err()
		}
		seen[targetEnvID] = struct{}{}
	}
	return nil
}

func (s *FeatureService) validateFeatureStatus(
	ctx context.Context,
	id, environmentId string,
) error {
	runningExperimentExists, err := s.existsRunningExperiment(ctx, id, environmentId)
	if err != nil {
		return api.NewGRPCStatus(err).Err()
	}
	if runningExperimentExists {
		return statusWaitingOrRunningExperimentExists.Err()
	}
	return nil
}

func (s *FeatureService) validateEnvironmentSettings(
	ctx context.Context,
	environmentId, updateComment string,
) error {
	req := &envproto.GetEnvironmentV2Request{
		Id: environmentId,
	}
	resp, err := s.environmentClient.GetEnvironmentV2(ctx, req)
	if err != nil {
		return api.NewGRPCStatus(err).Err()
	}
	if resp.Environment.RequireComment {
		if updateComment == "" {
			return statusCommentRequiredForUpdating.Err()
		}
	}
	return nil
}

func validateCreateFlagTriggerRequest(req *featureproto.CreateFlagTriggerRequest) error {
	if req.FeatureId == "" {
		return statusMissingTriggerFeatureID.Err()
	}
	if req.Type == featureproto.FlagTrigger_Type_UNKNOWN {
		return statusMissingTriggerType.Err()
	}
	if req.Action == featureproto.FlagTrigger_Action_UNKNOWN {
		return statusMissingTriggerAction.Err()
	}
	return nil
}

func validateGetFlagTriggerRequest(req *featureproto.GetFlagTriggerRequest) error {
	if req.Id == "" {
		return statusMissingTriggerID.Err()
	}
	return nil
}

func validateListFlagTriggersRequest(req *featureproto.ListFlagTriggersRequest) error {
	if req.FeatureId == "" {
		return statusMissingTriggerFeatureID.Err()
	}
	return validateListPagination(int64(req.PageSize), req.Cursor)
}

// validateVariationDeletion validates that variations being deleted are not used as cross-feature dependencies.
func validateVariationDeletion(
	variationChanges []*featureproto.VariationChange,
	features []*featureproto.Feature,
	targetFeatureID string,
) error {
	// Extract variations being deleted (variationID -> variationValue)
	deletedVariations := make(map[string]string)
	for _, change := range variationChanges {
		if change.ChangeType == featureproto.ChangeType_DELETE {
			deletedVariations[change.Variation.Id] = change.Variation.Value
		}
	}

	if len(deletedVariations) == 0 {
		return nil // No variations being deleted
	}

	// Find the target feature
	var targetFeature *featureproto.Feature
	for _, f := range features {
		if f.Id == targetFeatureID {
			targetFeature = f
			break
		}
	}

	if targetFeature == nil {
		// Target feature not found in the list, cannot proceed with validation
		return nil
	}

	// Optimization: First check if ANY features depend on our target
	// This reuses existing logic to quickly filter relevant features
	allFeaturesMap := make(map[string]*featureproto.Feature, len(features))
	for _, f := range features {
		allFeaturesMap[f.Id] = f
	}

	dependentFeatures := featuredomain.GetFeaturesDependsOnTargets(
		[]*featureproto.Feature{targetFeature},
		allFeaturesMap,
	)
	delete(dependentFeatures, targetFeatureID) // Remove the target itself

	if len(dependentFeatures) == 0 {
		// No features depend on our target, so variation deletion is safe
		return nil
	}

	// Convert dependent features back to slice for ValidateVariationUsage
	dependentFeaturesSlice := make([]*featureproto.Feature, 0, len(dependentFeatures))
	for _, f := range dependentFeatures {
		dependentFeaturesSlice = append(dependentFeaturesSlice, f)
	}

	// Check if the deleted variation is used as a prerequisite or rule in other features.
	// The error already names the reference, so it is returned as-is.
	return featuredomain.ValidateVariationUsage(
		dependentFeaturesSlice,
		targetFeatureID,
		deletedVariations,
	)
}
