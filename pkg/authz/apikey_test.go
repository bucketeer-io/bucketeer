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
	"testing"

	"github.com/stretchr/testify/assert"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

func TestKeyRoleAllows(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc     string
		role     KeyRole
		required KeyRole
		expected bool
	}{
		{desc: "read only passes read only", role: ReadOnlyKey, required: ReadOnlyKey, expected: true},
		{desc: "read only fails write", role: ReadOnlyKey, required: WriteKey, expected: false},
		{desc: "write passes read only", role: WriteKey, required: ReadOnlyKey, expected: true},
		{desc: "write fails admin", role: WriteKey, required: AdminKey, expected: false},
		{desc: "admin passes write", role: AdminKey, required: WriteKey, expected: true},
		{desc: "SDK client passes SDK client", role: SDKClientKey, required: SDKClientKey, expected: true},
		{desc: "SDK server fails SDK client", role: SDKServerKey, required: SDKClientKey, expected: false},
		{desc: "SDK server fails read only", role: SDKServerKey, required: ReadOnlyKey, expected: false},
		{desc: "admin fails SDK client", role: AdminKey, required: SDKClientKey, expected: false},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			assert.Equal(t, p.expected, p.role.Allows(p.required))
		})
	}
}

func TestKeyRoleOf(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		role       accountproto.APIKey_Role
		expected   KeyRole
		expectedOK bool
	}{
		{role: accountproto.APIKey_SDK_CLIENT, expected: SDKClientKey, expectedOK: true},
		{role: accountproto.APIKey_SDK_SERVER, expected: SDKServerKey, expectedOK: true},
		{role: accountproto.APIKey_PUBLIC_API_READ_ONLY, expected: ReadOnlyKey, expectedOK: true},
		{role: accountproto.APIKey_PUBLIC_API_WRITE, expected: WriteKey, expectedOK: true},
		{role: accountproto.APIKey_PUBLIC_API_ADMIN, expected: AdminKey, expectedOK: true},
		{role: accountproto.APIKey_UNKNOWN},
	}
	for _, p := range patterns {
		t.Run(p.role.String(), func(t *testing.T) {
			actual, ok := KeyRoleOf(p.role)
			assert.Equal(t, p.expectedOK, ok)
			assert.Equal(t, p.expected, actual)
			if ok {
				assert.Equal(t, p.role.String(), actual.String())
			}
		})
	}
	assert.Equal(t, "KeyRole(9)", KeyRole(9).String())
}

func TestAPIKeyCovers(t *testing.T) {
	t.Parallel()
	key := &APIKey{Role: ReadOnlyKey, EnvironmentID: "env-1", OrganizationID: "org-1"}
	inOrg := &Account{AccountV2: &accountproto.AccountV2{OrganizationId: "org-1"}}
	patterns := []struct {
		desc     string
		scope    ScopeID
		account  *Account
		expected bool
	}{
		{desc: "its environment", scope: ScopeID{Kind: EnvironmentScope, ID: "env-1"}, expected: true},
		{desc: "another environment", scope: ScopeID{Kind: EnvironmentScope, ID: "env-2"}},
		{desc: "its organization", scope: ScopeID{Kind: OrganizationScope, ID: "org-1"}, expected: true},
		{desc: "another organization", scope: ScopeID{Kind: OrganizationScope, ID: "org-2"}},
		{
			desc:  "an environment of its organization",
			scope: ScopeID{Kind: OrganizationOfEnvironmentScope, ID: "env-2"}, account: inOrg, expected: true,
		},
		{
			desc:    "an environment of another organization",
			scope:   ScopeID{Kind: OrganizationOfEnvironmentScope, ID: "env-2"},
			account: &Account{AccountV2: &accountproto.AccountV2{OrganizationId: "org-2"}},
		},
		{desc: "an environment without an account", scope: ScopeID{Kind: OrganizationOfEnvironmentScope, ID: "env-2"}},
		{desc: "an unknown kind", scope: ScopeID{Kind: ScopeKind(9), ID: "env-1"}},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			assert.Equal(t, p.expected, key.covers(p.scope, p.account))
		})
	}
}
