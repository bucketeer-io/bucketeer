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

package client

import (
	"context"
	"fmt"
	"os"
	"strings"

	"google.golang.org/grpc/credentials"
)

type perRPCCredentials struct {
	token string
}

type tokenKey struct{}

// WithToken sends raw as the bearer token of the calls made with ctx, in
// place of the service token given to NewPerRPCCredentials.
func WithToken(ctx context.Context, raw string) context.Context {
	return context.WithValue(ctx, tokenKey{}, raw)
}

// TokenFromContext returns the token given with WithToken, if any.
func TokenFromContext(ctx context.Context) (string, bool) {
	raw, ok := ctx.Value(tokenKey{}).(string)
	return raw, ok && raw != ""
}

func NewPerRPCCredentials(tokenPath string) (credentials.PerRPCCredentials, error) {
	data, err := os.ReadFile(tokenPath)
	if err != nil {
		return nil, err
	}
	return perRPCCredentials{
		token: strings.TrimSpace(string(data)),
	}, nil
}

func (c perRPCCredentials) GetRequestMetadata(ctx context.Context, uri ...string) (map[string]string, error) {
	token := c.token
	if raw, ok := TokenFromContext(ctx); ok {
		token = raw
	}
	return map[string]string{
		"authorization": fmt.Sprintf("bearer %s", token),
	}, nil
}

func (c perRPCCredentials) RequireTransportSecurity() bool {
	return true
}
