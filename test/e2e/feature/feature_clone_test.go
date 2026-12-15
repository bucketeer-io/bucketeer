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
	"strings"
	"testing"

	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	"github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	maxEnvironmentNameLength = 50
	// Enough of the UUID to keep two runs apart.
	minEnvironmentSuffixLength = 8
)

func TestCloneFeature(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	targetEnvironmentID := createCloneTargetEnvironment(t)

	req := newCreateFeatureReq(newFeatureID(t))
	createFeature(t, client, req)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if _, err := client.CloneFeature(ctx, &feature.CloneFeatureRequest{
		Id:                  req.Id,
		EnvironmentId:       *environmentID,
		TargetEnvironmentId: targetEnvironmentID,
	}); err != nil {
		t.Fatal("Failed to clone feature:", err)
	}
	assertClonedFeature(t, client, req, targetEnvironmentID)
}

func TestBulkCloneFeature(t *testing.T) {
	t.Parallel()
	client := newFeatureClient(t)
	defer client.Close()
	targetEnvironmentID := createCloneTargetEnvironment(t)

	req := newCreateFeatureReq(newFeatureID(t))
	createFeature(t, client, req)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := client.BulkCloneFeature(ctx, &feature.BulkCloneFeatureRequest{
		Id:                   req.Id,
		EnvironmentId:        *environmentID,
		TargetEnvironmentIds: []string{targetEnvironmentID},
	})
	if err != nil {
		t.Fatal("Failed to bulk clone feature:", err)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("Incorrect number of results. Expected: 1 actual: %d", len(resp.Results))
	}
	if r := resp.Results[0]; r.Status != feature.BulkCloneFeatureStatus_BULK_CLONE_FEATURE_STATUS_SUCCESS {
		t.Fatalf("Incorrect clone status for %s. Expected: SUCCESS actual: %s (%s)",
			r.EnvironmentId, r.Status, r.Error)
	}
	assertClonedFeature(t, client, req, targetEnvironmentID)
}

func assertClonedFeature(
	t *testing.T,
	client featureclient.Client,
	req *feature.CreateFeatureRequest,
	targetEnvironmentID string,
) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := client.GetFeature(ctx, &feature.GetFeatureRequest{
		Id:            req.Id,
		EnvironmentId: targetEnvironmentID,
	})
	if err != nil {
		t.Fatal("Failed to get the cloned feature:", err)
	}
	if resp.Feature.Name != req.Name {
		t.Fatalf("Incorrect name. Expected: %s actual: %s", req.Name, resp.Feature.Name)
	}
	if len(resp.Feature.Variations) != len(req.Variations) {
		t.Fatalf("Incorrect number of variations. Expected: %d actual: %d",
			len(req.Variations), len(resp.Feature.Variations))
	}
}

// createCloneTargetEnvironment creates an environment to clone into, in the
// project of the shared e2e environment, and archives it when the test ends.
// Its name carries the "-env-" marker that hack/delete-e2e-data-* match, so
// the environment and the clones in it are deleted after the run.
func createCloneTargetEnvironment(t *testing.T) string {
	t.Helper()
	envClient := newEnvironmentClient(t)
	defer envClient.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	shared, err := envClient.GetEnvironmentV2(ctx, &environmentproto.GetEnvironmentV2Request{Id: *environmentID})
	if err != nil {
		t.Fatal("Failed to get the shared environment:", err)
	}
	name, suffix := cloneEnvironmentName(t)
	created, err := envClient.CreateEnvironmentV2(ctx, &environmentproto.CreateEnvironmentV2Request{
		Name:        name,
		UrlCode:     prefixID + "-clone-" + suffix,
		Description: "Target of the feature clone e2e tests",
		ProjectId:   shared.Environment.ProjectId,
	})
	if err != nil {
		t.Fatal("Failed to create the clone target environment:", err)
	}
	id := created.Environment.Id
	t.Cleanup(func() {
		archiveEnvironment(t, id)
	})
	return id
}

func archiveEnvironment(t *testing.T, id string) {
	t.Helper()
	envClient := newEnvironmentClient(t)
	defer envClient.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if _, err := envClient.ArchiveEnvironmentV2(ctx, &environmentproto.ArchiveEnvironmentV2Request{Id: id}); err != nil {
		t.Errorf("Failed to archive the clone target environment %s: %v", id, err)
	}
}

// cloneEnvironmentName returns "<prefix>[-<test id>]-clone-env-<suffix>" within
// the name length limit; a long test ID shortens the suffix.
func cloneEnvironmentName(t *testing.T) (name, suffix string) {
	t.Helper()
	base := prefixID + "-clone-env-"
	if *testID != "" {
		base = prefixID + "-" + *testID + "-clone-env-"
	}
	room := maxEnvironmentNameLength - len(base)
	if room < minEnvironmentSuffixLength {
		t.Fatalf("test ID %q is too long: the environment name %q leaves %d bytes for a suffix, need %d",
			*testID, base, room, minEnvironmentSuffixLength)
	}
	suffix = strings.ReplaceAll(newUUID(t), "-", "")
	if room < len(suffix) {
		suffix = suffix[:room]
	}
	return base + suffix, suffix
}
