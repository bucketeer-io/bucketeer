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
	"time"

	"go.uber.org/zap"
	gmetadata "google.golang.org/grpc/metadata"

	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	authproto "github.com/bucketeer-io/bucketeer/v2/proto/auth"
)

const (
	delegatedTokenCacheKind = "delegated_token"
	// delegatedTokenRefreshMargin is how long before its expiry a cached
	// delegated token is exchanged again, so that no request sends a token
	// about to expire.
	delegatedTokenRefreshMargin = time.Minute
)

// relayContext returns ctx with the delegated token of the API key, which the
// web services judge as the key's maintainer (RFC 0050 step 9). While the
// exchange fails, the relay metadata is sent with the service token, as before.
// Either way, metadata set on ctx by the caller is dropped.
func (s *grpcGatewayService) relayContext(
	ctx context.Context,
	envAPIKey *accountproto.EnvironmentAPIKey,
) context.Context {
	raw, err := s.delegatedToken(ctx, envAPIKey.ApiKey)
	if err != nil {
		s.logger.Warn("Failed to exchange the API key for a delegated token, relaying with the metadata",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("apiKeyId", envAPIKey.ApiKey.Id),
			)...,
		)
		return gmetadata.NewOutgoingContext(ctx, publicAPIEditorMetadata(envAPIKey))
	}
	return client.WithToken(gmetadata.NewOutgoingContext(ctx, gmetadata.MD{}), raw)
}

// delegatedToken returns the cached delegated token of the API key, or
// exchanges the key for a new one and keeps it until shortly before it expires.
// The key is read from the request, as the cached one is obfuscated.
func (s *grpcGatewayService) delegatedToken(ctx context.Context, apiKey *accountproto.APIKey) (string, error) {
	cacheKey := delegatedTokenCacheKind + ":" + apiKey.Id
	if v, err := s.delegatedTokenCache.Get(cacheKey); err == nil {
		if raw, ok := v.(string); ok {
			return raw, nil
		}
	}
	rawKey, err := s.extractAPIKey(ctx)
	if err != nil {
		return "", err
	}
	res, err := s.authClient.ExchangeAPIKey(ctx, &authproto.ExchangeAPIKeyRequest{ApiKey: rawKey})
	if err != nil {
		return "", err
	}
	if ttl := time.Until(time.Unix(res.ExpiresAt, 0)) - delegatedTokenRefreshMargin; ttl > 0 {
		if err := s.delegatedTokenCache.Put(cacheKey, res.DelegatedToken, ttl); err != nil {
			s.logger.Warn("Failed to cache the delegated token", zap.Error(err), zap.String("apiKeyId", apiKey.Id))
		}
	}
	return res.DelegatedToken, nil
}
