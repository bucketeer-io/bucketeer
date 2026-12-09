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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/metadata"

	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	accstorage "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	tokentesting "github.com/bucketeer-io/bucketeer/v2/pkg/token/testing"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	authproto "github.com/bucketeer-io/bucketeer/v2/proto/auth"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
)

func TestAuthService_ExchangeAPIKey(t *testing.T) {
	t.Parallel()
	const (
		rawAPIKey  = "0123456789abcdef0123456789abcdef"
		maintainer = "maintainer@example.com"
	)
	privateKeyPath, publicKeyPath := tokentesting.WriteKeyPair(t)
	signer, err := token.NewSigner(privateKeyPath)
	require.NoError(t, err)
	service := newAuthTypeTestService(t, nil)
	service.signer = signer
	service.verifier, err = token.NewVerifier(publicKeyPath, service.issuer, service.audience)
	require.NoError(t, err)
	now := time.Now()
	serviceToken := func(subject string) string {
		raw, err := signer.SignServiceToken(&token.ServiceToken{
			Issuer:   service.issuer,
			Subject:  subject,
			Audience: service.audience,
			Expiry:   now.Add(time.Hour),
			IssuedAt: now,
			ID:       "token-" + subject,
		})
		require.NoError(t, err)
		return raw
	}
	legacyServiceToken, err := signer.SignAccessToken(&token.AccessToken{
		Issuer:         service.issuer,
		Audience:       service.audience,
		Email:          "service@example.com",
		Expiry:         now.Add(time.Hour),
		IssuedAt:       now,
		IsSystemAdmin:  true,
		IsServiceToken: true,
	})
	require.NoError(t, err)
	accessToken, err := signer.SignAccessToken(&token.AccessToken{
		Issuer:   service.issuer,
		Audience: service.audience,
		Email:    "user@example.com",
		Expiry:   now.Add(time.Hour),
		IssuedAt: now,
	})
	require.NoError(t, err)
	withBearer := func(raw string) context.Context {
		return metadata.NewIncomingContext(context.Background(), metadata.Pairs("authorization", "bearer "+raw))
	}
	envAPIKey := func(role accountproto.APIKey_Role, keyDisabled, envDisabled bool) *accdomain.EnvironmentAPIKey {
		return &accdomain.EnvironmentAPIKey{EnvironmentAPIKey: &accountproto.EnvironmentAPIKey{
			ApiKey: &accountproto.APIKey{
				Id:         "key-1",
				Name:       "ci",
				Role:       role,
				Disabled:   keyDisabled,
				Maintainer: maintainer,
				ApiKey:     rawAPIKey,
			},
			EnvironmentDisabled: envDisabled,
			Environment:         &environmentproto.EnvironmentV2{Id: "env-1", OrganizationId: "org-1"},
		}}
	}

	patterns := []struct {
		desc        string
		ctx         context.Context
		apiKey      string
		setup       func(*accstoragemock.MockAccountStorage)
		expectedErr error
	}{
		{
			desc:        "err: no token",
			ctx:         context.Background(),
			apiKey:      rawAPIKey,
			expectedErr: statusUnauthenticated.Err(),
		},
		{
			desc:        "err: access token",
			ctx:         withBearer(accessToken),
			apiKey:      rawAPIKey,
			expectedErr: statusAccessDenied.Err(),
		},
		{
			desc:        "err: another service's token",
			ctx:         withBearer(serviceToken("batch")),
			apiKey:      rawAPIKey,
			expectedErr: statusAccessDenied.Err(),
		},
		{
			desc:        "err: missing api key",
			ctx:         withBearer(serviceToken("api")),
			expectedErr: statusMissingAPIKey.Err(),
		},
		{
			desc:   "err: api key not found",
			ctx:    withBearer(serviceToken("api")),
			apiKey: rawAPIKey,
			setup: func(s *accstoragemock.MockAccountStorage) {
				s.EXPECT().GetEnvironmentAPIKey(gomock.Any(), rawAPIKey).Return(nil, accstorage.ErrAPIKeyNotFound)
			},
			expectedErr: statusAPIKeyNotFound.Err(),
		},
		{
			desc:   "err: disabled api key",
			ctx:    withBearer(serviceToken("api")),
			apiKey: rawAPIKey,
			setup: func(s *accstoragemock.MockAccountStorage) {
				s.EXPECT().GetEnvironmentAPIKey(gomock.Any(), rawAPIKey).
					Return(envAPIKey(accountproto.APIKey_PUBLIC_API_WRITE, true, false), nil)
			},
			expectedErr: statusAPIKeyDisabled.Err(),
		},
		{
			desc:   "err: disabled environment",
			ctx:    withBearer(serviceToken("api")),
			apiKey: rawAPIKey,
			setup: func(s *accstoragemock.MockAccountStorage) {
				s.EXPECT().GetEnvironmentAPIKey(gomock.Any(), rawAPIKey).
					Return(envAPIKey(accountproto.APIKey_PUBLIC_API_WRITE, false, true), nil)
			},
			expectedErr: statusAPIKeyDisabled.Err(),
		},
		{
			desc:   "err: sdk key",
			ctx:    withBearer(serviceToken("api")),
			apiKey: rawAPIKey,
			setup: func(s *accstoragemock.MockAccountStorage) {
				s.EXPECT().GetEnvironmentAPIKey(gomock.Any(), rawAPIKey).
					Return(envAPIKey(accountproto.APIKey_SDK_SERVER, false, false), nil)
			},
			expectedErr: statusAPIKeyNotDelegable.Err(),
		},
		{
			desc:   "err: key without a maintainer",
			ctx:    withBearer(serviceToken("api")),
			apiKey: rawAPIKey,
			setup: func(s *accstoragemock.MockAccountStorage) {
				key := envAPIKey(accountproto.APIKey_PUBLIC_API_WRITE, false, false)
				key.ApiKey.Maintainer = ""
				s.EXPECT().GetEnvironmentAPIKey(gomock.Any(), rawAPIKey).Return(key, nil)
			},
			expectedErr: statusAPIKeyNotDelegable.Err(),
		},
		{
			desc:   "success: api service token",
			ctx:    withBearer(serviceToken("api")),
			apiKey: rawAPIKey,
			setup: func(s *accstoragemock.MockAccountStorage) {
				s.EXPECT().GetEnvironmentAPIKey(gomock.Any(), rawAPIKey).
					Return(envAPIKey(accountproto.APIKey_PUBLIC_API_WRITE, false, false), nil)
			},
		},
		{
			desc:   "success: legacy service token",
			ctx:    withBearer(legacyServiceToken),
			apiKey: rawAPIKey,
			setup: func(s *accstoragemock.MockAccountStorage) {
				s.EXPECT().GetEnvironmentAPIKey(gomock.Any(), rawAPIKey).
					Return(envAPIKey(accountproto.APIKey_PUBLIC_API_READ_ONLY, false, false), nil)
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockController := gomock.NewController(t)
			accountStorage := accstoragemock.NewMockAccountStorage(mockController)
			if p.setup != nil {
				p.setup(accountStorage)
			}
			s := *service
			s.accountStorage = accountStorage
			resp, err := s.ExchangeAPIKey(p.ctx, &authproto.ExchangeAPIKeyRequest{ApiKey: p.apiKey})
			if p.expectedErr != nil {
				require.Error(t, err)
				assert.Equal(t, p.expectedErr.Error(), err.Error())
				assert.Nil(t, resp)
				return
			}
			require.NoError(t, err)
			delegated, err := s.verifier.VerifyDelegatedToken(resp.DelegatedToken)
			require.NoError(t, err)
			assert.Equal(t, maintainer, delegated.Email)
			assert.Equal(t, maintainer, delegated.Subject)
			assert.Equal(t, "key-1", delegated.APIKeyID)
			assert.Equal(t, "ci", delegated.APIKeyName)
			assert.Equal(t, accdomain.ObfuscateAPIKey(rawAPIKey), delegated.APIKeyToken)
			assert.Equal(t, "env-1", delegated.EnvironmentID)
			assert.Equal(t, "org-1", delegated.OrganizationID)
			assert.Equal(t, delegated.Expiry.Unix(), resp.ExpiresAt)
			assert.InDelta(t, now.Add(delegatedTokenTTL).Unix(), resp.ExpiresAt, 5)
		})
	}
}
