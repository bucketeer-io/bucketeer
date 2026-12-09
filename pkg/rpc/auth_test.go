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

package rpc

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	tokentesting "github.com/bucketeer-io/bucketeer/v2/pkg/token/testing"
)

func TestAuthUnaryServerInterceptor(t *testing.T) {
	t.Parallel()
	const (
		issuer   = "test-issuer"
		audience = "test-audience"
		email    = "user@example.com"
	)
	privateKeyPath, publicKeyPath := tokentesting.WriteKeyPair(t)
	signer, err := token.NewSigner(privateKeyPath)
	require.NoError(t, err)
	verifier, err := token.NewVerifier(publicKeyPath, issuer, audience)
	require.NoError(t, err)
	now := time.Now()
	accessToken, err := signer.SignAccessToken(&token.AccessToken{
		Issuer:   issuer,
		Audience: audience,
		Email:    email,
		Expiry:   now.Add(time.Hour),
		IssuedAt: now,
	})
	require.NoError(t, err)
	legacyServiceToken, err := signer.SignAccessToken(&token.AccessToken{
		Issuer:         issuer,
		Audience:       audience,
		Email:          email,
		Expiry:         now.Add(time.Hour),
		IssuedAt:       now,
		IsSystemAdmin:  true,
		IsServiceToken: true,
	})
	require.NoError(t, err)
	serviceToken, err := signer.SignServiceToken(&token.ServiceToken{
		Issuer:   issuer,
		Subject:  "batch",
		Audience: audience,
		Email:    email,
		Expiry:   now.Add(time.Hour),
		IssuedAt: now,
		ID:       "token-1",
	})
	require.NoError(t, err)
	serviceTokenWithoutEmail, err := signer.SignServiceToken(&token.ServiceToken{
		Issuer:   issuer,
		Subject:  "batch",
		Audience: audience,
		Expiry:   now.Add(time.Hour),
		IssuedAt: now,
		ID:       "token-2",
	})
	require.NoError(t, err)
	expiredServiceToken, err := signer.SignServiceToken(&token.ServiceToken{
		Issuer:   issuer,
		Subject:  "batch",
		Audience: audience,
		Expiry:   now.Add(-time.Hour),
		IssuedAt: now.Add(-2 * time.Hour),
		ID:       "token-3",
	})
	require.NoError(t, err)
	refreshToken, err := signer.SignRefreshToken(&token.RefreshToken{
		Email:    email,
		Expiry:   now.Add(time.Hour),
		IssuedAt: now,
	})
	require.NoError(t, err)

	patterns := []struct {
		desc          string
		authorization string
		expected      *token.AccessToken
		expectedCode  codes.Code
		expectedErr   string
	}{
		{
			desc:          "success: access token",
			authorization: "bearer " + accessToken,
			expected: &token.AccessToken{
				Issuer:   issuer,
				Audience: audience,
				Email:    email,
				TokenUse: token.TokenUseAccess,
			},
		},
		{
			desc:          "success: legacy service token",
			authorization: "bearer " + legacyServiceToken,
			expected: &token.AccessToken{
				Issuer:         issuer,
				Audience:       audience,
				Email:          email,
				IsSystemAdmin:  true,
				IsServiceToken: true,
				TokenUse:       token.TokenUseAccess,
			},
		},
		{
			desc:          "success: service token is presented with the legacy flags",
			authorization: "bearer " + serviceToken,
			expected: &token.AccessToken{
				Issuer:         issuer,
				Subject:        "batch",
				Audience:       audience,
				Email:          email,
				IsSystemAdmin:  true,
				IsServiceToken: true,
				TokenUse:       token.TokenUseService,
			},
		},
		{
			desc:          "success: service token without an email is identified by its subject",
			authorization: "bearer " + serviceTokenWithoutEmail,
			expected: &token.AccessToken{
				Issuer:         issuer,
				Subject:        "batch",
				Audience:       audience,
				Email:          "batch",
				IsSystemAdmin:  true,
				IsServiceToken: true,
				TokenUse:       token.TokenUseService,
			},
		},
		{
			desc:          "err: expired service token reports the expiry",
			authorization: "bearer " + expiredServiceToken,
			expectedCode:  codes.Unauthenticated,
			expectedErr:   "service token: token is expired",
		},
		{
			desc:          "err: refresh token",
			authorization: "bearer " + refreshToken,
			expectedCode:  codes.Unauthenticated,
		},
		{
			desc:          "err: malformed token",
			authorization: "bearer not-a-jwt",
			expectedCode:  codes.Unauthenticated,
		},
		{
			desc:         "err: missing token",
			expectedCode: codes.Unauthenticated,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if p.authorization != "" {
				ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", p.authorization))
			}
			var got *token.AccessToken
			handler := func(ctx context.Context, req interface{}) (interface{}, error) {
				got, _ = GetAccessToken(ctx)
				return nil, nil
			}
			info := &grpc.UnaryServerInfo{FullMethod: "/bucketeer.feature.FeatureService/GetFeature"}
			_, err := AuthUnaryServerInterceptor(verifier, zap.NewNop())(ctx, nil, info, handler)
			if p.expectedCode != codes.OK {
				require.Error(t, err)
				assert.Equal(t, p.expectedCode, status.Code(err))
				if p.expectedErr != "" {
					assert.Contains(t, err.Error(), p.expectedErr)
				}
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, p.expected.Issuer, got.Issuer)
			assert.Equal(t, p.expected.Subject, got.Subject)
			assert.Equal(t, p.expected.Audience, got.Audience)
			assert.Equal(t, p.expected.Email, got.Email)
			assert.Equal(t, p.expected.IsSystemAdmin, got.IsSystemAdmin)
			assert.Equal(t, p.expected.IsServiceToken, got.IsServiceToken)
			assert.Equal(t, p.expected.TokenUse, got.TokenUse)
			assert.True(t, now.Add(time.Hour).Equal(got.Expiry))
		})
	}
}

func TestAuthUnaryServerInterceptorReportsPublicListener(t *testing.T) {
	t.Parallel()
	const (
		issuer   = "test-issuer"
		audience = "test-audience"
		email    = "batch@example.com"
	)
	privateKeyPath, publicKeyPath := tokentesting.WriteKeyPair(t)
	signer, err := token.NewSigner(privateKeyPath)
	require.NoError(t, err)
	verifier, err := token.NewVerifier(publicKeyPath, issuer, audience)
	require.NoError(t, err)
	now := time.Now()
	accessToken, err := signer.SignAccessToken(&token.AccessToken{
		Issuer:   issuer,
		Audience: audience,
		Email:    email,
		Expiry:   now.Add(time.Hour),
		IssuedAt: now,
	})
	require.NoError(t, err)
	legacyServiceToken, err := signer.SignAccessToken(&token.AccessToken{
		Issuer:         issuer,
		Audience:       audience,
		Email:          email,
		Expiry:         now.Add(time.Hour),
		IssuedAt:       now,
		IsSystemAdmin:  true,
		IsServiceToken: true,
	})
	require.NoError(t, err)
	serviceToken, err := signer.SignServiceToken(&token.ServiceToken{
		Issuer:   issuer,
		Subject:  "batch",
		Audience: audience,
		Email:    email,
		Expiry:   now.Add(time.Hour),
		IssuedAt: now,
		ID:       "token-1",
	})
	require.NoError(t, err)

	// Each case calls its own method so the counter is read per case.
	patterns := []struct {
		desc             string
		authorization    string
		listener         string
		fullMethod       string
		expectedReported bool
	}{
		{
			desc:             "reported: service token through the public listener",
			authorization:    "bearer " + serviceToken,
			listener:         PublicListener,
			fullMethod:       "/bucketeer.feature.FeatureService/ReportServiceToken",
			expectedReported: true,
		},
		{
			desc:             "reported: legacy service token through the public listener",
			authorization:    "bearer " + legacyServiceToken,
			listener:         PublicListener,
			fullMethod:       "/bucketeer.feature.FeatureService/ReportLegacyServiceToken",
			expectedReported: true,
		},
		{
			desc:          "not reported: service token without the mark",
			authorization: "bearer " + serviceToken,
			fullMethod:    "/bucketeer.feature.FeatureService/NoMark",
		},
		{
			desc:          "not reported: service token through another listener",
			authorization: "bearer " + serviceToken,
			listener:      "internal",
			fullMethod:    "/bucketeer.feature.FeatureService/OtherListener",
		},
		{
			desc:          "not reported: access token through the public listener",
			authorization: "bearer " + accessToken,
			listener:      PublicListener,
			fullMethod:    "/bucketeer.feature.FeatureService/AccessToken",
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			pairs := []string{"authorization", p.authorization}
			if p.listener != "" {
				pairs = append(pairs, ListenerHeader, p.listener)
			}
			ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(pairs...))
			handler := func(ctx context.Context, req interface{}) (interface{}, error) {
				return nil, nil
			}
			info := &grpc.UnaryServerInfo{FullMethod: p.fullMethod}
			core, logs := observer.New(zapcore.WarnLevel)
			_, err := AuthUnaryServerInterceptor(verifier, zap.New(core))(ctx, nil, info, handler)
			require.NoError(t, err)
			service, method := splitFullMethodName(p.fullMethod)
			count := testutil.ToFloat64(publicListenerServiceTokenCounter.WithLabelValues(service, method))
			if !p.expectedReported {
				assert.Equal(t, float64(0), count)
				assert.Equal(t, 0, logs.Len())
				return
			}
			assert.Equal(t, float64(1), count)
			require.Equal(t, 1, logs.Len())
			entry := logs.All()[0]
			assert.Equal(t, "Service token arrived through the public listener", entry.Message)
			fields := entry.ContextMap()
			assert.Equal(t, service, fields["service"])
			assert.Equal(t, method, fields["method"])
			assert.Equal(t, email, fields["subject"])
		})
	}
}
