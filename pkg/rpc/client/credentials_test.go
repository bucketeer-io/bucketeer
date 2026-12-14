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
	"crypto/rand"
	"crypto/rsa"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
)

func writeServiceToken(t *testing.T, expiry time.Time) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	signer, err := token.NewSignerWithPrivateKey(key)
	require.NoError(t, err)
	raw, err := signer.SignServiceToken(&token.ServiceToken{
		Issuer:   "https://localhost",
		Subject:  "web",
		Audience: "bucketeer",
		Expiry:   expiry,
		IssuedAt: time.Now(),
	})
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(raw+"\n"), 0o600))
	return path
}

func TestNewPerRPCCredentials(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc      string
		expiry    time.Duration
		wantLog   string
		wantCalls int
	}{
		{desc: "far from expiry", expiry: 365 * 24 * time.Hour},
		{desc: "close to expiry", expiry: 10 * 24 * time.Hour, wantLog: "Service token is close to expiry, rotate it"},
		{desc: "expired", expiry: -time.Hour, wantLog: "Service token has expired, rotate it"},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			core, logs := observer.New(zap.WarnLevel)
			expiry := time.Now().Add(p.expiry)
			creds, err := NewPerRPCCredentials(writeServiceToken(t, expiry), WithLogger(zap.New(core)))
			require.NoError(t, err)
			md, err := creds.GetRequestMetadata(context.Background())
			require.NoError(t, err)
			assert.Contains(t, md["authorization"], "bearer ")
			assert.True(t, creds.RequireTransportSecurity())
			c := creds.(*perRPCCredentials)
			assert.Equal(t, "web", c.service)
			assert.WithinDuration(t, expiry, c.expiry, time.Second)
			if p.wantLog == "" {
				assert.Equal(t, 0, logs.Len())
				return
			}
			// Warned once at load; the call right after does not repeat it.
			require.Equal(t, 1, logs.Len())
			entry := logs.All()[0]
			assert.Equal(t, p.wantLog, entry.Message)
			assert.Equal(t, "web", entry.ContextMap()["service"])
			// A day later the warning is repeated.
			c.warnIfExpiring(time.Now().Add(serviceTokenExpiryWarningInterval))
			assert.Equal(t, 2, logs.Len())
		})
	}
}

func TestNewPerRPCCredentialsAccessToken(t *testing.T) {
	t.Parallel()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	signer, err := token.NewSignerWithPrivateKey(key)
	require.NoError(t, err)
	raw, err := signer.SignAccessToken(&token.AccessToken{
		Issuer:   "https://localhost",
		Audience: "bucketeer",
		Expiry:   time.Now().Add(time.Hour),
		IssuedAt: time.Now(),
		Email:    "e2e@bucketeer.io",
	})
	require.NoError(t, err)
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(raw), 0o600))
	core, logs := observer.New(zap.WarnLevel)
	creds, err := NewPerRPCCredentials(path, WithLogger(zap.New(core)))
	require.NoError(t, err)
	md, err := creds.GetRequestMetadata(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "bearer "+raw, md["authorization"])
	assert.Equal(t, 0, logs.Len())
}

func TestNewPerRPCCredentialsUnparsableToken(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte("not-a-jwt\n"), 0o600))
	core, logs := observer.New(zap.WarnLevel)
	creds, err := NewPerRPCCredentials(path, WithLogger(zap.New(core)))
	require.NoError(t, err)
	md, err := creds.GetRequestMetadata(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "bearer not-a-jwt", md["authorization"])
	require.Equal(t, 1, logs.Len())
	assert.Equal(t, "Service token expiry is unknown", logs.All()[0].Message)
}
