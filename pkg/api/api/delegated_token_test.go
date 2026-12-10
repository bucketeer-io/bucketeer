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
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/metadata"

	authclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/auth/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/role"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	authproto "github.com/bucketeer-io/bucketeer/v2/proto/auth"
)

func TestRelayContext(t *testing.T) {
	t.Parallel()
	tokenPath := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("service-token"), 0o600))
	creds, err := client.NewPerRPCCredentials(tokenPath)
	require.NoError(t, err)
	bearer := func(ctx context.Context) string {
		md, err := creds.GetRequestMetadata(ctx)
		require.NoError(t, err)
		return md["authorization"]
	}
	// The cached key is obfuscated; the request carries the key itself.
	const rawKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	envAPIKey := &accountproto.EnvironmentAPIKey{
		ApiKey: &accountproto.APIKey{
			Id:         "key-id",
			ApiKey:     "0123....cdef",
			Maintainer: "maintainer@bucketeer.io",
			Name:       "key-1",
		},
	}
	exchanged := func(expiresAt time.Time) *authproto.ExchangeAPIKeyResponse {
		return &authproto.ExchangeAPIKeyResponse{DelegatedToken: "delegated-token", ExpiresAt: expiresAt.Unix()}
	}

	patterns := []struct {
		desc             string
		setup            func(*authclientmock.MockClient)
		calls            int
		expectedBearer   string
		expectedMetadata bool
	}{
		{
			desc: "the delegated token is sent and kept for the next call",
			setup: func(m *authclientmock.MockClient) {
				m.EXPECT().ExchangeAPIKey(gomock.Any(), &authproto.ExchangeAPIKeyRequest{ApiKey: rawKey}).
					Return(exchanged(time.Now().Add(5*time.Minute)), nil).Times(1)
			},
			calls:          2,
			expectedBearer: "bearer delegated-token",
		},
		{
			desc: "a token about to expire is exchanged on every call",
			setup: func(m *authclientmock.MockClient) {
				m.EXPECT().ExchangeAPIKey(gomock.Any(), gomock.Any()).
					Return(exchanged(time.Now().Add(30*time.Second)), nil).Times(2)
			},
			calls:          2,
			expectedBearer: "bearer delegated-token",
		},
		{
			desc: "the metadata and the service token are sent while the exchange fails",
			setup: func(m *authclientmock.MockClient) {
				m.EXPECT().ExchangeAPIKey(gomock.Any(), gomock.Any()).
					Return(nil, errors.New("auth unavailable")).Times(2)
			},
			calls:            2,
			expectedBearer:   "bearer service-token",
			expectedMetadata: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			s := newGrpcGatewayServiceWithMock(t, mockController)
			authClient := authclientmock.NewMockClient(mockController)
			p.setup(authClient)
			s.authClient = authClient
			for i := 0; i < p.calls; i++ {
				ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", rawKey))
				// Metadata set by the caller must not reach the services.
				ctx = metadata.NewOutgoingContext(ctx, metadata.Pairs(role.APIKeyMaintainerMDKey, "other@bucketeer.io"))
				ctx = s.relayContext(ctx, envAPIKey)
				assert.Equal(t, p.expectedBearer, bearer(ctx))
				md, _ := metadata.FromOutgoingContext(ctx)
				if p.expectedMetadata {
					assert.Equal(t, []string{"maintainer@bucketeer.io"}, md.Get(role.APIKeyMaintainerMDKey))
				} else {
					assert.Empty(t, md.Get(role.APIKeyMaintainerMDKey))
				}
			}
		})
	}
}
