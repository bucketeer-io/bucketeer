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

	authclient "github.com/bucketeer-io/bucketeer/v2/pkg/auth/client"
	rpcclient "github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	authproto "github.com/bucketeer-io/bucketeer/v2/proto/auth"
)

func TestGetDemoSiteStatus(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newAuthClient(t)
	defer c.Close()

	if _, err := c.GetDemoSiteStatus(ctx, &authproto.GetDemoSiteStatusRequest{}); err != nil {
		t.Fatal("Failed to get the demo site status:", err)
	}
}

func TestGetAuthenticationURL(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newAuthClient(t)
	defer c.Close()

	resp, err := c.GetAuthenticationURL(ctx, &authproto.GetAuthenticationURLRequest{
		State:       uniqueSuffix(),
		RedirectUrl: "http://localhost:8000/auth/callback",
		Type:        authproto.AuthType_AUTH_TYPE_GOOGLE,
	})
	if err != nil {
		t.Fatal("Failed to get the authentication URL:", err)
	}
	if resp.Url == "" {
		t.Fatal("The authentication URL is empty")
	}
}

func newAuthClient(t *testing.T) authclient.Client {
	t.Helper()
	c, err := authclient.NewClient(
		fmt.Sprintf("%s:%d", *webGatewayAddr, *webGatewayPort),
		*webGatewayCert,
		rpcclient.WithDialTimeout(30*time.Second),
		rpcclient.WithBlock(),
	)
	if err != nil {
		t.Fatal("Failed to create auth client:", err)
	}
	return c
}
