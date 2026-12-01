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
	"flag"
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	gatewayclient "github.com/bucketeer-io/bucketeer/v2/pkg/api/client"
	btclient "github.com/bucketeer-io/bucketeer/v2/pkg/batch/client"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	rpcclient "github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/uuid"
	btproto "github.com/bucketeer-io/bucketeer/v2/proto/batch"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	gatewayproto "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
	"github.com/bucketeer-io/bucketeer/v2/test/e2e/util"
)

const (
	prefixTestName        = "e2e-test"
	timeout               = 60 * time.Second
	deadlockRetryAttempts = 3
	// evaluatedAtGracePeriodSeconds mirrors the API server's
	// --feature-flag-diff-grace-period default (10 minutes). The
	// GetEvaluations diff filter applies it as
	//   feature.UpdatedAt > evaluatedAt - evaluatedAtGracePeriodSeconds
	// (see pkg/api/api/api_grpc.go and
	// manifests/bucketeer/charts/api/values.yaml). If the server default
	// changes, update this constant so the e2e tests stay aligned.
	evaluatedAtGracePeriodSeconds int64 = 600
	// GetEvaluations can transiently fail with codes.Internal when the
	// feature-flag cache snapshot is inconsistent (see
	// grpcGetEvaluationsWithRetry). The retry window must outlast the
	// gateway's in-memory features cache TTL (1 minute by default).
	getEvaluationsRetryAttempts = 10
	getEvaluationsRetryInterval = 10 * time.Second
	// Feature-flag and segment-user writes reach the gateway through the batch
	// cacher and/or domain-event cache refresher, then through gateway L1 caches
	// (1 minute TTL by default). In CI the redis-stream redelivery cycle can
	// exceed one minute; see test/e2e/feature/segment_user_test.go and
	// test/e2e/holdout/main_test.go.
	gatewayCachePropagationTimeout = 150 * time.Second
)

var (
	webGatewayAddr                 = flag.String("web-gateway-addr", "", "Web gateway endpoint address")
	webGatewayPort                 = flag.Int("web-gateway-port", 443, "Web gateway endpoint port")
	webGatewayCert                 = flag.String("web-gateway-cert", "", "Web gateway crt file")
	apiKeyPath                     = flag.String("api-key", "", "Client SDK API key for api-gateway")
	apiKeyServerPath               = flag.String("api-key-server", "", "Server SDK API key for api-gateway")
	gatewayAddr                    = flag.String("gateway-addr", "", "Gateway endpoint address")
	gatewayPort                    = flag.Int("gateway-port", 443, "Gateway endpoint port")
	gatewayCert                    = flag.String("gateway-cert", "", "Gateway crt file")
	sysAdminAccessTokenPath        = flag.String("sys-admin-access-token", "", "System admin access token path")
	orgOwnerDefaultAccessTokenPath = flag.String("org-owner-default-access-token", "", "Organization admin access token path")
	orgOwnerE2EAccessTokenPath     = flag.String("org-owner-e2e-access-token", "", "Organization admin (e2e org) access token path")
	envEditorAccessTokenPath       = flag.String("env-editor-access-token", "", "Environment editor access token path")
	envViewerAccessTokenPath       = flag.String("env-viewer-access-token", "", "Environment viewer access token path")
	environmentID                  = flag.String("environment-id", "", "Environment id")
	organizationID                 = flag.String("organization-id", "", "Organization ID")
	testID                         = flag.String("test-id", "", "test ID")
)

func TestAPIKey(t *testing.T) {
	t.Parallel()
	creds, err := gatewayclient.NewPerRPCCredentials("testdata/invalid-apikey")
	if err != nil {
		t.Fatal("Failed to create RPC credentials:", err)
	}
	c, err := gatewayclient.NewClient(
		fmt.Sprintf("%s:%d", *gatewayAddr, *gatewayPort),
		*gatewayCert,
		rpcclient.WithPerRPCCredentials(creds),
		rpcclient.WithDialTimeout(timeout),
		rpcclient.WithBlock(),
	)
	if err != nil {
		t.Fatal("Failed to create gateway client:", err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req := &gatewayproto.GetEvaluationsRequest{
		Tag:  "tag",
		User: &userproto.User{Id: "userID"},
	}
	response, err := c.GetEvaluations(ctx, req)
	assert.Nil(t, response)
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("not ok")
	}
	assert.Equal(t, st.Code(), codes.PermissionDenied)
}

func TestGrpcGetFeatureFlags(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	// Feature 1
	featureID1 := newFeatureID(t, uuid)
	req1 := createFeatureWithTag(t, tag, featureID1)

	// Feature 2
	uuid = newUUID(t)
	featureID2 := newFeatureID(t, uuid)
	req2 := createFeature(t, client, newCreateFeatureReq(featureID2))

	// Feature 3
	uuid = newUUID(t)
	featureID3 := newFeatureID(t, uuid)
	req3 := createFeatureWithTag(t, tag, featureID3)

	// Poll until all 3 features are visible (no tag)
	var response *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		response = grpcGetFeatureFlags(t, "", "", 0)
		return findFeatureByID(t, req1.Id, response.Features) &&
			findFeatureByID(t, req2.Id, response.Features) &&
			findFeatureByID(t, req3.Id, response.Features)
	}, 30*time.Second, 2*time.Second, "all 3 features should be visible")

	assert.NotEmpty(t, response.FeatureFlagsId)
	assert.True(t, len(response.Features) >= 3)
	assert.Equal(t, 0, len(response.ArchivedFeatureFlagIds))
	assert.True(t, response.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.True(t, response.ForceUpdate)

	// Poll until both tagged features are visible
	require.Eventually(t, func() bool {
		response = grpcGetFeatureFlags(t, tag, "", 0)
		return len(response.Features) == 2 &&
			findFeatureByID(t, req1.Id, response.Features) &&
			findFeatureByID(t, req3.Id, response.Features)
	}, 30*time.Second, 2*time.Second, "both tagged features should be visible")

	assert.NotEmpty(t, response.FeatureFlagsId)
	assert.Equal(t, 0, len(response.ArchivedFeatureFlagIds))
	assert.True(t, response.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.True(t, response.ForceUpdate)

	// Re-fetch fresh baseline to minimize race window with parallel tests
	// that may update the feature flag cache between calls.
	var ffid string
	var noneResponse *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		baseline := grpcGetFeatureFlags(t, tag, "", 0)
		ffid = baseline.FeatureFlagsId
		noneResponse = grpcGetFeatureFlags(t, tag, ffid, baseline.RequestedAt)
		return len(noneResponse.Features) == 0
	}, 30*time.Second, 2*time.Second, "cache should stabilize for same featuresId")
	assert.Equal(t, ffid, noneResponse.FeatureFlagsId)
	assert.Equal(t, 0, len(noneResponse.ArchivedFeatureFlagIds))
	assert.False(t, noneResponse.ForceUpdate)

	// Mismatched FeatureFlagsId with a recent RequestedAt: the diff filter
	// (`UpdatedAt >= RequestedAt - featureFlagDiffGracePeriod`, default 10m)
	// re-includes both flags because they were created within the grace
	// window. This is a regular Diff response (ForceUpdate=false) — not the
	// empty-diff ForceUpdate fallback, which only fires when even the
	// grace-widened filter excludes every flag.
	var diffResponse *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		baseline := grpcGetFeatureFlags(t, tag, "", 0)
		ffid = baseline.FeatureFlagsId
		diffResponse = grpcGetFeatureFlags(t, tag, "random-id", baseline.RequestedAt)
		return len(diffResponse.Features) == 2 &&
			findFeatureByID(t, req1.Id, diffResponse.Features) &&
			findFeatureByID(t, req3.Id, diffResponse.Features) &&
			!diffResponse.ForceUpdate
	}, 30*time.Second, 2*time.Second, "cache should stabilize for different featuresId")
	assert.Equal(t, ffid, diffResponse.FeatureFlagsId)
	assert.Equal(t, 0, len(diffResponse.ArchivedFeatureFlagIds))
	assert.True(t, diffResponse.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.False(t, diffResponse.ForceUpdate)
}

func TestGrpcGetFeatureFlagsWithArchivedIDs(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	// Feature 1
	featureID1 := newFeatureID(t, uuid)
	req1 := createFeatureWithTag(t, tag, featureID1)

	// Feature 2
	uuid = newUUID(t)
	featureID2 := newFeatureID(t, uuid)
	createFeature(t, client, newCreateFeatureReq(featureID2))

	// Feature 3
	uuid = newUUID(t)
	featureID3 := newFeatureID(t, uuid)
	req3 := createFeatureWithTag(t, tag, featureID3)

	// Poll until both tagged features are visible
	var response *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		response = grpcGetFeatureFlags(t, tag, "", 0)
		return len(response.Features) == 2 &&
			findFeatureByID(t, req1.Id, response.Features) &&
			findFeatureByID(t, req3.Id, response.Features)
	}, 30*time.Second, 2*time.Second, "both tagged features should be visible")

	assert.NotEmpty(t, response.FeatureFlagsId)
	assert.Equal(t, 0, len(response.ArchivedFeatureFlagIds))
	assert.True(t, response.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.True(t, response.ForceUpdate)

	// Archive feature
	archiveFeature(t, req1.Id, client)

	// Update feature flag cache
	updateFeatueFlagCache(t)

	// Poll until the archived flag appears in the Diff response
	requestFFID := response.FeatureFlagsId
	prevRequestedAt := response.RequestedAt
	var diffResp *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		diffResp = grpcGetFeatureFlags(t, tag, requestFFID, prevRequestedAt)
		return requestFFID != diffResp.FeatureFlagsId && len(diffResp.ArchivedFeatureFlagIds) > 0
	}, 30*time.Second, 2*time.Second, "archived flag should appear in the diff response")

	// With >= filter, features created in the same second as the previous
	// response's RequestedAt may also be included (harmless re-send).
	assert.True(t, len(diffResp.ArchivedFeatureFlagIds) >= 1, "at least the archived flag should be present")
	assert.True(t, diffResp.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.False(t, diffResp.ForceUpdate)
	foundArchived := false
	for _, id := range diffResp.ArchivedFeatureFlagIds {
		if id == req1.Id {
			foundArchived = true
		}
	}
	assert.True(t, foundArchived, "archived feature should be in ArchivedFeatureFlagIds")
}

func TestGrpcGetFeatureFlagsWithRequestedAt(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	// Feature 1
	featureID1 := newFeatureID(t, uuid)
	req1 := createFeatureWithTag(t, tag, featureID1)

	// Feature 2
	uuid = newUUID(t)
	featureID2 := newFeatureID(t, uuid)
	createFeature(t, client, newCreateFeatureReq(featureID2))

	// Feature 3
	uuid = newUUID(t)
	featureID3 := newFeatureID(t, uuid)
	req3 := createFeatureWithTag(t, tag, featureID3)

	// Poll until both tagged features are visible
	var response *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		response = grpcGetFeatureFlags(t, tag, "", 0)
		return len(response.Features) == 2 &&
			findFeatureByID(t, req1.Id, response.Features) &&
			findFeatureByID(t, req3.Id, response.Features)
	}, 30*time.Second, 2*time.Second, "both tagged features should be visible")

	assert.NotEmpty(t, response.FeatureFlagsId)
	assert.Equal(t, 0, len(response.ArchivedFeatureFlagIds))
	assert.True(t, response.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.True(t, response.ForceUpdate)

	// Create another Flag
	// Feature 4
	uuid = newUUID(t)
	featureID4 := newFeatureID(t, uuid)
	req4 := createFeatureWithTag(t, tag, featureID4)

	// Poll until the cache has propagated and the new feature appears in the Diff response.
	requestFFID := response.FeatureFlagsId
	prevRequestedAt := response.RequestedAt
	var diffResp *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		diffResp = grpcGetFeatureFlags(t, tag, requestFFID, prevRequestedAt)
		return requestFFID != diffResp.FeatureFlagsId && len(diffResp.Features) > 0
	}, 30*time.Second, 2*time.Second, "feature flag 4 should appear in the diff response")

	// With >= filter, features created in the same second as the previous
	// response's RequestedAt may also be included (harmless re-send).
	assert.True(t, len(diffResp.Features) >= 1, "at least feature 4 should be in the diff")
	assert.Equal(t, 0, len(diffResp.ArchivedFeatureFlagIds))
	assert.True(t, diffResp.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.False(t, diffResp.ForceUpdate)
	assert.True(t, findFeatureByID(t, req4.Id, diffResp.Features))
}

func TestGrpcGetFeatureFlagsWithRequestedAt31daysAgo(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	// Feature 1
	featureID1 := newFeatureID(t, uuid)
	req1 := createFeatureWithTag(t, tag, featureID1)

	// Feature 2
	uuid = newUUID(t)
	featureID2 := newFeatureID(t, uuid)
	createFeature(t, client, newCreateFeatureReq(featureID2))

	// Feature 3
	uuid = newUUID(t)
	featureID3 := newFeatureID(t, uuid)
	req3 := createFeatureWithTag(t, tag, featureID3)

	// Poll until both tagged features are visible with random id and old requested at (31 days ago → "All")
	requestFFID := "random-id"
	requestedAt := time.Now().Add(-31 * 24 * time.Hour).Unix()
	var response *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		response = grpcGetFeatureFlags(t, tag, requestFFID, requestedAt)
		return len(response.Features) == 2 &&
			findFeatureByID(t, req1.Id, response.Features) &&
			findFeatureByID(t, req3.Id, response.Features)
	}, 30*time.Second, 2*time.Second, "both tagged features should be visible with old requested at")

	assert.True(t, requestFFID != response.FeatureFlagsId)
	assert.Equal(t, 0, len(response.ArchivedFeatureFlagIds))
	assert.True(t, response.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.True(t, response.ForceUpdate)
}

// TestGrpcGetFeatureFlagsPartialDiffTrap verifies the grace window fix for
// the partial-diff trap, the production failure mode where SOME flags pass
// the diff filter (keeping the diff non-empty so the ForceUpdate fallback
// does NOT fire) while OTHER flags are silently dropped because the SDK's
// RequestedAt cursor has advanced past their UpdatedAt under L2
// propagation lag.
//
// Setup recreates the trap deterministically:
//  1. Create flag A → A.UpdatedAt = T_A.
//  2. Anchor RequestedAt = T_req between T_A and T_B (T_A < T_req < T_B).
//  3. Create flag B → B.UpdatedAt = T_B.
//  4. Send a Diff request with random ffID + RequestedAt = T_req.
//
// Without the grace window:
//   - A: UpdatedAt < RequestedAt → EXCLUDED
//   - B: UpdatedAt >= RequestedAt → INCLUDED
//   - updatedFeatures = [B] → non-empty → empty-diff fallback NOT triggered
//   - SDK silently misses A (trap).
//
// With the grace window (default 10m, sized to the test's few-second gap):
//   - A: UpdatedAt >= RequestedAt - 10m → INCLUDED
//   - B: UpdatedAt >= RequestedAt - 10m → INCLUDED
//   - SDK reconciles both flags in a regular Diff (ForceUpdate=false).
func TestGrpcGetFeatureFlagsPartialDiffTrap(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()

	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)

	// Create flag A and ensure it is cached.
	featureIDA := newFeatureID(t, uuid)
	reqA := createFeatureWithTag(t, tag, featureIDA)

	// Derive simulatedRequestedAt from flag A's server-side UpdatedAt
	// rather than the test runner's time.Now(). This avoids client/server
	// clock skew: if the runner's clock were ahead of the API server, a
	// time.Now()-based RequestedAt could trigger the future-RequestedAt
	// "All" path (ForceUpdate=true) instead of the Diff path under test.
	var simulatedRequestedAt int64
	require.Eventually(t, func() bool {
		resp := grpcGetFeatureFlags(t, tag, "", 0)
		for _, f := range resp.Features {
			if f.Id == reqA.Id {
				// +1 places RequestedAt strictly after A.UpdatedAt so A
				// is filtered out without the grace window.
				simulatedRequestedAt = f.UpdatedAt + 1
				return true
			}
		}
		return false
	}, 30*time.Second, 2*time.Second, "flag A should be visible to derive UpdatedAt")

	// Sleep so flag B's UpdatedAt is strictly greater than
	// simulatedRequestedAt (1-second UpdatedAt resolution + safety margin).
	time.Sleep(2 * time.Second)

	// Create flag B and ensure it is cached.
	uuid2 := newUUID(t)
	featureIDB := newFeatureID(t, uuid2)
	reqB := createFeatureWithTag(t, tag, featureIDB)

	// Wait until both flags are visible via the gateway (cache propagated).
	require.Eventually(t, func() bool {
		baseline := grpcGetFeatureFlags(t, tag, "", 0)
		return findFeatureByID(t, reqA.Id, baseline.Features) &&
			findFeatureByID(t, reqB.Id, baseline.Features)
	}, 30*time.Second, 2*time.Second, "both flags A and B should be visible after cache propagation")

	// Diff request that recreates the partial-diff trap:
	//   - random ffID (mismatched → Diff path)
	//   - RequestedAt = T_req, between A.UpdatedAt and B.UpdatedAt
	// The grace window must re-include A even though A.UpdatedAt < T_req,
	// otherwise A would be silently dropped (B alone keeps the diff
	// non-empty, sidestepping the empty-diff ForceUpdate fallback).
	var diffResp *gatewayproto.GetFeatureFlagsResponse
	require.Eventually(t, func() bool {
		diffResp = grpcGetFeatureFlags(t, tag, "random-id", simulatedRequestedAt)
		return len(diffResp.Features) == 2 &&
			findFeatureByID(t, reqA.Id, diffResp.Features) &&
			findFeatureByID(t, reqB.Id, diffResp.Features)
	}, 30*time.Second, 2*time.Second,
		"grace window should re-include flag A (UpdatedAt < RequestedAt) "+
			"alongside flag B (UpdatedAt >= RequestedAt), so the SDK does "+
			"not silently lose A to the partial-diff trap")

	// This is the regular Diff path with grace re-inclusion, NOT the
	// empty-diff fallback (which would set ForceUpdate=true). Verifying
	// ForceUpdate=false ensures the grace window — not the fallback —
	// is what recovered flag A.
	assert.False(t, diffResp.ForceUpdate,
		"grace re-includes flags within the window; the empty-diff fallback should NOT fire here")
	assert.Equal(t, 0, len(diffResp.ArchivedFeatureFlagIds))
	assert.True(t, diffResp.RequestedAt >= time.Now().Add(-30*time.Second).Unix())
	assert.NotEqual(t, "random-id", diffResp.FeatureFlagsId,
		"server returns the actual current FeatureFlagsId, not the SDK-supplied one")
}

func findFeatureByID(t *testing.T, id string, features []*featureproto.Feature) bool {
	t.Helper()
	for _, f := range features {
		if id == f.Id {
			return true
		}
	}
	return false
}

func TestGrpcGetEvaluationsFeatureFlagEnabled(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	req := createFeatureWithTag(t, tag, featureID)
	eval := requireGatewayEvaluation(
		t, tag, userID, featureID,
		featureproto.Reason_DEFAULT, req.Variations[0].Value,
	)
	assert.Equal(t, req.Variations[0].Name, eval.VariationName)
	assert.Equal(t, "", eval.Variation.Description)
}

func TestGrpcGetEvaluationsFeatureFlagDisabled(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	req := newCreateFeatureReq(featureID)
	createFeature(t, client, req)
	addTag(t, tag, featureID, client)
	// Update feature flag cache
	updateFeatueFlagCache(t)

	eval := requireGatewayEvaluation(
		t, tag, userID, featureID,
		featureproto.Reason_OFF_VARIATION, req.Variations[1].Value,
	)
	assert.Equal(t, req.Variations[1].Name, eval.VariationName)
	assert.Equal(t, "", eval.Variation.Description)
}

// TestGrpcGetEvaluationsRuleBasedSegment verifies the whole rule-based
// segment flow through the gateway: a segment with mixed membership — an
// included-user list AND a rule on a user attribute — referenced by a
// feature flag rule. A user belongs to the segment when it is in the list
// OR matches the rule.
func TestGrpcGetEvaluationsRuleBasedSegment(t *testing.T) {
	t.Parallel()
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	featureID := newFeatureID(t, uuid)

	// Segment with a rule on a user attribute.
	attributeValue := fmt.Sprintf("%s-plan-%s", prefixTestName, uuid)
	segmentName := fmt.Sprintf("%s-segment-%s", prefixTestName, uuid)
	if *testID != "" {
		segmentName = fmt.Sprintf("%s-%s-segment-%s", prefixTestName, *testID, uuid)
	}
	segmentRes, err := featureClient.CreateSegment(ctx, &featureproto.CreateSegmentRequest{
		EnvironmentId: *environmentID,
		Name:          segmentName,
		Description:   "e2e-test-gateway-rule-based-segment",
		Rules: []*featureproto.Rule{
			{
				Clauses: []*featureproto.Clause{
					{
						Attribute: "plan",
						Operator:  featureproto.Clause_EQUALS,
						Values:    []string{attributeValue},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Mixed membership: also upload a user to the segment's include list.
	// The upload must complete before the first evaluation so the gateway
	// caches the complete segment state (user list + rules) on first fetch.
	listedUserID := newUserID(t, fmt.Sprintf("listed-%s", uuid))
	uploadSegmentUsersAndWait(t, featureClient, segmentRes.Segment.Id, []string{listedUserID})

	// Feature with a rule targeting the segment: matched users get variation B.
	req := newCreateFeatureReq(featureID)
	createFeature(t, featureClient, req)
	addTag(t, tag, featureID, featureClient)
	feature := getFeature(t, featureID, featureClient)
	addSegmentRule(t, featureID, feature.Variations[1].Id, segmentRes.Segment.Id, featureClient)
	enableFeature(t, featureID, featureClient)
	updateFeatueFlagCache(t)

	// A user whose attribute matches the segment rule gets variation B.
	requireGatewayEvaluationWithUser(t, tag, &userproto.User{
		Id:   newUserID(t, uuid),
		Data: map[string]string{"plan": attributeValue},
	}, featureID, featureproto.Reason_RULE, req.Variations[1].Value)

	// The listed user gets variation B even though
	// its attributes do not match the segment rule.
	requireGatewayEvaluationWithUser(t, tag, &userproto.User{
		Id: listedUserID,
	}, featureID, featureproto.Reason_RULE, req.Variations[1].Value)

	// A user neither listed nor matching the rule is not in the segment
	// and gets the default variation A.
	requireGatewayEvaluationWithUser(t, tag, &userproto.User{
		Id: newUserID(t, newUUID(t)),
	}, featureID, featureproto.Reason_DEFAULT, req.Variations[0].Value)
}

// TestGrpcGetSegmentUsersRuleBasedSegment covers the server SDK sync path:
// segment rules must be delivered through GetSegmentUsers, both in the
// full-state response and in the diff response after a rule update, so
// server SDKs can evaluate rule-based membership locally.
func TestGrpcGetSegmentUsersRuleBasedSegment(t *testing.T) {
	t.Parallel()
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	featureID := newFeatureID(t, uuid)

	// Segment with a rule on a user attribute.
	attributeValue := fmt.Sprintf("%s-plan-%s", prefixTestName, uuid)
	segmentName := fmt.Sprintf("%s-segment-%s", prefixTestName, uuid)
	if *testID != "" {
		segmentName = fmt.Sprintf("%s-%s-segment-%s", prefixTestName, *testID, uuid)
	}
	segmentRes, err := featureClient.CreateSegment(ctx, &featureproto.CreateSegmentRequest{
		EnvironmentId: *environmentID,
		Name:          segmentName,
		Description:   "e2e-test-gateway-get-segment-users-rule-based-segment",
		Rules: []*featureproto.Rule{
			{
				Clauses: []*featureproto.Clause{
					{
						Attribute: "plan",
						Operator:  featureproto.Clause_EQUALS,
						Values:    []string{attributeValue},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// The segment must be referenced by a flag to be considered in use
	// and returned by GetSegmentUsers.
	req := newCreateFeatureReq(featureID)
	createFeature(t, featureClient, req)
	addTag(t, tag, featureID, featureClient)
	feature := getFeature(t, featureID, featureClient)
	addSegmentRule(t, featureID, feature.Variations[1].Id, segmentRes.Segment.Id, featureClient)
	enableFeature(t, featureID, featureClient)
	updateFeatueFlagCache(t)

	// Full-state sync (requestedAt = 0): the segment must be delivered
	// with its rules.
	var fullRes *gatewayproto.GetSegmentUsersResponse
	var segmentUsers *featureproto.SegmentUsers
	require.Eventually(t, func() bool {
		fullRes = grpcGetSegmentUsers(t, nil, 0)
		segmentUsers = findSegmentUsers(fullRes.SegmentUsers, segmentRes.Segment.Id)
		return segmentUsers != nil
	}, 30*time.Second, 2*time.Second, "segment should be delivered by GetSegmentUsers")
	assert.True(t, fullRes.ForceUpdate)
	require.Len(t, segmentUsers.Rules, 1)
	require.Len(t, segmentUsers.Rules[0].Clauses, 1)
	clause := segmentUsers.Rules[0].Clauses[0]
	assert.Equal(t, "plan", clause.Attribute)
	assert.Equal(t, featureproto.Clause_EQUALS, clause.Operator)
	assert.Equal(t, []string{attributeValue}, clause.Values)
	assert.NotZero(t, segmentUsers.UpdatedAt)

	// A rule change must show up in the diff sync so running server SDKs
	// converge without a full refresh.
	newAttributeValue := fmt.Sprintf("%s-plan-updated-%s", prefixTestName, uuid)
	_, err = featureClient.UpdateSegment(ctx, &featureproto.UpdateSegmentRequest{
		Id:            segmentRes.Segment.Id,
		EnvironmentId: *environmentID,
		Rules: &featureproto.RuleListValue{
			Values: []*featureproto.Rule{
				{
					Clauses: []*featureproto.Clause{
						{
							Attribute: "plan",
							Operator:  featureproto.Clause_EQUALS,
							Values:    []string{newAttributeValue},
						},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitForSegmentRuleClauseValue(t, featureClient, segmentRes.Segment.Id, newAttributeValue)
	require.Eventually(t, func() bool {
		diffRes := grpcGetSegmentUsers(t, []string{segmentRes.Segment.Id}, fullRes.RequestedAt)
		su := findSegmentUsers(diffRes.SegmentUsers, segmentRes.Segment.Id)
		if su == nil || len(su.Rules) != 1 || len(su.Rules[0].Clauses) != 1 {
			return false
		}
		values := su.Rules[0].Clauses[0].Values
		return len(values) == 1 && values[0] == newAttributeValue
	}, gatewayCachePropagationTimeout, 2*time.Second, "updated segment rules should be delivered through the diff sync")
}

func TestGrpcGetEvaluationsFullState(t *testing.T) {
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
	req := &gatewayproto.GetEvaluationsRequest{
		Tag:  tag,
		User: &userproto.User{Id: userID},
	}
	response := requireGatewayEvaluationsResponse(t, req, func(res *gatewayproto.GetEvaluationsResponse) bool {
		return res.State == featureproto.UserEvaluations_FULL &&
			res.Evaluations != nil &&
			len(res.Evaluations.Evaluations) >= 2
	}, "tagged features should appear in full-state GetEvaluations")
	assert.Equal(t, featureproto.UserEvaluations_FULL, response.State)
}

func TestGrpcGetEvaluationsByEvaluatedAt(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	fc := newFeatureClient(t)
	defer fc.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	// Read feature 1's server-side UpdatedAt so prevEvalAt can be anchored
	// to the server clock, independent of any client/server clock skew.
	feature1UpdatedAt := getFeature(t, featureID, fc).UpdatedAt
	time.Sleep(3 * time.Second) // ensure feature 2's UpdatedAt > feature 1's
	featureID2 := newFeatureID(t, newUUID(t))
	req := createFeatureWithTag(t, tag, featureID2)
	// Place prevEvalAt so the server-side diff filter
	//   feature.UpdatedAt > evaluatedAt - evaluatedAtGracePeriodSeconds
	// lands strictly between the two features:
	//   adjusted = feature1.UpdatedAt + 1
	//     feature 1: UpdatedAt > adjusted is false -> EXCLUDED
	//     feature 2: UpdatedAt > adjusted is true  -> INCLUDED
	// This keeps the "older feature is filtered out" assertion meaningful
	// even with the wider featureFlagDiffGracePeriod (10 min by default).
	prevEvalAt := feature1UpdatedAt + evaluatedAtGracePeriodSeconds + 1
	evalReq := evaluationsByEvaluatedAtRequest(tag, userID, "userEvaluationsID", prevEvalAt, false)
	response := requireGatewayEvaluationsResponse(t, evalReq, func(res *gatewayproto.GetEvaluationsResponse) bool {
		if res.Evaluations == nil || len(res.Evaluations.Evaluations) == 0 {
			return false
		}
		if contains(res.Evaluations.Evaluations, featureID) {
			return false
		}
		if !contains(res.Evaluations.Evaluations, featureID2) {
			return false
		}
		eval, err := findFeature(res.Evaluations.Evaluations, featureID2)
		if err != nil {
			return false
		}
		return eval.VariationValue == req.Variations[0].Value && !res.Evaluations.ForceUpdate
	}, "evaluated-at diff should include only feature %s", featureID2)
	eval, err := findFeature(response.Evaluations.Evaluations, featureID2)
	if err != nil {
		t.Fatalf("Failed to find evaluation. Error: %v", err)
	}
	reqVariation := req.Variations[0]
	variationValue := eval.VariationValue
	if variationValue != reqVariation.Value {
		t.Fatalf("Variation value doesn't match. Expected: %s, actual: %s", variationValue, reqVariation.Value)
	}
	variationName := eval.VariationName
	if variationName != reqVariation.Name {
		t.Fatalf("Variation name doesn't match. Expected: %s, actual: %s", variationName, reqVariation.Name)
	}
	valueDescription := eval.Variation.Description
	if valueDescription != "" {
		t.Fatalf("Variation description is not empty. Actual: %s", valueDescription)
	}
}

func TestGrpcGetEvaluationsByEvaluatedAtIncludingArchivedFeature(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	fc := newFeatureClient(t)
	defer fc.Close()

	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	req := newCreateFeatureReq(featureID)
	createFeature(t, fc, req)
	addTag(t, tag, featureID, fc)
	enableFeature(t, featureID, fc)
	archiveFeature(t, featureID, fc)
	// Capture feature 1's post-archive UpdatedAt so prevEvalAt can be
	// anchored to the server clock (see comment in
	// TestGrpcGetEvaluationsByEvaluatedAt for details).
	feature1UpdatedAt := getFeature(t, featureID, fc).UpdatedAt
	time.Sleep(3 * time.Second) // ensure feature 2's UpdatedAt > feature 1's

	uuid2 := newUUID(t)
	featureID2 := newFeatureID(t, uuid2)
	req2 := newCreateFeatureReq(featureID2)
	createFeature(t, fc, req2)
	addTag(t, tag, featureID2, fc)
	enableFeature(t, featureID2, fc)
	archiveFeature(t, featureID2, fc)

	// Update feature flag cache
	updateFeatueFlagCache(t)

	// adjusted = feature1.UpdatedAt + 1, so feature 1 is excluded and
	// feature 2 (created >=3s later) is included by the diff filter
	// even with the wider featureFlagDiffGracePeriod (10 min default).
	prevEvalAt := feature1UpdatedAt + evaluatedAtGracePeriodSeconds + 1
	evalReq := evaluationsByEvaluatedAtRequest(tag, userID, "userEvaluationsID", prevEvalAt, false)
	response := requireGatewayEvaluationsResponse(t, evalReq, func(res *gatewayproto.GetEvaluationsResponse) bool {
		if res.Evaluations == nil || len(res.Evaluations.ArchivedFeatureIds) == 0 {
			return false
		}
		hasOlder, hasNewer := false, false
		for _, archivedID := range res.Evaluations.ArchivedFeatureIds {
			if archivedID == featureID {
				hasOlder = true
			}
			if archivedID == featureID2 {
				hasNewer = true
			}
		}
		return !hasOlder && hasNewer && !res.Evaluations.ForceUpdate
	}, "evaluated-at diff archived list should include only %s", featureID2)
	assert.NotEmpty(t, response.Evaluations.ArchivedFeatureIds)
}

func TestGrpcGetEvaluationsByUserAttributesUpdated(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	fc := newFeatureClient(t)
	defer fc.Close()
	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	// Anchor prevEvalAt to feature 1's server-side UpdatedAt so the diff
	// filter excludes feature 1 regardless of the configured
	// featureFlagDiffGracePeriod (see TestGrpcGetEvaluationsByEvaluatedAt
	// for the full explanation). With userAttributesUpdated=true the
	// server still excludes flags that (a) fall outside the grace window
	// and (b) have no rules, so feature 1 (no rules) must be dropped.
	feature1UpdatedAt := getFeature(t, featureID, fc).UpdatedAt
	time.Sleep(3 * time.Second) // ensure feature 2's UpdatedAt > feature 1's
	featureID2 := newFeatureID(t, newUUID(t))
	createFeatureWithRule(t, tag, featureID2)
	prevEvalAt := feature1UpdatedAt + evaluatedAtGracePeriodSeconds + 1
	evalReq := evaluationsByEvaluatedAtRequest(tag, userID, "userEvaluationsID", prevEvalAt, true)
	requireGatewayEvaluationsResponse(t, evalReq, func(res *gatewayproto.GetEvaluationsResponse) bool {
		if res.State != featureproto.UserEvaluations_FULL ||
			res.Evaluations == nil || len(res.Evaluations.Evaluations) == 0 {
			return false
		}
		if contains(res.Evaluations.Evaluations, featureID) {
			return false
		}
		if !contains(res.Evaluations.Evaluations, featureID2) {
			return false
		}
		return !res.Evaluations.ForceUpdate
	}, "user-attributes-updated diff should include only rule-based feature %s", featureID2)
}

func TestGrpcGetEvaluationsWithPreviousEvaluation31daysAgo(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	uuid := newUUID(t)
	userID := newUserID(t, uuid)
	prevEvalAt := time.Now().Add(-31 * 24 * time.Hour).Unix()
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	updateFeatueFlagCache(t)
	evalReq := evaluationsByEvaluatedAtRequest(tag, userID, "userEvaluationsID", prevEvalAt, false)
	response := requireGatewayEvaluationsResponse(t, evalReq, func(res *gatewayproto.GetEvaluationsResponse) bool {
		return res.Evaluations != nil && res.Evaluations.ForceUpdate
	}, "stale evaluatedAt should force a full update")
	assert.True(t, response.Evaluations.ForceUpdate)
}

func TestGrpcGetEvaluationsWithEvaluatedAtIsZero(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	uuid := newUUID(t)
	userID := newUserID(t, uuid)
	var prevEvalAt int64 = 0
	userEvaluationsID := ""
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	updateFeatueFlagCache(t)
	evalReq := evaluationsByEvaluatedAtRequest(tag, userID, userEvaluationsID, prevEvalAt, false)
	response := requireGatewayEvaluationsResponse(t, evalReq, func(res *gatewayproto.GetEvaluationsResponse) bool {
		return res.Evaluations != nil && res.Evaluations.ForceUpdate
	}, "evaluatedAt zero should force a full update")
	assert.True(t, response.Evaluations.ForceUpdate)
}

func TestGrpcGetEvaluationsWithEmptyUserEvaluationsID(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	uuid := newUUID(t)
	userID := newUserID(t, uuid)
	prevEvalAt := time.Now().Add(-1 * time.Second).Unix()
	userEvaluationsID := ""
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	updateFeatueFlagCache(t)
	evalReq := evaluationsByEvaluatedAtRequest(tag, userID, userEvaluationsID, prevEvalAt, false)
	response := requireGatewayEvaluationsResponse(t, evalReq, func(res *gatewayproto.GetEvaluationsResponse) bool {
		return res.Evaluations != nil && res.Evaluations.ForceUpdate
	}, "empty user evaluations id should force a full update")
	assert.True(t, response.Evaluations.ForceUpdate)
}

func TestGrpcGetEvaluationsWithoutTag(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	uuid := newUUID(t)
	userID := newUserID(t, uuid)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)
	uuid2 := newUUID(t)
	tag2 := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid2)
	featureID2 := newFeatureID(t, uuid2)
	createFeatureWithTag(t, tag2, featureID2)

	prevEvalAt := time.Now().Add(-5 * time.Minute).Unix()
	evalReq := evaluationsByEvaluatedAtRequest("", userID, "userEvaluationsID", prevEvalAt, false)
	requireGatewayEvaluationsResponse(t, evalReq, func(res *gatewayproto.GetEvaluationsResponse) bool {
		if res.Evaluations == nil || len(res.Evaluations.Evaluations) == 0 {
			return false
		}
		return contains(res.Evaluations.Evaluations, featureID) &&
			contains(res.Evaluations.Evaluations, featureID2) &&
			!res.Evaluations.ForceUpdate
	}, "untagged GetEvaluations should list features from every tag")
}

func TestGrpcGetEvaluation(t *testing.T) {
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
	response := grpcGetEvaluation(t, tag, featureID2, userID)
	if response.Evaluation == nil {
		t.Fatal("Evaluation field is nil")
	}
	targetFeatureID := response.Evaluation.FeatureId
	if targetFeatureID != featureID2 {
		t.Fatalf("Wrong feature id. Expected: %s, actual: %s", featureID2, targetFeatureID)
	}
}

func TestGrpcGetEvaluationWithYAMLVariation(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	client := newFeatureClient(t)
	defer client.Close()

	uuid := newUUID(t)
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)

	// Create a feature with YAML variation type
	// Note: Feature_YAML (value 4) is not yet in the proto enum definition,
	// so we use the numeric value directly until the proto is updated
	req := &featureproto.CreateFeatureRequest{
		Id:            featureID,
		Name:          featureID,
		Description:   "e2e-test-yaml-feature",
		VariationType: featureproto.Feature_VariationType(4), // YAML type
		Variations: []*featureproto.Variation{
			{
				Value: `# Configuration A
app:
  name: MyApp
  version: 1.0.0
  # Feature flags
  features:
    - login # Login information
    - signup
  settings:
    timeout: 30
    retries: 3`,
				Name:        "YAML Variation A",
				Description: "YAML config A",
			},
			{
				Value: `# Configuration B
app:
  name: MyApp
  version: 2.0.0 # version
  settings:
    timeout: 60
    retries: 5`,
				Name:        "YAML Variation B",
				Description: "YAML config B",
			},
		},
		Tags:                     []string{tag},
		DefaultOnVariationIndex:  &wrapperspb.Int32Value{Value: int32(0)},
		DefaultOffVariationIndex: &wrapperspb.Int32Value{Value: int32(1)},
		EnvironmentId:            *environmentID,
	}

	createFeature(t, client, req)
	enableFeature(t, featureID, client)
	updateFeatueFlagCache(t)

	// Get evaluation using GetEvaluation API
	response := grpcGetEvaluation(t, tag, featureID, userID)

	// Verify evaluation exists
	if response.Evaluation == nil {
		t.Fatal("Evaluation field is nil")
	}

	// Verify feature ID matches
	if response.Evaluation.FeatureId != featureID {
		t.Fatalf("Wrong feature id. Expected: %s, actual: %s", featureID, response.Evaluation.FeatureId)
	}

	// Verify the variation value is converted to JSON
	variationValue := response.Evaluation.VariationValue
	if variationValue == "" {
		t.Fatal("VariationValue is empty")
	}

	// Verify it's valid JSON (not YAML)
	var jsonData map[string]interface{}
	if err := json.Unmarshal([]byte(variationValue), &jsonData); err != nil {
		t.Fatalf("VariationValue is not valid JSON: %v. Value: %s", err, variationValue)
	}

	// Verify JSON structure matches expected YAML conversion
	if _, ok := jsonData["app"]; !ok {
		t.Fatal("JSON should contain 'app' key from YAML")
	}

	app, ok := jsonData["app"].(map[string]interface{})
	if !ok {
		t.Fatal("'app' should be an object")
	}

	if app["name"] != "MyApp" {
		t.Fatalf("app.name should be 'MyApp', got: %v", app["name"])
	}

	if app["version"] != "1.0.0" {
		t.Fatalf("app.version should be '1.0.0', got: %v", app["version"])
	}

	// Verify nested objects and arrays are converted correctly
	if _, ok := app["features"]; !ok {
		t.Fatal("app should contain 'features' array")
	}

	features, ok := app["features"].([]interface{})
	if !ok {
		t.Fatal("'features' should be an array")
	}

	if len(features) != 2 {
		t.Fatalf("features array should have 2 items, got: %d", len(features))
	}

	if features[0] != "login" || features[1] != "signup" {
		t.Fatalf("features array values incorrect. Expected: [login, signup], got: %v", features)
	}

	// Verify settings object
	if _, ok := app["settings"]; !ok {
		t.Fatal("app should contain 'settings' object")
	}

	settings, ok := app["settings"].(map[string]interface{})
	if !ok {
		t.Fatal("'settings' should be an object")
	}

	// Verify numbers are properly converted
	if timeout, ok := settings["timeout"].(float64); !ok || timeout != 30 {
		t.Fatalf("settings.timeout should be 30, got: %v", settings["timeout"])
	}

	if retries, ok := settings["retries"].(float64); !ok || retries != 3 {
		t.Fatalf("settings.retries should be 3, got: %v", settings["retries"])
	}

	// Verify YAML comments are stripped
	if strings.Contains(variationValue, "#") {
		t.Fatalf("JSON should not contain YAML comments. Value: %s", variationValue)
	}

	// Verify Variation.Value is also converted
	if response.Evaluation.Variation == nil {
		t.Fatal("Evaluation.Variation is nil")
	}

	if response.Evaluation.Variation.Value != variationValue {
		t.Fatalf("Variation.Value should match VariationValue. Expected: %s, Got: %s",
			variationValue, response.Evaluation.Variation.Value)
	}
}

func TestGrpcRegisterEvents(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	// Evaluation Event
	evaluation, err := anypb.New(&eventproto.EvaluationEvent{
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
	// GoalEvent
	goal, err := anypb.New(&eventproto.GoalEvent{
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
	// InternalSDKErrorMetricsEvent
	internalSDKErr, err := anypb.New(&eventproto.InternalSdkErrorMetricsEvent{
		ApiId:  eventproto.ApiId_GET_EVALUATIONS,
		Labels: map[string]string{"tag": "IOS"},
	})
	if err != nil {
		t.Fatal(err)
	}
	metricsInternalSDK, err := anypb.New(&eventproto.MetricsEvent{
		Timestamp:  time.Now().Unix(),
		Event:      internalSDKErr,
		SdkVersion: "v0.0.1-e2e",
		SourceId:   eventproto.SourceId_IOS,
	})
	if err != nil {
		t.Fatal(err)
	}
	// BadRequestErrorMetricsEvent
	badRequestErr, err := anypb.New(&eventproto.BadRequestErrorMetricsEvent{
		ApiId:  eventproto.ApiId_REGISTER_EVENTS,
		Labels: map[string]string{"tag": "ANDROID"},
	})
	if err != nil {
		t.Fatal(err)
	}
	metricsBadRequest, err := anypb.New(&eventproto.MetricsEvent{
		Timestamp:  time.Now().Unix(),
		Event:      badRequestErr,
		SdkVersion: "v0.0.1-e2e",
		SourceId:   eventproto.SourceId_ANDROID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// SizeMetricsEvent
	size, err := anypb.New(&eventproto.SizeMetricsEvent{
		ApiId:    eventproto.ApiId_REGISTER_EVENTS,
		Labels:   map[string]string{"tag": "JAVASCRIPT"},
		SizeByte: 99,
	})
	if err != nil {
		t.Fatal(err)
	}
	metricsSize, err := anypb.New(&eventproto.MetricsEvent{
		Timestamp:  time.Now().Unix(),
		Event:      size,
		SdkVersion: "v0.0.1-e2e",
		SourceId:   eventproto.SourceId_JAVASCRIPT,
	})
	if err != nil {
		t.Fatal(err)
	}
	// LatencyMetricsEvent
	latency, err := anypb.New(&eventproto.LatencyMetricsEvent{
		ApiId:    eventproto.ApiId_REGISTER_EVENTS,
		Labels:   map[string]string{"tag": "GO_SERVER"},
		Duration: durationpb.New(time.Duration(99)),
	})
	if err != nil {
		t.Fatal(err)
	}
	metricsLatency, err := anypb.New(&eventproto.MetricsEvent{
		Timestamp:  time.Now().Unix(),
		Event:      latency,
		SdkVersion: "v0.0.1-e2e",
		SourceId:   eventproto.SourceId_GO_SERVER,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := &gatewayproto.RegisterEventsRequest{
		Events: []*eventproto.Event{
			{
				Id:    newUUID(t),
				Event: evaluation,
			},
			{
				Id:    newUUID(t),
				Event: goal,
			},
			{
				Id:    newUUID(t),
				Event: metricsInternalSDK,
			},
			{
				Id:    newUUID(t),
				Event: metricsBadRequest,
			},
			{
				Id:    newUUID(t),
				Event: metricsSize,
			},
			{
				Id:    newUUID(t),
				Event: metricsLatency,
			},
		},
	}
	response, err := c.RegisterEvents(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Errors) > 0 {
		t.Fatalf("Failed to register events. Error: %v", response.Errors)
	}
}

func TestRegisterEventsForMetricsEvent(t *testing.T) {
	t.Parallel()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	sdkVersion := "v0.0.1-e2e"
	apiIDs := []eventproto.ApiId{
		eventproto.ApiId_GET_EVALUATION,
		eventproto.ApiId_GET_EVALUATIONS,
		eventproto.ApiId_REGISTER_EVENTS,
	}
	sourceIds := []eventproto.SourceId{
		eventproto.SourceId_ANDROID,
		eventproto.SourceId_IOS,
		eventproto.SourceId_GO_SERVER,
		eventproto.SourceId_NODE_SERVER,
		eventproto.SourceId_JAVASCRIPT,
	}
	events := make([]*eventproto.Event, 0, 0)
	rand.Seed(time.Now().UnixNano())
	for _, apiID := range apiIDs {
		for _, sourceID := range sourceIds {
			// InternalSDKErrorMetricsEvent
			internalSDKErr, err := anypb.New(&eventproto.InternalSdkErrorMetricsEvent{
				ApiId:  apiID,
				Labels: map[string]string{"tag": sourceID.String()},
			})
			if err != nil {
				t.Fatal(err)
			}
			metricsInternalSDK, err := anypb.New(&eventproto.MetricsEvent{
				Timestamp:  time.Now().Unix(),
				Event:      internalSDKErr,
				SdkVersion: sdkVersion,
				SourceId:   sourceID,
			})
			if err != nil {
				t.Fatal(err)
			}
			events = append(events, &eventproto.Event{Id: newUUID(t), Event: metricsInternalSDK})
			// BadRequestErrorMetricsEvent
			badRequestErr, err := anypb.New(&eventproto.BadRequestErrorMetricsEvent{
				ApiId:  apiID,
				Labels: map[string]string{"tag": sourceID.String()},
			})
			if err != nil {
				t.Fatal(err)
			}
			metricsBadRequest, err := anypb.New(&eventproto.MetricsEvent{
				Timestamp:  time.Now().Unix(),
				Event:      badRequestErr,
				SdkVersion: sdkVersion,
				SourceId:   sourceID,
			})
			if err != nil {
				t.Fatal(err)
			}
			events = append(events, &eventproto.Event{Id: newUUID(t), Event: metricsBadRequest})
			// SizeMetricsEvent
			size, err := anypb.New(&eventproto.SizeMetricsEvent{
				ApiId:    apiID,
				Labels:   map[string]string{"tag": sourceID.String()},
				SizeByte: rand.Int31n(100),
			})
			if err != nil {
				t.Fatal(err)
			}
			metricsSize, err := anypb.New(&eventproto.MetricsEvent{
				Timestamp:  time.Now().Unix(),
				Event:      size,
				SdkVersion: sdkVersion,
				SourceId:   sourceID,
			})
			if err != nil {
				t.Fatal(err)
			}
			events = append(events, &eventproto.Event{Id: newUUID(t), Event: metricsSize})
			// LatencyMetricsEvent
			latency, err := anypb.New(&eventproto.LatencyMetricsEvent{
				ApiId:         apiID,
				Labels:        map[string]string{"tag": sourceID.String()},
				LatencySecond: rand.Float64(),
			})
			if err != nil {
				t.Fatal(err)
			}
			metricsLatency, err := anypb.New(&eventproto.MetricsEvent{
				Timestamp:  time.Now().Unix(),
				Event:      latency,
				SdkVersion: sdkVersion,
				SourceId:   sourceID,
			})
			if err != nil {
				t.Fatal(err)
			}
			events = append(events, &eventproto.Event{Id: newUUID(t), Event: metricsLatency})
		}
	}

	req := &gatewayproto.RegisterEventsRequest{
		Events: events,
	}
	response, err := c.RegisterEvents(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Errors) > 0 {
		t.Fatalf("Failed to register events. Error: %v", response.Errors)
	}
}

func TestGetUserAttributeKeys(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	uuid := newUUID(t)
	environmentId := *environmentID

	// Create some evaluation events to populate user attributes cache
	tag := fmt.Sprintf("%s-tag-%s", prefixTestName, uuid)
	userID := newUserID(t, uuid)
	featureID := newFeatureID(t, uuid)
	createFeatureWithTag(t, tag, featureID)

	// Get the feature to retrieve correct variation ID and feature version
	feature := getFeature(t, featureID, client)
	if len(feature.Variations) == 0 {
		t.Fatal("Feature has no variations")
	}
	variationID := feature.Variations[0].Id
	featureVersion := feature.Version

	// Register evaluation events with user attributes
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	testUserDataKeySuffix := "testGetUserAttributeKeys-"

	// First evaluation event with 3 attributes
	data1 := map[string]string{
		testUserDataKeySuffix + "attr1-" + uuid: "value1",
		testUserDataKeySuffix + "attr2-" + uuid: "value2",
		testUserDataKeySuffix + "attr3-" + uuid: "value3",
	}

	evaluation1, err := anypb.New(&eventproto.EvaluationEvent{
		Timestamp:      time.Now().Unix(),
		FeatureId:      featureID,
		FeatureVersion: featureVersion,
		UserId:         userID,
		VariationId:    variationID,
		User: &userproto.User{
			Id:   userID,
			Data: data1,
		},
		Reason: &featureproto.Reason{
			Type: featureproto.Reason_CLIENT,
		},
		Tag:        tag,
		SdkVersion: "v0.0.1-e2e",
		SourceId:   eventproto.SourceId_ANDROID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Second evaluation event with different attributes and source ID
	data2 := map[string]string{
		testUserDataKeySuffix + "attr4-" + uuid: "value4",
		testUserDataKeySuffix + "attr5-" + uuid: "value5",
		testUserDataKeySuffix + "attr6-" + uuid: "value6",
	}

	evaluation2, err := anypb.New(&eventproto.EvaluationEvent{
		Timestamp:      time.Now().Unix(),
		FeatureId:      featureID,
		FeatureVersion: featureVersion,
		UserId:         userID,
		VariationId:    variationID,
		User: &userproto.User{
			Id:   userID,
			Data: data2,
		},
		Reason: &featureproto.Reason{
			Type: featureproto.Reason_CLIENT,
		},
		Tag:        tag,
		SdkVersion: "v0.0.1-e2e",
		SourceId:   eventproto.SourceId_IOS,
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout*2)
	defer cancel()

	req := &gatewayproto.RegisterEventsRequest{
		Events: []*eventproto.Event{
			{
				Id:            newUUID(t),
				Event:         evaluation1,
				EnvironmentId: environmentId,
			},
		},
	}
	response, err := c.RegisterEvents(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Errors) > 0 {
		t.Fatalf("Failed to register first events. Error: %v", response.Errors)
	}

	req2 := &gatewayproto.RegisterEventsRequest{
		Events: []*eventproto.Event{
			{
				Id:            newUUID(t),
				Event:         evaluation2,
				EnvironmentId: environmentId,
			},
		},
	}
	response2, err := c.RegisterEvents(ctx, req2)
	if err != nil {
		t.Fatal(err)
	}
	if len(response2.Errors) > 0 {
		t.Fatalf("Failed to register second events. Error: %v", response2.Errors)
	}

	// Check that all 6 attributes are found
	expectedAttributes := []string{
		testUserDataKeySuffix + "attr1-" + uuid,
		testUserDataKeySuffix + "attr2-" + uuid,
		testUserDataKeySuffix + "attr3-" + uuid,
		testUserDataKeySuffix + "attr4-" + uuid,
		testUserDataKeySuffix + "attr5-" + uuid,
		testUserDataKeySuffix + "attr6-" + uuid,
	}

	foundAttributes := make(map[string]bool)
	maxRetryCount := 5
	sleepSecond := 60

	for i := 0; i < maxRetryCount; i++ {
		time.Sleep(time.Duration(sleepSecond) * time.Second) // Wait for cache to update

		// Test GetUserAttributeKeys API with retry logic for network issues
		userAttrResp, err := getUserAttributeKeysWithRetry(t, client, environmentId, 3)
		if err != nil {
			t.Fatal("Failed to get user attribute keys after retries:", err)
		}

		// Check for all expected attributes
		for _, key := range userAttrResp.UserAttributeKeys {
			for _, expectedAttr := range expectedAttributes {
				if key == expectedAttr {
					foundAttributes[expectedAttr] = true
				}
			}
		}

		// If all attributes are found, break
		if len(foundAttributes) == len(expectedAttributes) {
			break
		}
	}

	// Verify all expected attributes were found
	for _, expectedAttr := range expectedAttributes {
		if !foundAttributes[expectedAttr] {
			t.Errorf("User attribute key '%s' not found after %d retries", expectedAttr, maxRetryCount)
		}
	}

	if len(foundAttributes) != len(expectedAttributes) {
		t.Fatalf("Expected %d attributes, but found %d", len(expectedAttributes), len(foundAttributes))
	}
}

// getUserAttributeKeysWithRetry adds retry logic for network resilience
func getUserAttributeKeysWithRetry(t *testing.T, client featureclient.Client, environmentId string, maxRetries int) (*featureproto.GetUserAttributeKeysResponse, error) {
	t.Helper()

	for attempt := 1; attempt <= maxRetries; attempt++ {
		getKeyCtx, getKeyCancel := context.WithTimeout(context.Background(), timeout)

		userAttrReq := &featureproto.GetUserAttributeKeysRequest{
			EnvironmentId: environmentId,
		}
		userAttrResp, err := client.GetUserAttributeKeys(getKeyCtx, userAttrReq)
		getKeyCancel()

		if err == nil {
			return userAttrResp, nil
		}

		// If not the last attempt, wait before retrying
		if attempt < maxRetries {
			time.Sleep(time.Duration(attempt*2) * time.Second)
		}
	}

	return nil, fmt.Errorf("GetUserAttributeKeys failed after %d attempts", maxRetries)
}

func newGatewayClient(t *testing.T, apiKey string) gatewayclient.Client {
	t.Helper()
	creds, err := gatewayclient.NewPerRPCCredentials(apiKey)
	if err != nil {
		t.Fatal("Failed to create RPC credentials:", err)
	}
	client, err := gatewayclient.NewClient(
		fmt.Sprintf("%s:%d", *gatewayAddr, *gatewayPort),
		*gatewayCert,
		rpcclient.WithPerRPCCredentials(creds),
		rpcclient.WithDialTimeout(30*time.Second),
		rpcclient.WithBlock(),
	)
	if err != nil {
		t.Fatal("Failed to create gateway client:", err)
	}
	return client
}

func newUUID(t *testing.T) string {
	t.Helper()
	id, err := uuid.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func createFeatureWithTag(t *testing.T, tag, featureID string) *featureproto.CreateFeatureRequest {
	client := newFeatureClient(t)
	defer client.Close()
	req := newCreateFeatureReq(featureID)
	createFeature(t, client, req)
	addTag(t, tag, req.Id, client)
	enableFeature(t, featureID, client)
	// Update feature flag cache
	updateFeatueFlagCache(t)
	return req
}

func createFeatureWithRule(t *testing.T, tag, featureID string) {
	client := newFeatureClient(t)
	defer client.Close()
	req := newCreateFeatureReq(featureID)
	createFeature(t, client, req)
	addTag(t, tag, req.Id, client)
	addRule(t, req.Id, getFeature(t, featureID, client).Variations[1].Id, client)
	enableFeature(t, featureID, client)
	// Update feature flag cache
	updateFeatueFlagCache(t)
}

func updateFeatueFlagCache(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	batchClient := newBatchClient(t)
	defer batchClient.Close()
	numRetries := 5
	var err error
	for i := 0; i < numRetries; i++ {
		_, err = batchClient.ExecuteBatchJob(
			ctx,
			&btproto.BatchJobRequest{Job: btproto.BatchJob_FeatureFlagCacher})
		if err == nil {
			break
		}
		st, _ := status.FromError(err)
		if st.Code() == codes.Internal {
			t.Fatal(err)
		}
		fmt.Printf("Failed to execute feature flag cacher batch. Error code: %d\n. Retrying in 5 seconds.", st.Code())
		time.Sleep(5 * time.Second)
	}
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * time.Second)
}

func newFeatureClient(t *testing.T) featureclient.Client {
	t.Helper()
	creds, err := rpcclient.NewPerRPCCredentials(*orgOwnerDefaultAccessTokenPath)
	if err != nil {
		t.Fatal("Failed to create RPC credentials:", err)
	}
	featureClient, err := featureclient.NewClient(
		fmt.Sprintf("%s:%d", *webGatewayAddr, *webGatewayPort),
		*webGatewayCert,
		rpcclient.WithPerRPCCredentials(creds),
		rpcclient.WithDialTimeout(30*time.Second),
		rpcclient.WithBlock(),
	)
	if err != nil {
		t.Fatal("Failed to create feature client:", err)
	}
	return featureClient
}

func newBatchClient(t *testing.T) btclient.Client {
	t.Helper()
	// Batch jobs can only be run by system admins.
	creds, err := rpcclient.NewPerRPCCredentials(*sysAdminAccessTokenPath)
	if err != nil {
		t.Fatal("Failed to create RPC credentials:", err)
	}
	client, err := btclient.NewClient(
		fmt.Sprintf("%s:%d", *webGatewayAddr, *webGatewayPort),
		*webGatewayCert,
		rpcclient.WithPerRPCCredentials(creds),
		rpcclient.WithDialTimeout(30*time.Second),
		rpcclient.WithBlock(),
	)
	if err != nil {
		t.Fatal("Failed to create batch client:", err)
	}
	return client
}

func newCreateFeatureReq(featureID string) *featureproto.CreateFeatureRequest {
	return &featureproto.CreateFeatureRequest{
		Id:          featureID,
		Name:        featureID,
		Description: "e2e-test-gateway-feature-description",
		Variations: []*featureproto.Variation{
			{
				Value:       "A",
				Name:        "Variation A",
				Description: "Thing does A",
			},
			{
				Value:       "B",
				Name:        "Variation B",
				Description: "Thing does B",
			},
		},
		Tags: []string{
			"e2e-test-tag-1",
			"e2e-test-tag-2",
			"e2e-test-tag-3",
		},
		DefaultOnVariationIndex:  &wrapperspb.Int32Value{Value: int32(0)},
		DefaultOffVariationIndex: &wrapperspb.Int32Value{Value: int32(1)},
		EnvironmentId:            *environmentID,
	}
}

func createFeature(
	t *testing.T,
	client featureclient.Client,
	req *featureproto.CreateFeatureRequest,
) *featureproto.Feature {
	t.Helper()
	for i := 0; i < deadlockRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		createRes, err := client.CreateFeature(ctx, req)
		cancel()
		if err == nil {
			if createRes == nil {
				t.Fatal("Created response is nil")
			}
			return createRes.Feature
		}
		if i < deadlockRetryAttempts-1 && util.IsDeadlockError(err) {
			t.Logf("Retrying createFeature (attempt %d/%d) for %s: %v", i+1, deadlockRetryAttempts, req.Id, err)
			time.Sleep(time.Duration(i+1) * time.Second)
			continue
		}
		t.Fatal(err)
	}
	return nil
}

func getFeature(t *testing.T, featureID string, client featureclient.Client) *featureproto.Feature {
	t.Helper()
	getReq := &featureproto.GetFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	response, err := client.GetFeature(ctx, getReq)
	if err != nil {
		t.Fatal("Failed to get feature:", err)
	}
	return response.Feature
}

func addTag(t *testing.T, tag string, featureID string, client featureclient.Client) {
	t.Helper()
	addReq := &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
		TagChanges: []*featureproto.TagChange{
			{
				ChangeType: featureproto.ChangeType_CREATE,
				Tag:        tag,
			},
		},
	}
	for i := 0; i < deadlockRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := client.UpdateFeature(ctx, addReq)
		cancel()
		if err == nil {
			return
		}
		if i < deadlockRetryAttempts-1 && util.IsDeadlockError(err) {
			t.Logf("Retrying addTag (attempt %d/%d) for %s: %v", i+1, deadlockRetryAttempts, featureID, err)
			time.Sleep(time.Duration(i+1) * time.Second)
			continue
		}
		t.Fatal(err)
	}
}

func addRule(t *testing.T, featureID, variationID string, client featureclient.Client) {
	t.Helper()
	rule := newFixedStrategyRule(variationID)

	for i := 0; i < deadlockRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := client.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
			Id:            featureID,
			EnvironmentId: *environmentID,
			RuleChanges: []*featureproto.RuleChange{
				{
					ChangeType: featureproto.ChangeType_CREATE,
					Rule:       rule,
				},
			},
		})
		cancel()
		if err == nil {
			return
		}
		if i < deadlockRetryAttempts-1 && util.IsDeadlockError(err) {
			t.Logf("Retrying addRule (attempt %d/%d) for %s: %v", i+1, deadlockRetryAttempts, featureID, err)
			time.Sleep(time.Duration(i+1) * time.Second)
			continue
		}
		t.Fatal(err)
	}
}

func evaluationsByEvaluatedAtRequest(
	tag, userID, userEvaluationsID string,
	prevEvalAt int64,
	userAttributesUpdated bool,
) *gatewayproto.GetEvaluationsRequest {
	return &gatewayproto.GetEvaluationsRequest{
		UserEvaluationsId: userEvaluationsID,
		User:              &userproto.User{Id: userID},
		UserEvaluationCondition: &gatewayproto.GetEvaluationsRequest_UserEvaluationCondition{
			EvaluatedAt:           prevEvalAt,
			UserAttributesUpdated: userAttributesUpdated,
		},
		Tag: tag,
	}
}

const gatewayEvaluationsPollInterval = 2 * time.Second

// pollGatewayGetEvaluations polls in the test goroutine so RPC and client setup
// never call t.Fatal from inside require.Eventually's callback.
func pollGatewayGetEvaluations(
	t *testing.T,
	c gatewayclient.Client,
	req *gatewayproto.GetEvaluationsRequest,
	ok func(*gatewayproto.GetEvaluationsResponse) bool,
	msgAndArgs ...interface{},
) *gatewayproto.GetEvaluationsResponse {
	t.Helper()
	deadline := time.Now().Add(gatewayCachePropagationTimeout)
	for {
		if time.Now().After(deadline) {
			if len(msgAndArgs) == 0 {
				t.Fatal("timed out waiting for GetEvaluations")
			}
			t.Fatalf(msgAndArgs[0].(string), msgAndArgs[1:]...)
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		r, err := c.GetEvaluations(ctx, req)
		cancel()
		if err != nil {
			if status.Code(err) == codes.Internal {
				time.Sleep(gatewayEvaluationsPollInterval)
				continue
			}
			t.Fatalf("GetEvaluations: %v", err)
		}
		if ok(r) {
			return r
		}
		time.Sleep(gatewayEvaluationsPollInterval)
	}
}

// requireGatewayEvaluationsResponse polls GetEvaluations until ok(res) is true.
// Use this instead of a single grpcGetEvaluations* call after flag or segment
// writes.
func requireGatewayEvaluationsResponse(
	t *testing.T,
	req *gatewayproto.GetEvaluationsRequest,
	ok func(*gatewayproto.GetEvaluationsResponse) bool,
	msgAndArgs ...interface{},
) *gatewayproto.GetEvaluationsResponse {
	t.Helper()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	return pollGatewayGetEvaluations(t, c, req, ok, msgAndArgs...)
}

// requireGatewayEvaluation polls GetEvaluations until the gateway serves the
// requested feature with the expected reason and variation. Flags and segment
// data can take longer than the immediate post-batch read to reach every API
// pod; without the wait, evaluations often come back as OFF_VARIATION or empty.
func requireGatewayEvaluation(
	t *testing.T,
	tag, userID, featureID string,
	wantReason featureproto.Reason_Type,
	wantVariationValue string,
) *featureproto.Evaluation {
	t.Helper()
	return requireGatewayEvaluationWithUser(
		t, tag, &userproto.User{Id: userID}, featureID, wantReason, wantVariationValue,
	)
}

func requireGatewayEvaluationWithUser(
	t *testing.T,
	tag string,
	user *userproto.User,
	featureID string,
	wantReason featureproto.Reason_Type,
	wantVariationValue string,
) *featureproto.Evaluation {
	t.Helper()
	req := &gatewayproto.GetEvaluationsRequest{Tag: tag, User: user}
	var eval *featureproto.Evaluation
	requireGatewayEvaluationsResponse(t, req, func(res *gatewayproto.GetEvaluationsResponse) bool {
		if res.Evaluations == nil {
			return false
		}
		e, err := findFeature(res.Evaluations.Evaluations, featureID)
		if err != nil {
			return false
		}
		if e.Reason.Type != wantReason || e.VariationValue != wantVariationValue {
			return false
		}
		eval = e
		return true
	}, "evaluation for %s did not reach reason=%v variation=%s", featureID, wantReason, wantVariationValue)
	return eval
}

// waitForSegmentRuleClauseValue polls the feature service until the segment's
// first rule clause carries the expected value. The gateway diff path depends
// on cache refresh after UpdateSegment, so we must not poll GetSegmentUsers
// until the source of truth has converged.
func waitForSegmentRuleClauseValue(
	t *testing.T,
	client featureclient.Client,
	segmentID, wantValue string,
) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), gatewayCachePropagationTimeout)
	defer cancel()
	req := &featureproto.GetSegmentRequest{
		Id:            segmentID,
		EnvironmentId: *environmentID,
	}
	var lastErr error
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			t.Fatalf("waitForSegmentRuleClauseValue: context done: %v (last error: %v)", err, lastErr)
		}
		res, err := client.GetSegment(ctx, req)
		lastErr = err
		if err == nil && res != nil && len(res.Segment.Rules) == 1 &&
			len(res.Segment.Rules[0].Clauses) == 1 {
			values := res.Segment.Rules[0].Clauses[0].Values
			if len(values) == 1 && values[0] == wantValue {
				return
			}
		}
		if i%15 == 14 {
			t.Logf("waiting for segment rules to update on the feature service (attempt %d)", i+1)
		}
		time.Sleep(2 * time.Second)
	}
}

// uploadSegmentUsersAndWait uploads the users to the segment's include list
// and waits until the asynchronous upload completes.
func uploadSegmentUsersAndWait(
	t *testing.T,
	client featureclient.Client,
	segmentID string,
	userIDs []string,
) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	data := []byte(strings.Join(userIDs, "\n") + "\n")
	_, err := client.BulkUploadSegmentUsers(ctx, &featureproto.BulkUploadSegmentUsersRequest{
		EnvironmentId: *environmentID,
		SegmentId:     segmentID,
		Data:          data,
		State:         featureproto.SegmentUser_INCLUDED,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := &featureproto.ListSegmentUsersRequest{
		SegmentId:     segmentID,
		State:         &wrapperspb.Int32Value{Value: int32(featureproto.SegmentUser_INCLUDED)},
		EnvironmentId: *environmentID,
	}
	for i := 0; i < 25; i++ {
		if err := ctx.Err(); err != nil {
			t.Fatalf("uploadSegmentUsersAndWait: context done: %v", err)
		}
		res, err := client.ListSegmentUsers(ctx, req)
		if err == nil && res != nil && len(res.Users) >= len(userIDs) {
			return
		}
		time.Sleep(2 * time.Second)
	}
	t.Fatalf("segment users not ready. segmentID: %s", segmentID)
}

// addSegmentRule adds a fixed-strategy rule with a SEGMENT clause
// referencing the given segment.
func addSegmentRule(t *testing.T, featureID, variationID, segmentID string, client featureclient.Client) {
	t.Helper()
	ruleID, _ := uuid.NewUUID()
	clauseID, _ := uuid.NewUUID()
	rule := &featureproto.Rule{
		Id: ruleID.String(),
		Strategy: &featureproto.Strategy{
			Type: featureproto.Strategy_FIXED,
			FixedStrategy: &featureproto.FixedStrategy{
				Variation: variationID,
			},
		},
		Clauses: []*featureproto.Clause{
			{
				Id:       clauseID.String(),
				Operator: featureproto.Clause_SEGMENT,
				Values:   []string{segmentID},
			},
		},
	}
	for i := 0; i < deadlockRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := client.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
			Id:            featureID,
			EnvironmentId: *environmentID,
			RuleChanges: []*featureproto.RuleChange{
				{
					ChangeType: featureproto.ChangeType_CREATE,
					Rule:       rule,
				},
			},
		})
		cancel()
		if err == nil {
			return
		}
		if i < deadlockRetryAttempts-1 && util.IsDeadlockError(err) {
			t.Logf("Retrying addSegmentRule (attempt %d/%d) for %s: %v", i+1, deadlockRetryAttempts, featureID, err)
			time.Sleep(time.Duration(i+1) * time.Second)
			continue
		}
		t.Fatal(err)
	}
}

func enableFeature(t *testing.T, featureID string, client featureclient.Client) {
	t.Helper()
	enableReq := &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		Enabled:       wrapperspb.Bool(true),
		EnvironmentId: *environmentID,
	}
	for i := 0; i < deadlockRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := client.UpdateFeature(ctx, enableReq)
		cancel()
		if err == nil {
			return
		}
		if i < deadlockRetryAttempts-1 && util.IsDeadlockError(err) {
			t.Logf("Retrying enableFeature (attempt %d/%d) for %s: %v", i+1, deadlockRetryAttempts, featureID, err)
			time.Sleep(time.Duration(i+1) * time.Second)
			continue
		}
		t.Fatalf("Failed to enable feature id: %s. Error: %v", featureID, err)
	}
}

func archiveFeature(t *testing.T, featureID string, client featureclient.Client) {
	t.Helper()
	for i := 0; i < deadlockRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := client.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
			Id:            featureID,
			EnvironmentId: *environmentID,
			Archived:      wrapperspb.Bool(true),
		})
		cancel()
		if err == nil {
			return
		}
		if i < deadlockRetryAttempts-1 && util.IsDeadlockError(err) {
			t.Logf("Retrying archiveFeature (attempt %d/%d) for %s: %v", i+1, deadlockRetryAttempts, featureID, err)
			time.Sleep(time.Duration(i+1) * time.Second)
			continue
		}
		t.Fatal(err)
	}
}

// grpcGetEvaluationsWithRetry sends a GetEvaluations request, retrying on
// transient Internal errors.
//
// GetEvaluations may evaluate every flag in the shared e2e environment (a
// full re-evaluation happens when evaluatedAt is more than 30 days old, the
// UserEvaluationsID is empty, or no tag is set), so it is sensitive to flags
// owned by other test suites running in parallel. Those suites create
// parent/child prerequisite flags and constantly re-run the FeatureFlagCacher
// batch job; a cache snapshot taken mid-write can contain a flag whose
// prerequisite is missing from the same snapshot. Evaluating such a snapshot
// fails with ErrFeatureNotFound, which the gateway returns as
// "gateway: internal" to every caller until the next snapshot is taken AND
// the gateway's in-memory L1 cache (1 minute TTL by default) expires.
// Retrying long enough to outlast both keeps these tests stable.
func grpcGetEvaluationsWithRetry(
	t *testing.T,
	req *gatewayproto.GetEvaluationsRequest,
) *gatewayproto.GetEvaluationsResponse {
	t.Helper()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	var lastErr error
	for i := 0; i < getEvaluationsRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		response, err := c.GetEvaluations(ctx, req)
		cancel()
		if err == nil {
			return response
		}
		lastErr = err
		if status.Code(err) != codes.Internal {
			break
		}
		if i < getEvaluationsRetryAttempts-1 {
			t.Logf("GetEvaluations returned Internal (attempt %d/%d). Retrying in %v: %v",
				i+1, getEvaluationsRetryAttempts, getEvaluationsRetryInterval, err)
			time.Sleep(getEvaluationsRetryInterval)
		}
	}
	t.Fatal(lastErr)
	return nil
}

func grpcGetEvaluations(t *testing.T, tag, userID string) *gatewayproto.GetEvaluationsResponse {
	t.Helper()
	req := &gatewayproto.GetEvaluationsRequest{
		Tag:  tag,
		User: &userproto.User{Id: userID},
	}
	return grpcGetEvaluationsWithRetry(t, req)
}

// grpcGetEvaluationsWithUser is like grpcGetEvaluations but accepts a full
// user object so tests can pass user attributes.
func grpcGetEvaluationsWithUser(t *testing.T, tag string, user *userproto.User) *gatewayproto.GetEvaluationsResponse {
	t.Helper()
	req := &gatewayproto.GetEvaluationsRequest{
		Tag:  tag,
		User: user,
	}
	return grpcGetEvaluationsWithRetry(t, req)
}

func grpcGetFeatureFlags(t *testing.T, tag, featuresID string, requestedAt int64) *gatewayproto.GetFeatureFlagsResponse {
	t.Helper()
	c := newGatewayClient(t, *apiKeyServerPath)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req := &gatewayproto.GetFeatureFlagsRequest{
		Tag:            tag,
		FeatureFlagsId: featuresID,
		RequestedAt:    requestedAt,
		SourceId:       eventproto.SourceId_GO_SERVER,
		SdkVersion:     "v0.0.1-e2e-test",
	}
	response, err := c.GetFeatureFlags(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func grpcGetSegmentUsers(t *testing.T, segmentIDs []string, requestedAt int64) *gatewayproto.GetSegmentUsersResponse {
	t.Helper()
	c := newGatewayClient(t, *apiKeyServerPath)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req := &gatewayproto.GetSegmentUsersRequest{
		SegmentIds:  segmentIDs,
		RequestedAt: requestedAt,
		SourceId:    eventproto.SourceId_GO_SERVER,
		SdkVersion:  "v0.0.1-e2e-test",
	}
	response, err := c.GetSegmentUsers(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func findSegmentUsers(segmentUsers []*featureproto.SegmentUsers, segmentID string) *featureproto.SegmentUsers {
	for _, su := range segmentUsers {
		if su.SegmentId == segmentID {
			return su
		}
	}
	return nil
}

func grpcGetEvaluationsByEvaluatedAt(
	t *testing.T,
	tag, userID, userEvaluationsID string,
	evaluatedAt int64,
	userAttributesUpdated bool,
) *gatewayproto.GetEvaluationsResponse {
	t.Helper()
	return grpcGetEvaluationsWithRetry(t, evaluationsByEvaluatedAtRequest(
		tag, userID, userEvaluationsID, evaluatedAt, userAttributesUpdated,
	))
}

func grpcGetEvaluation(t *testing.T, tag, featureID, userID string) *gatewayproto.GetEvaluationResponse {
	t.Helper()
	c := newGatewayClient(t, *apiKeyPath)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req := &gatewayproto.GetEvaluationRequest{
		Tag:       tag,
		User:      &userproto.User{Id: userID},
		FeatureId: featureID,
	}
	response, err := c.GetEvaluation(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	return response
}

func newUserID(t *testing.T, uuid string) string {
	if *testID != "" {
		return fmt.Sprintf("%s-%s-user-%s", prefixTestName, *testID, uuid)
	}
	return fmt.Sprintf("%s-user-%s", prefixTestName, uuid)
}

func newFeatureID(t *testing.T, uuid string) string {
	if *testID != "" {
		return fmt.Sprintf("%s-%s-feature-id-%s", prefixTestName, *testID, uuid)
	}
	return fmt.Sprintf("%s-feature-id-%s", prefixTestName, uuid)
}

func newFixedStrategyRule(variationID string) *featureproto.Rule {
	featureID, _ := uuid.NewUUID()
	clauseID1, _ := uuid.NewUUID()
	clauseID2, _ := uuid.NewUUID()
	return &featureproto.Rule{
		Id: featureID.String(),
		Strategy: &featureproto.Strategy{
			Type: featureproto.Strategy_FIXED,
			FixedStrategy: &featureproto.FixedStrategy{
				Variation: variationID,
			},
		},
		Clauses: []*featureproto.Clause{
			{
				Id:        clauseID1.String(),
				Attribute: "attribute-1",
				Operator:  featureproto.Clause_EQUALS,
				Values:    []string{"value-1", "value-2"},
			},
			{
				Id:        clauseID2.String(),
				Attribute: "attribute-2",
				Operator:  featureproto.Clause_IN,
				Values:    []string{"value-1", "value-2"},
			},
		},
	}
}

func contains(evaluations []*featureproto.Evaluation, id string) bool {
	for _, e := range evaluations {
		if e.FeatureId == id {
			return true
		}
	}
	return false
}

func findFeature(
	evaluations []*featureproto.Evaluation,
	id string,
) (*featureproto.Evaluation, error) {
	for _, e := range evaluations {
		if e.FeatureId == id {
			return e, nil
		}
	}
	return nil, fmt.Errorf("evaluation not found")
}
