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

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/encoding/protojson"

	gwapi "github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
	"github.com/bucketeer-io/bucketeer/v2/test/e2e/util"
)

func requireRESTEvaluations(
	t *testing.T,
	tag, userID string,
	ok func(*featureproto.UserEvaluations) bool,
	msgAndArgs ...interface{},
) *featureproto.UserEvaluations {
	t.Helper()
	deadline := time.Now().Add(gatewayCachePropagationTimeout)
	for {
		if time.Now().After(deadline) {
			if len(msgAndArgs) == 0 {
				t.Fatal("timed out waiting for REST GetEvaluations")
			}
			t.Fatalf(msgAndArgs[0].(string), msgAndArgs[1:]...)
		}
		reqCtx, cancel := context.WithTimeout(context.Background(), time.Until(deadline))
		response, err := util.TryGetEvaluations(reqCtx, tag, userID, *gatewayAddr, *apiKeyPath)
		cancel()
		if err != nil {
			if strings.Contains(err.Error(), "retryable") || errors.Is(err, context.DeadlineExceeded) {
				time.Sleep(2 * time.Second)
				continue
			}
			t.Fatalf("REST GetEvaluations: %v", err)
		}
		if response.Evaluations != nil && ok(response.Evaluations) {
			return response.Evaluations
		}
		time.Sleep(2 * time.Second)
	}
}

type restEvaluationsSnapshot struct {
	Evaluations       *featureproto.UserEvaluations
	UserEvaluationsID string
}

func requireRESTEvaluationsRaw(
	t *testing.T,
	body map[string]interface{},
	ok func(*featureproto.UserEvaluations) bool,
	msgAndArgs ...interface{},
) *restEvaluationsSnapshot {
	t.Helper()
	deadline := time.Now().Add(gatewayCachePropagationTimeout)
	for {
		if time.Now().After(deadline) {
			if len(msgAndArgs) == 0 {
				t.Fatal("timed out waiting for REST GetEvaluations")
			}
			t.Fatalf(msgAndArgs[0].(string), msgAndArgs[1:]...)
		}
		reqCtx, cancel := context.WithTimeout(context.Background(), time.Until(deadline))
		response, err := util.TryGetEvaluationsRaw(reqCtx, body, *gatewayAddr, *apiKeyPath)
		cancel()
		if err != nil {
			if strings.Contains(err.Error(), "retryable") || errors.Is(err, context.DeadlineExceeded) {
				time.Sleep(2 * time.Second)
				continue
			}
			t.Fatalf("REST GetEvaluations: %v", err)
		}
		if response.Evaluations != nil && ok(response.Evaluations) {
			return &restEvaluationsSnapshot{
				Evaluations:       response.Evaluations,
				UserEvaluationsID: response.UserEvaluationsID,
			}
		}
		time.Sleep(2 * time.Second)
	}
}

func TestGetEvaluationsFeatureFlagEnabled(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	cmd := newCreateFeatureReq(featureID)
	createFeature(t, client, cmd)
	addTag(t, tag, featureID, client)
	enableFeature(t, featureID, client)
	// Update feature flag cache
	updateFeatueFlagCache(t)
	evals := requireRESTEvaluations(t, tag, userID, func(e *featureproto.UserEvaluations) bool {
		if len(e.Evaluations) == 0 {
			return false
		}
		ev, err := findFeature(e.Evaluations, featureID)
		return err == nil && ev.Reason.Type == featureproto.Reason_DEFAULT
	}, "enabled feature %s should evaluate with DEFAULT", featureID)
	eval, err := findFeature(evals.Evaluations, featureID)
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, featureproto.Reason_DEFAULT, eval.Reason.Type)
}

func TestGetEvaluationsFeatureFlagDisabled(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	cmd := newCreateFeatureReq(featureID)
	createFeature(t, client, cmd)
	addTag(t, tag, featureID, client)
	// Update feature flag cache
	updateFeatueFlagCache(t)
	evals := requireRESTEvaluations(t, tag, userID, func(e *featureproto.UserEvaluations) bool {
		if len(e.Evaluations) == 0 {
			return false
		}
		ev, err := findFeature(e.Evaluations, featureID)
		return err == nil && ev.Reason.Type == featureproto.Reason_OFF_VARIATION
	}, "disabled feature %s should evaluate with OFF_VARIATION", featureID)
	eval, err := findFeature(evals.Evaluations, featureID)
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, featureproto.Reason_OFF_VARIATION, eval.Reason.Type)
}

func TestGetEvaluationsFullState(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	featureID2 := newFeatureID(t, newUUID(t))
	createFeatureWithTag(t, tag, featureID2)
	evals := requireRESTEvaluations(t, tag, userID, func(e *featureproto.UserEvaluations) bool {
		return e != nil && len(e.Evaluations) >= 2
	}, "both tagged features should appear in REST GetEvaluations")
	assert.GreaterOrEqual(t, len(evals.Evaluations), 2)
}

func TestGetEvaluation(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	featureID2 := newFeatureID(t, newUUID(t))
	createFeatureWithTag(t, tag, featureID2)
	response := util.GetEvaluation(t, tag, featureID2, userID, *gatewayAddr, *apiKeyPath)
	if response.Evaluation == nil {
		t.Fatal("Evaluation field is nil")
	}
	targetFeatureID := response.Evaluation.FeatureId
	if targetFeatureID != featureID2 {
		t.Fatalf("Wrong feature id. Expected: %s, actual: %s", featureID2, targetFeatureID)
	}
}

func TestRegisterEvents(t *testing.T) {
	t.Parallel()
	evaluation, err := protojson.Marshal(&eventproto.EvaluationEvent{
		Timestamp:      time.Now().Unix(),
		FeatureId:      "feature-id",
		FeatureVersion: 1,
		UserId:         "user-id",
		VariationId:    "variation-id",
		User: &userproto.User{
			Id: "user-id",
		},
		Reason: &featureproto.Reason{},
		Tag:    "tag",
	})
	if err != nil {
		t.Fatal(err)
	}
	goal, err := protojson.Marshal(&eventproto.GoalEvent{
		Timestamp: time.Now().Unix(),
		GoalId:    "goal-id",
		UserId:    "user-id",
		Value:     0.3,
		User: &userproto.User{
			Id: "user-id",
		},
		Tag: "tag",
	})
	if err != nil {
		t.Fatal(err)
	}
	response := util.RegisterEvents(
		t,
		[]util.Event{
			{
				ID:            newUUID(t),
				Event:         json.RawMessage(evaluation),
				EnvironmentId: "",
				Type:          gwapi.EvaluationEventType,
			},
			{
				ID:            newUUID(t),
				Event:         json.RawMessage(goal),
				EnvironmentId: "",
				Type:          gwapi.GoalEventType,
			},
		},
		*gatewayAddr,
		*apiKeyPath,
	)
	if len(response.Errors) > 0 {
		t.Fatalf("Failed to register events. Error: %v", response.Errors)
	}
}

// TODO: This is a temporary custom JSON unmarshaler to handle boolean fields sent as strings from the Android SDK.
// This addresses a compatibility issue that arose after switching from Envoy JSON transcoder to gRPC-Gateway.
// Reference: https://github.com/bucketeer-io/android-client-sdk/pull/230
func TestHTTPBooleanStringHandling(t *testing.T) {
	t.Parallel()
	// This test verifies that the custom JSON unmarshaler correctly handles
	// boolean strings sent from the Android SDK via HTTP requests,
	// specifically the userAttributesUpdated field in get_evaluations API

	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	req := newCreateFeatureReq(featureID)
	createFeature(t, client, req)
	addTag(t, tag, featureID, client)
	enableFeature(t, featureID, client)
	// Update feature flag cache
	updateFeatueFlagCache(t)

	testCases := []struct {
		name        string
		description string
		requestBody func(uuid, tag, userID string) map[string]interface{}
	}{
		{
			name:        "boolean_string_true_lowercase",
			description: "userAttributesUpdated as 'true' string",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationsId": fmt.Sprintf("test-evaluations-id-%s", uuid),
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "true",
					},
				}
			},
		},
		{
			name:        "boolean_string_false_lowercase",
			description: "userAttributesUpdated as 'false' string",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "false",
					},
				}
			},
		},
		{
			name:        "boolean_string_true_titlecase",
			description: "userAttributesUpdated as 'True' string",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "True",
					},
				}
			},
		},
		{
			name:        "boolean_string_false_titlecase",
			description: "userAttributesUpdated as 'False' string",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "False",
					},
				}
			},
		},
		{
			name:        "boolean_string_true_uppercase",
			description: "userAttributesUpdated as 'TRUE' string",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "TRUE",
					},
				}
			},
		},
		{
			name:        "boolean_string_false_uppercase",
			description: "userAttributesUpdated as 'FALSE' string",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "FALSE",
					},
				}
			},
		},
		{
			name:        "boolean_string_numeric_1",
			description: "userAttributesUpdated as '1' string (true)",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "1",
					},
				}
			},
		},
		{
			name:        "boolean_string_numeric_0",
			description: "userAttributesUpdated as '0' string (false)",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "0",
					},
				}
			},
		},
		{
			name:        "empty_user_evaluation_condition",
			description: "Empty user evaluation condition object",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{},
				}
			},
		},
		{
			name:        "null_user_data",
			description: "User data is null with boolean string",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id":   userID,
						"data": nil,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": "false",
					},
				}
			},
		},
		{
			name:        "actual_boolean_value",
			description: "userAttributesUpdated as actual boolean (not string)",
			requestBody: func(uuid, tag, userID string) map[string]interface{} {
				return map[string]interface{}{
					"tag": tag,
					"user": map[string]interface{}{
						"id": userID,
					},
					"userEvaluationCondition": map[string]interface{}{
						"evaluatedAt":           time.Now().Unix() - 60,
						"userAttributesUpdated": true, // actual boolean
					},
				}
			},
		},
	}

	for _, tc := range testCases {
		tc := tc // capture range variable
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// Make the HTTP request - should succeed for all cases
			response := util.GetEvaluationsRaw(t, tc.requestBody(uuid, tag, userID), *gatewayAddr, *apiKeyPath)

			// Verify we got a valid response (no error occurred)
			assert.NotNil(t, response, "Response should not be nil for test case: %s", tc.description)
		})
	}
}
