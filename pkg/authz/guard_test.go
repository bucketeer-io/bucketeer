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

package authz

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestTarget(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc        string
		email       string
		loaderErr   error
		expected    *Account
		expectedErr error
	}{
		{
			desc:     "member",
			email:    "editor@example.com",
			expected: &Account{AccountV2: testAccounts()["editor@example.com"]},
		},
		{
			desc:     "disabled member",
			email:    "disabled@example.com",
			expected: &Account{AccountV2: testAccounts()["disabled@example.com"]},
		},
		{
			desc:  "no account",
			email: "nobody@example.com",
		},
		{
			desc:        "lookup fails",
			email:       "editor@example.com",
			loaderErr:   status.Error(codes.Unavailable, "down"),
			expectedErr: ErrInternal,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			loader := &fakeAccounts{accounts: testAccounts(), err: p.loaderErr}
			access := &Access{
				Scopes:   []ScopeID{{Kind: OrganizationScope, ID: "org-1"}},
				accounts: &accountCache{accountLoader: loader},
			}
			account, err := access.Target(context.Background(), p.email)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, account)
		})
	}
}
