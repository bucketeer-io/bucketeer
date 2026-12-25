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
	"strings"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc/metadata"

	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	accstorage "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/authz"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	authproto "github.com/bucketeer-io/bucketeer/v2/proto/auth"
)

const delegatedTokenTTL = 5 * time.Minute

// ExchangeAPIKey issues a delegated token for an API key to the api service,
// which relays public API requests with it (RFC 0050 step 8).
func (s *authService) ExchangeAPIKey(
	ctx context.Context,
	req *authproto.ExchangeAPIKeyRequest,
) (*authproto.ExchangeAPIKeyResponse, error) {
	if err := s.checkAPIServiceCaller(ctx); err != nil {
		return nil, err
	}
	if req.ApiKey == "" {
		return nil, statusMissingAPIKey.Err()
	}
	envAPIKey, err := s.accountStorage.GetEnvironmentAPIKey(ctx, req.ApiKey)
	if err != nil {
		if errors.Is(err, accstorage.ErrAPIKeyNotFound) {
			return nil, statusAPIKeyNotFound.Err()
		}
		s.logger.Error("Failed to get environment api key", log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...)
		return nil, api.NewGRPCStatus(err).Err()
	}
	apiKey := envAPIKey.ApiKey
	if apiKey.Disabled || envAPIKey.EnvironmentDisabled {
		return nil, statusAPIKeyDisabled.Err()
	}
	if !isPublicAPIRole(apiKey.Role) || apiKey.Maintainer == "" {
		return nil, statusAPIKeyNotDelegable.Err()
	}
	now := time.Now()
	expiry := now.Add(delegatedTokenTTL)
	delegatedToken, err := s.signer.SignDelegatedToken(&token.DelegatedToken{
		Claims: token.Claims{
			Issuer:   s.issuer,
			Subject:  apiKey.Maintainer,
			Audience: s.audience,
			Expiry:   expiry,
			IssuedAt: now,
			Email:    apiKey.Maintainer,
		},
		APIKeyID:       apiKey.Id,
		APIKeyName:     apiKey.Name,
		APIKeyToken:    accdomain.ObfuscateAPIKey(apiKey.ApiKey),
		APIKeyRole:     apiKey.Role.String(),
		EnvironmentID:  envAPIKey.Environment.Id,
		OrganizationID: envAPIKey.Environment.OrganizationId,
	})
	if err != nil {
		s.logger.Error("Failed to sign delegated token", log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &authproto.ExchangeAPIKeyResponse{
		DelegatedToken: delegatedToken,
		ExpiresAt:      expiry.Unix(),
	}, nil
}

// checkAPIServiceCaller verifies the bearer token of the request: the api
// service's own token, or the legacy token that has no name. The auth server
// has no token interceptor because signing in needs no token.
func (s *authService) checkAPIServiceCaller(ctx context.Context) error {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return statusUnauthenticated.Err()
	}
	authorization := md.Get("authorization")
	if len(authorization) == 0 {
		return statusUnauthenticated.Err()
	}
	scheme, raw, found := strings.Cut(authorization[0], " ")
	if !found || !strings.EqualFold(scheme, "bearer") {
		return statusUnauthenticated.Err()
	}
	t, err := rpc.VerifyCallerToken(s.verifier, raw)
	if err != nil {
		s.logger.Error("Failed to verify caller token", log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...)
		return statusUnauthenticated.Err()
	}
	if !t.IsServiceToken || !t.IsSystemAdmin {
		return statusAccessDenied.Err()
	}
	if t.TokenUse == token.TokenUseService && t.Subject != authz.APIService {
		s.logger.Error(
			"Only the api service may exchange an api key",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.String("service", t.Subject))...,
		)
		return statusAccessDenied.Err()
	}
	return nil
}

func isPublicAPIRole(role accountproto.APIKey_Role) bool {
	switch role {
	case accountproto.APIKey_PUBLIC_API_READ_ONLY,
		accountproto.APIKey_PUBLIC_API_WRITE,
		accountproto.APIKey_PUBLIC_API_ADMIN:
		return true
	}
	return false
}
