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

package account

import (
	"context"
	"fmt"
	"testing"
	"time"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

// The key is created in the shared e2e environment with the e2e-test name
// prefix, so hack/delete-e2e-data-* remove it after the run.
func TestCreateGetAndListAPIKey(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newAccountClientWithToken(t, *orgOwnerDefaultAccessTokenPath)
	defer c.Close()

	name := fmt.Sprintf("%s-%s-api-key-%d-%s", e2eAccountAddressPrefix, *testID, time.Now().UnixNano(), randomString())
	createResp, err := c.CreateAPIKey(ctx, &accountproto.CreateAPIKeyRequest{
		EnvironmentId: *environmentID,
		Name:          name,
		Role:          accountproto.APIKey_PUBLIC_API_READ_ONLY,
		Description:   "API key created by the account e2e tests",
	})
	if err != nil {
		t.Fatal("Failed to create API key:", err)
	}
	created := createResp.ApiKey

	getResp, err := c.GetAPIKey(ctx, &accountproto.GetAPIKeyRequest{
		Id:            created.Id,
		EnvironmentId: *environmentID,
	})
	if err != nil {
		t.Fatal("Failed to get API key:", err)
	}
	if getResp.ApiKey.Name != name {
		t.Fatalf("Incorrect name. Expected: %s actual: %s", name, getResp.ApiKey.Name)
	}

	listResp, err := c.ListAPIKeys(ctx, &accountproto.ListAPIKeysRequest{
		OrganizationId: *organizationID,
		EnvironmentIds: []string{*environmentID},
		SearchKeyword:  name,
		PageSize:       listPageSize,
	})
	if err != nil {
		t.Fatal("Failed to list API keys:", err)
	}
	found := false
	for _, k := range listResp.ApiKeys {
		if k.Id == created.Id {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("API key %s not found in the list of %d keys", created.Id, len(listResp.ApiKeys))
	}

	// GetEnvironmentAPIKey resolves a key to its environment for the gateway,
	// so it is open to system admins only.
	sysAdmin := newAccountClientWithToken(t, *sysAdminAccessTokenPath)
	defer sysAdmin.Close()
	envKeyResp, err := sysAdmin.GetEnvironmentAPIKey(ctx, &accountproto.GetEnvironmentAPIKeyRequest{
		ApiKey: created.ApiKey,
	})
	if err != nil {
		t.Fatal("Failed to get environment API key:", err)
	}
	if envKeyResp.EnvironmentApiKey.Environment.Id != *environmentID {
		t.Fatalf("Incorrect environment. Expected: %s actual: %s",
			*environmentID, envKeyResp.EnvironmentApiKey.Environment.Id)
	}
}

func TestGetMyOrganizations(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newAccountClientWithToken(t, *orgOwnerE2EAccessTokenPath)
	defer c.Close()

	resp, err := c.GetMyOrganizations(ctx, &accountproto.GetMyOrganizationsRequest{})
	if err != nil {
		t.Fatal("Failed to get my organizations:", err)
	}
	// The owner belongs to the default and the e2e organizations; other
	// packages archive or disable the e2e one for a moment, so the test only
	// checks that nothing else comes back.
	if len(resp.Organizations) == 0 {
		t.Fatal("The e2e owner belongs to no organization")
	}
	for _, o := range resp.Organizations {
		if o.Id != *organizationID && o.Id != defaultOrganizationID {
			t.Fatalf("Unexpected organization %s for the e2e owner", o.Id)
		}
	}
}
