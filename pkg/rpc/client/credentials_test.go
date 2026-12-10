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
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPerRPCCredentialsGetRequestMetadata(t *testing.T) {
	t.Parallel()
	tokenPath := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("service-token\n"), 0o600))
	creds, err := NewPerRPCCredentials(tokenPath)
	require.NoError(t, err)

	patterns := []struct {
		desc     string
		ctx      context.Context
		expected string
	}{
		{
			desc:     "the service token",
			ctx:      context.Background(),
			expected: "bearer service-token",
		},
		{
			desc:     "the token given with WithToken",
			ctx:      WithToken(context.Background(), "delegated-token"),
			expected: "bearer delegated-token",
		},
		{
			desc:     "an empty WithToken keeps the service token",
			ctx:      WithToken(context.Background(), ""),
			expected: "bearer service-token",
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			md, err := creds.GetRequestMetadata(p.ctx)
			require.NoError(t, err)
			assert.Equal(t, map[string]string{"authorization": p.expected}, md)
		})
	}
}
