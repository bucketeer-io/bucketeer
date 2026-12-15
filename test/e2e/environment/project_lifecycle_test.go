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
	"sync"
	"testing"
	"time"

	environmentclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
)

const (
	// The lifecycle tests disable, convert and archive their targets, so
	// they run on a project and an environment of their own rather than on
	// the shared ones. Projects cannot be deleted, so the fixture is created
	// once and found again on later runs.
	lifecycleProjectURLCode     = "e2e-environment-tests"
	lifecycleEnvironmentURLCode = "e2e-environment-tests"
	lifecycleFixtureName        = "E2E environment tests"
	fixtureListPageSize         = int64(100)
)

var (
	lifecycleFixtureOnce sync.Once
	lifecycleProject     string
	lifecycleEnvironment string
	lifecycleFixtureErr  error
)

func TestDisableAndEnableProject(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()
	id, _ := lifecycleFixture(t)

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
	id, _ := lifecycleFixture(t)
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
	_, id := lifecycleFixture(t)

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

// lifecycleFixture returns the IDs of the project and the environment the
// lifecycle tests work on, creating them in the e2e organization when they do
// not exist yet.
func lifecycleFixture(t *testing.T) (projectID, environmentID string) {
	t.Helper()
	lifecycleFixtureOnce.Do(func() {
		lifecycleProject, lifecycleEnvironment, lifecycleFixtureErr = ensureLifecycleFixture(t)
	})
	if lifecycleFixtureErr != nil {
		t.Fatal("Failed to set up the project and the environment:", lifecycleFixtureErr)
	}
	return lifecycleProject, lifecycleEnvironment
}

func ensureLifecycleFixture(t *testing.T) (projectID, environmentID string, err error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newEnvironmentClient(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()

	projectID, err = findProjectID(ctx, c)
	if err != nil {
		return "", "", err
	}
	if projectID == "" {
		created, err := c.CreateProject(ctx, &environmentproto.CreateProjectRequest{
			OrganizationId: *organizationID,
			Name:           lifecycleFixtureName,
			UrlCode:        lifecycleProjectURLCode,
			Description:    "Project of the environment e2e tests",
		})
		if err != nil {
			return "", "", fmt.Errorf("create project: %w", err)
		}
		projectID = created.Project.Id
	}

	environmentID, err = findEnvironmentID(ctx, c, projectID)
	if err != nil {
		return "", "", err
	}
	if environmentID == "" {
		created, err := c.CreateEnvironmentV2(ctx, &environmentproto.CreateEnvironmentV2Request{
			Name:        lifecycleFixtureName,
			UrlCode:     lifecycleEnvironmentURLCode,
			Description: "Environment of the environment e2e tests",
			ProjectId:   projectID,
		})
		if err != nil {
			return "", "", fmt.Errorf("create environment: %w", err)
		}
		environmentID = created.Environment.Id
	}
	return projectID, environmentID, nil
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

func findEnvironmentID(ctx context.Context, c environmentclient.Client, projectID string) (string, error) {
	resp, err := c.ListEnvironmentsV2(ctx, &environmentproto.ListEnvironmentsV2Request{
		OrganizationId: *organizationID,
		ProjectId:      projectID,
		PageSize:       fixtureListPageSize,
	})
	if err != nil {
		return "", fmt.Errorf("list environments: %w", err)
	}
	for _, e := range resp.Environments {
		if e.UrlCode == lifecycleEnvironmentURLCode {
			return e.Id, nil
		}
	}
	return "", nil
}

// waitForNextSecond returns once the clock has passed the given update time.
// Converting a trial that is already converted changes nothing but updated_at,
// and an update within the same second changes no row, which the API reports
// as not found.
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
