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
	"fmt"

	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

// KeyRole is the role of an API key. The public API roles rank
// READ_ONLY < WRITE < ADMIN, so a key passes a row that names a lower one;
// an SDK role stands alone and passes only a row that names it.
type KeyRole int

const (
	SDKClientKey KeyRole = iota + 1
	SDKServerKey
	ReadOnlyKey
	WriteKey
	AdminKey
)

func (r KeyRole) String() string {
	switch r {
	case SDKClientKey:
		return accountproto.APIKey_SDK_CLIENT.String()
	case SDKServerKey:
		return accountproto.APIKey_SDK_SERVER.String()
	case ReadOnlyKey:
		return accountproto.APIKey_PUBLIC_API_READ_ONLY.String()
	case WriteKey:
		return accountproto.APIKey_PUBLIC_API_WRITE.String()
	case AdminKey:
		return accountproto.APIKey_PUBLIC_API_ADMIN.String()
	default:
		return fmt.Sprintf("KeyRole(%d)", int(r))
	}
}

// publicAPI reports whether the role is one of the ranked public API roles.
func (r KeyRole) publicAPI() bool {
	return r >= ReadOnlyKey && r <= AdminKey
}

// Allows reports whether a key of role r passes a row that names required.
func (r KeyRole) Allows(required KeyRole) bool {
	if r.publicAPI() && required.publicAPI() {
		return r >= required
	}
	return r == required
}

// KeyRoleOf maps an API key's proto role; false for an unknown role.
func KeyRoleOf(role accountproto.APIKey_Role) (KeyRole, bool) {
	switch role {
	case accountproto.APIKey_SDK_CLIENT:
		return SDKClientKey, true
	case accountproto.APIKey_SDK_SERVER:
		return SDKServerKey, true
	case accountproto.APIKey_PUBLIC_API_READ_ONLY:
		return ReadOnlyKey, true
	case accountproto.APIKey_PUBLIC_API_WRITE:
		return WriteKey, true
	case accountproto.APIKey_PUBLIC_API_ADMIN:
		return AdminKey, true
	default:
		return 0, false
	}
}

// APIKey is the key a request was made with: its role and the environment
// it was issued for, which bound what the request may reach.
type APIKey struct {
	Role           KeyRole
	EnvironmentID  string
	OrganizationID string
}

// covers reports whether scope lies within the key: its environment, or its
// organization for an organization scope. The account loaded for an
// organization-of-environment scope names that organization.
func (k *APIKey) covers(scope ScopeID, account *Account) bool {
	switch scope.Kind {
	case EnvironmentScope:
		return scope.ID == k.EnvironmentID
	case OrganizationScope:
		return scope.ID == k.OrganizationID
	case OrganizationOfEnvironmentScope:
		return account != nil && account.OrganizationId == k.OrganizationID
	default:
		return false
	}
}
