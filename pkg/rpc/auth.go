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
	"fmt"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
)

type contextKey int

const (
	AccessTokenKey contextKey = iota
	DemoCreationTokenKey
)

const (
	healthServiceName          = "/grpc.health.v1.Health/"
	flagTriggerWebhookName     = "/bucketeer.feature.FeatureService/FlagTriggerWebhook"
	exchangeDemoTokenName      = "/bucketeer.environment.EnvironmentService/ExchangeDemoToken"
	createDemoOrganizationName = "/bucketeer.environment.EnvironmentService/CreateDemoOrganization"
)

type authFunc func(verifier token.Verifier, token string) (interface{}, error)

type methodAuth struct {
	authFunc authFunc
	key      interface{}
}

var specificAuthMethods = map[string]methodAuth{
	createDemoOrganizationName: {
		authFunc: func(v token.Verifier, token string) (interface{}, error) {
			return v.VerifyDemoCreationToken(token)
		},
		key: DemoCreationTokenKey,
	},
}

var defaultAuth = methodAuth{
	authFunc: verifyCaller,
	key:      AccessTokenKey,
}

// verifyCaller accepts the tokens VerifyCallerToken accepts, and a delegated
// token, which is kept in its own form for the authorizer (RFC 0050 step 8).
func verifyCaller(v token.Verifier, raw string) (interface{}, error) {
	accessToken, err := VerifyCallerToken(v, raw)
	if err == nil {
		return accessToken, nil
	}
	delegatedToken, delegatedErr := v.VerifyDelegatedToken(raw)
	if delegatedErr != nil {
		return nil, fmt.Errorf("%w; delegated token: %w", err, delegatedErr)
	}
	return delegatedToken, nil
}

// VerifyCallerToken accepts an access token or a service token. A service
// token is presented in the form pkg/role reads, until the authorizer builds
// the caller from the token.
func VerifyCallerToken(v token.Verifier, raw string) (*token.AccessToken, error) {
	accessToken, err := v.VerifyAccessToken(raw)
	if err == nil {
		return accessToken, nil
	}
	serviceToken, serviceErr := v.VerifyServiceToken(raw)
	if serviceErr != nil {
		return nil, fmt.Errorf("access token: %w; service token: %w", err, serviceErr)
	}
	email := serviceToken.Email
	if email == "" {
		email = serviceToken.Subject
	}
	return &token.AccessToken{
		Issuer:         serviceToken.Issuer,
		Subject:        serviceToken.Subject,
		Audience:       serviceToken.Audience,
		Expiry:         serviceToken.Expiry,
		IssuedAt:       serviceToken.IssuedAt,
		Email:          email,
		IsSystemAdmin:  true,
		IsServiceToken: true,
		TokenUse:       serviceToken.TokenUse,
	}, nil
}

var (
	skipAuthMethods = []string{
		healthServiceName,
		flagTriggerWebhookName,
		exchangeDemoTokenName,
	}
)

func AuthUnaryServerInterceptor(verifier token.Verifier) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req interface{},
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (interface{}, error) {
		for _, method := range skipAuthMethods {
			if strings.HasPrefix(info.FullMethod, method) {
				return handler(ctx, req)
			}
		}
		authConfig := defaultAuth
		for method, config := range specificAuthMethods {
			if strings.HasPrefix(info.FullMethod, method) {
				authConfig = config
				break
			}
		}
		md, ok := metadata.FromIncomingContext(ctx)
		if !ok {
			return nil, status.Error(codes.Unauthenticated, "token is required")
		}
		rawTokens, ok := md["authorization"]
		if !ok || len(rawTokens) == 0 {
			return nil, status.Error(codes.Unauthenticated, "token is required")
		}
		subs := strings.Split(rawTokens[0], " ")
		if len(subs) != 2 {
			return nil, status.Error(codes.Unauthenticated, "token is malformed")
		}
		token, err := authConfig.authFunc(verifier, subs[1])
		if err != nil {
			return nil, status.Errorf(codes.Unauthenticated, "token is invalid: %s", err.Error())
		}
		ctx = context.WithValue(ctx, authConfig.key, token)
		return handler(ctx, req)
	}
}

func GetAccessToken(ctx context.Context) (*token.AccessToken, bool) {
	t, ok := ctx.Value(AccessTokenKey).(*token.AccessToken)
	return t, ok
}

// GetDelegatedToken returns the delegated token the request was made with, if any.
func GetDelegatedToken(ctx context.Context) (*token.DelegatedToken, bool) {
	t, ok := ctx.Value(AccessTokenKey).(*token.DelegatedToken)
	return t, ok
}

func GetDemoCreationToken(ctx context.Context) (*token.DemoCreationToken, bool) {
	t, ok := ctx.Value(DemoCreationTokenKey).(*token.DemoCreationToken)
	return t, ok
}
