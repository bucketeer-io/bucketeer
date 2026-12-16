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

package environment

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	environmentclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
)

const (
	// The project tests disable and convert their target, so they run on a
	// project of their own rather than on the shared one. Projects cannot be
	// deleted, so it is created once and found again on later runs.
	lifecycleProjectURLCode = "e2e-environment-tests"
	lifecycleProjectName    = "E2E environment tests"
	fixtureListPageSize     = int64(100)
	// The environment test archives its target, so each run creates one of
	// its own in the shared project. The name carries the test ID, and the
	// e2e data cleanup removes it by the "lifecycle-env-" kind.
	lifecycleEnvironmentKind   = "lifecycle-env-"
	e2eNamePrefix              = "e2e-test"
	maxEnvironmentNameLength   = 50
	minEnvironmentSuffixLength = 8
)

var (
	lifecycleProjectOnce sync.Once
	lifecycleProject     string
	lifecycleProjectErr  error
)

func TestDisableAndEnableProject(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()
	id := lifecycleProjectID(t)
	t.Cleanup(func() { enableProjectIfDisabled(t, id) })

	if _, err := c.DisableProject(ctx, &environmentproto.DisableProjectRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if p := getProject(ctx, t, c, id); !p.Disabled {
		t.Fatalf("project %s is not disabled after DisableProject", id)
	}

	if _, err := c.EnableProject(ctx, &environmentproto.EnableProjectRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if p := getProject(ctx, t, c, id); p.Disabled {
		t.Fatalf("project %s is still disabled after EnableProject", id)
	}
}

func TestConvertTrialProject(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()
	id := lifecycleProjectID(t)
	waitForNextSecond(getProject(ctx, t, c, id).UpdatedAt)

	if _, err := c.ConvertTrialProject(ctx, &environmentproto.ConvertTrialProjectRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	if p := getProject(ctx, t, c, id); p.Trial {
		t.Fatalf("project %s is still a trial after ConvertTrialProject", id)
	}
}

func TestConvertTrialOrganization(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *sysAdminAccessTokenPath)
	defer c.Close()
	id := defaultOrganizationID
	before, err := c.GetOrganization(ctx, &environmentproto.GetOrganizationRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	waitForNextSecond(before.Organization.UpdatedAt)

	if _, err := c.ConvertTrialOrganization(ctx, &environmentproto.ConvertTrialOrganizationRequest{Id: id}); err != nil {
		t.Fatal(err)
	}
	resp, err := c.GetOrganization(ctx, &environmentproto.GetOrganizationRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Organization.Trial {
		t.Fatalf("organization %s is still a trial after ConvertTrialOrganization", id)
	}
}

func TestArchiveAndUnarchiveEnvironmentV2(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()
	id := createLifecycleEnvironment(t)

	if _, err := c.ArchiveEnvironmentV2(ctx, &environmentproto.ArchiveEnvironmentV2Request{Id: id}); err != nil {
		t.Fatal(err)
	}
	if e := getEnvironment(ctx, t, c, id); !e.Archived {
		t.Fatalf("environment %s is not archived after ArchiveEnvironmentV2", id)
	}

	if _, err := c.UnarchiveEnvironmentV2(ctx, &environmentproto.UnarchiveEnvironmentV2Request{Id: id}); err != nil {
		t.Fatal(err)
	}
	if e := getEnvironment(ctx, t, c, id); e.Archived {
		t.Fatalf("environment %s is still archived after UnarchiveEnvironmentV2", id)
	}
}

// lifecycleProjectID returns the ID of the project the project tests work
// on, creating it in the e2e organization when it does not exist yet.
func lifecycleProjectID(t *testing.T) string {
	t.Helper()
	lifecycleProjectOnce.Do(func() {
		lifecycleProject, lifecycleProjectErr = ensureLifecycleProject(t)
	})
	if lifecycleProjectErr != nil {
		t.Fatal("Failed to set up the project:", lifecycleProjectErr)
	}
	return lifecycleProject
}

func ensureLifecycleProject(t *testing.T) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()

	id, err := findProjectID(ctx, c)
	if err != nil || id != "" {
		return id, err
	}
	created, err := c.CreateProject(ctx, &environmentproto.CreateProjectRequest{
		OrganizationId: *organizationID,
		Name:           lifecycleProjectName,
		UrlCode:        lifecycleProjectURLCode,
		Description:    "Project of the environment e2e tests",
	})
	if err != nil {
		return "", fmt.Errorf("create project: %w", err)
	}
	return created.Project.Id, nil
}

// enableProjectIfDisabled restores the project a failed test left disabled.
func enableProjectIfDisabled(t *testing.T, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()
	if !getProject(ctx, t, c, id).Disabled {
		return
	}
	if _, err := c.EnableProject(ctx, &environmentproto.EnableProjectRequest{Id: id}); err != nil {
		t.Errorf("Failed to enable the project %s again: %v", id, err)
	}
}

// createLifecycleEnvironment creates an environment of this run in the
// shared project and archives it when the test ends, so the e2e data
// cleanup can remove it.
func createLifecycleEnvironment(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()

	shared, err := c.GetEnvironmentV2(ctx, &environmentproto.GetEnvironmentV2Request{Id: *environmentID})
	if err != nil {
		t.Fatal("Failed to get the shared environment:", err)
	}
	name, suffix := lifecycleEnvironmentName(t)
	created, err := c.CreateEnvironmentV2(ctx, &environmentproto.CreateEnvironmentV2Request{
		Name:        name,
		UrlCode:     e2eNamePrefix + "-lifecycle-" + suffix,
		Description: "Environment of the environment e2e tests",
		ProjectId:   shared.Environment.ProjectId,
	})
	if err != nil {
		t.Fatal("Failed to create the environment:", err)
	}
	id := created.Environment.Id
	t.Cleanup(func() { archiveEnvironmentIfActive(t, id) })
	return id
}

// lifecycleEnvironmentName builds a name of at most maxEnvironmentNameLength
// bytes: the e2e prefix, the test ID, the kind and a suffix unique to this
// run. The suffix alone is safe for a URL code, the test ID may not be.
func lifecycleEnvironmentName(t *testing.T) (name, suffix string) {
	t.Helper()
	base := e2eNamePrefix + "-" + lifecycleEnvironmentKind
	if *testID != "" {
		base = e2eNamePrefix + "-" + *testID + "-" + lifecycleEnvironmentKind
	}
	suffix = strconv.FormatInt(time.Now().UnixNano(), 36)
	if room := maxEnvironmentNameLength - len(base); room < len(suffix) {
		if room < minEnvironmentSuffixLength {
			t.Fatalf("test ID %q is too long: the environment name %q leaves %d bytes for a suffix, need %d",
				*testID, base, room, minEnvironmentSuffixLength)
		}
		suffix = suffix[len(suffix)-room:]
	}
	return base + suffix, suffix
}

func archiveEnvironmentIfActive(t *testing.T, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()
	if getEnvironment(ctx, t, c, id).Archived {
		return
	}
	if _, err := c.ArchiveEnvironmentV2(ctx, &environmentproto.ArchiveEnvironmentV2Request{Id: id}); err != nil {
		t.Errorf("Failed to archive the environment %s: %v", id, err)
	}
}

func findProjectID(ctx context.Context, c environmentclient.Client) (string, error) {
	resp, err := c.ListProjectsV2(ctx, &environmentproto.ListProjectsV2Request{
		OrganizationId: *organizationID,
		SearchKeyword:  lifecycleProjectURLCode,
		PageSize:       fixtureListPageSize,
	})
	if err != nil {
		return "", fmt.Errorf("list projects: %w", err)
	}
	for _, p := range resp.Projects {
		if p.UrlCode == lifecycleProjectURLCode {
			return p.Id, nil
		}
	}
	return "", nil
}

// waitForNextSecond returns once the clock has passed the given update time.
// Converting a trial that is already converted changes nothing but updated_at,
// and an update within the same second changes no row, which the API reports
// as not found (#3159).
func waitForNextSecond(updatedAt int64) {
	if wait := time.Until(time.Unix(updatedAt+1, 0)); wait > 0 {
		time.Sleep(wait)
	}
}

func getProject(
	ctx context.Context,
	t *testing.T,
	c environmentclient.Client,
	id string,
) *environmentproto.Project {
	t.Helper()
	resp, err := c.GetProject(ctx, &environmentproto.GetProjectRequest{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Project
}

func getEnvironment(
	ctx context.Context,
	t *testing.T,
	c environmentclient.Client,
	id string,
) *environmentproto.EnvironmentV2 {
	t.Helper()
	resp, err := c.GetEnvironmentV2(ctx, &environmentproto.GetEnvironmentV2Request{Id: id})
	if err != nil {
		t.Fatal(err)
	}
	return resp.Environment
}
