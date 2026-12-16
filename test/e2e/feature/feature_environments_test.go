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

package feature

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	rpcclient "github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	"github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// TestListFeatureEnvironments runs in the shared e2e environment, the only
// one the suite has, so every list here holds that single environment. It
// covers the endpoint through the gateway and the query against the
// database: the environment and the state of the flag in the response, the
// roles that may call it, and the errors.
//
// What needs the flag in a second environment is left to the unit tests of
// the handler: more than one environment in the list, an environment hidden
// from a caller without a role in it, and an archived environment left out.
// Covering it here would mean creating an environment on every run, which
// hack/delete-e2e-data-* would then have to delete.
func TestListFeatureEnvironments(t *testing.T) {
	t.Parallel()
	owner := newFeatureClient(t)
	defer owner.Close()
	envClient := newEnvironmentClient(t)
	defer envClient.Close()

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	envResp, err := envClient.GetEnvironmentV2(ctx, &environmentproto.GetEnvironmentV2Request{
		Id: *environmentID,
	})
	require.NoError(t, err)
	shared := envResp.Environment
	// The state of the flag in the shared environment, as the list reports it.
	expected := func(enabled, archived bool) *feature.FeatureEnvironment {
		return &feature.FeatureEnvironment{
			EnvironmentId:      shared.Id,
			EnvironmentName:    shared.Name,
			EnvironmentUrlCode: shared.UrlCode,
			ProjectId:          shared.ProjectId,
			Enabled:            enabled,
			Archived:           archived,
		}
	}

	featureID := newFeatureID(t)
	createFeature(t, owner, newCreateFeatureReq(featureID))

	t.Run("a new flag is off", func(t *testing.T) {
		requireFeatureEnvironment(t, owner, featureID, expected(false, false))
	})

	t.Run("the state follows the flag", func(t *testing.T) {
		enableFeature(t, featureID, owner)
		requireFeatureEnvironment(t, owner, featureID, expected(true, false))

		disableFeature(t, featureID, owner)
		requireFeatureEnvironment(t, owner, featureID, expected(false, false))
	})

	// The editor and the viewer are members with a role on the shared
	// environment only. The viewer role is the lowest one the endpoint takes.
	for name, tokenPath := range map[string]string{
		"environment editor": *envEditorAccessTokenPath,
		"environment viewer": *envViewerAccessTokenPath,
	} {
		t.Run(fmt.Sprintf("the %s lists its environment", name), func(t *testing.T) {
			if tokenPath == "" {
				t.Skipf("skipping: no access token provided for the %s account", name)
			}
			member := newFeatureClientWithToken(t, tokenPath)
			defer member.Close()
			requireFeatureEnvironment(t, member, featureID, expected(false, false))
		})
	}

	// The caller is checked against the given environment before anything is
	// looked up, so an ID that is no environment gets no list, not an empty one.
	t.Run("an environment that does not exist is refused", func(t *testing.T) {
		if *envViewerAccessTokenPath == "" {
			t.Skip("skipping: no access token provided for the environment viewer account")
		}
		viewer := newFeatureClientWithToken(t, *envViewerAccessTokenPath)
		defer viewer.Close()
		_, err := listFeatureEnvironments(viewer, featureID, newUUID(t))
		st, ok := status.FromError(err)
		require.True(t, ok, "expected a gRPC status error, but got: %v", err)
		require.Contains(t, []codes.Code{codes.PermissionDenied, codes.Unauthenticated}, st.Code(), "error: %v", err)
	})

	t.Run("a flag that does not exist is in no environment", func(t *testing.T) {
		resp, err := listFeatureEnvironments(owner, newFeatureID(t), *environmentID)
		require.NoError(t, err)
		require.Empty(t, resp.Environments)
	})

	t.Run("the flag ID is required", func(t *testing.T) {
		_, err := listFeatureEnvironments(owner, "", *environmentID)
		st, ok := status.FromError(err)
		require.True(t, ok, "expected a gRPC status error, but got: %v", err)
		require.Equal(t, codes.InvalidArgument, st.Code(), "error: %v", err)
	})

	// Last, because the other cases expect the flag not to be archived.
	t.Run("an archived flag is still listed", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_, err := owner.UpdateFeature(ctx, &feature.UpdateFeatureRequest{
			Id:            featureID,
			EnvironmentId: *environmentID,
			Archived:      wrapperspb.Bool(true),
		})
		require.NoError(t, err)
		requireFeatureEnvironment(t, owner, featureID, expected(false, true))
	})
}

func listFeatureEnvironments(
	client featureclient.Client,
	featureID, environmentID string,
) (*feature.ListFeatureEnvironmentsResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return client.ListFeatureEnvironments(ctx, &feature.ListFeatureEnvironmentsRequest{
		Id:            featureID,
		EnvironmentId: environmentID,
	})
}

// requireFeatureEnvironment requires the list of the flag, asked from the
// shared environment, to hold the expected environment and no other. A flag
// ID is unique to its test, so the flag exists in no other environment.
func requireFeatureEnvironment(
	t *testing.T,
	client featureclient.Client,
	featureID string,
	expected *feature.FeatureEnvironment,
) {
	t.Helper()
	resp, err := listFeatureEnvironments(client, featureID, *environmentID)
	require.NoError(t, err)
	require.Len(t, resp.Environments, 1)
	if actual := resp.Environments[0]; !proto.Equal(expected, actual) {
		t.Fatalf("Different environment. Expected: %v actual: %v", expected, actual)
	}
}

func newFeatureClientWithToken(t *testing.T, tokenPath string) featureclient.Client {
	t.Helper()
	creds, err := rpcclient.NewPerRPCCredentials(tokenPath)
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
