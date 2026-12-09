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

	"go.uber.org/zap"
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
	// ListenerHeader carries the mark the public listener adds to what it forwards.
	ListenerHeader = "x-bucketeer-listener"
	// PublicListener is the mark of the listener the Ingress targets.
	PublicListener = "public"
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
	authFunc: func(v token.Verifier, raw string) (interface{}, error) {
		return VerifyCallerToken(v, raw)
	},
	key: AccessTokenKey,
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

// FromPublicListener reports whether the listener mark names the public listener.
func FromPublicListener(marks []string) bool {
	for _, mark := range marks {
		if mark == PublicListener {
			return true
		}
	}
	return false
}

// ReportServiceTokenOnPublicListener logs and counts a service token that
// arrived through the public listener, which will stop accepting it.
func ReportServiceTokenOnPublicListener(logger *zap.Logger, service, method, subject string) {
	publicListenerServiceTokenCounter.WithLabelValues(service, method).Inc()
	logger.Warn("Service token arrived through the public listener",
		zap.String("service", service),
		zap.String("method", method),
		zap.String("subject", subject),
	)
}

func AuthUnaryServerInterceptor(verifier token.Verifier, logger *zap.Logger) grpc.UnaryServerInterceptor {
	if logger == nil {
		logger = zap.NewNop()
	}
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
		caller, err := authConfig.authFunc(verifier, subs[1])
		if err != nil {
			return nil, status.Errorf(codes.Unauthenticated, "token is invalid: %s", err.Error())
		}
		if accessToken, ok := caller.(*token.AccessToken); ok &&
			accessToken.IsServiceToken && FromPublicListener(md.Get(ListenerHeader)) {
			service, method := splitFullMethodName(info.FullMethod)
			ReportServiceTokenOnPublicListener(logger, service, method, accessToken.Email)
		}
		ctx = context.WithValue(ctx, authConfig.key, caller)
		return handler(ctx, req)
	}
}

func GetAccessToken(ctx context.Context) (*token.AccessToken, bool) {
	t, ok := ctx.Value(AccessTokenKey).(*token.AccessToken)
	return t, ok
}

func GetDemoCreationToken(ctx context.Context) (*token.DemoCreationToken, bool) {
	t, ok := ctx.Value(DemoCreationTokenKey).(*token.DemoCreationToken)
	return t, ok
}
