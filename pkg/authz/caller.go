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

	"google.golang.org/grpc/metadata"

	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

// Metadata keys the public API gateway sets on the requests it relays.
const (
	APIKeyTokenMDKey      = "apikey-token"
	APIKeyMaintainerMDKey = "apikey-maintainer"
	APIKeyNameMDKey       = "apikey-name"
)

// Service names a token may carry.
const (
	// APIService is the only service that relays public API requests.
	APIService = "api"
	// LegacyService is the shared service token issued before tokens were named.
	LegacyService = "legacy"
)

// Caller is who is asking, as the authorizer sees them. A request relayed
// by the public API gateway is attributed to the API key's maintainer, with
// the maintainer's own membership and roles.
type Caller struct {
	Email string
	// Service names the calling service (RFC 0050), or is LegacyService for
	// the shared token; empty for a user.
	Service string
	// PublicAPI is set when the request was relayed by the public API gateway.
	PublicAPI *eventproto.Editor_PublicAPIEditor
	// Key is the API key of a relayed or SDK request, once the gateway passes
	// its role and scope on (RFC 0050 step 8); until then the maintainer alone is judged.
	Key *APIKey
}

// HasFullAccess reports whether the caller skips the permission checks: a
// service identity that is not acting for an API key.
func (c Caller) HasFullAccess() bool {
	return c.Service != "" && !c.keyed()
}

// keyed reports whether the request is made for an API key: relayed by the
// public API gateway, or carrying the key itself.
func (c Caller) keyed() bool {
	return c.PublicAPI != nil || c.Key != nil
}

// Relayed returns the API key's maintainer as the caller when the public API
// gateway relayed the request. Only the gateway relays, so the metadata is
// read from the api service and from the legacy token that has no name.
func (c Caller) Relayed(ctx context.Context) Caller {
	if c.Service != APIService && c.Service != LegacyService {
		return c
	}
	publicAPI := apiKeyEditorFromContext(ctx)
	if publicAPI == nil {
		return c
	}
	return Caller{Email: publicAPI.Maintainer, PublicAPI: publicAPI, Key: c.Key}
}

// DelegatedCaller is the maintainer a delegated token names, with the API key
// attached. The relay metadata is not read: the token carries the key and its
// scope, signed (RFC 0050 step 8). An unknown role passes no row.
func DelegatedCaller(t *token.DelegatedToken) Caller {
	role, _ := KeyRoleOf(accountproto.APIKey_Role(accountproto.APIKey_Role_value[t.APIKeyRole]))
	return Caller{
		Email: t.Email,
		PublicAPI: &eventproto.Editor_PublicAPIEditor{
			Token:      t.APIKeyToken,
			Maintainer: t.Email,
			Name:       t.APIKeyName,
		},
		Key: &APIKey{
			Role:           role,
			EnvironmentID:  t.EnvironmentID,
			OrganizationID: t.OrganizationID,
		},
	}
}

func apiKeyEditorFromContext(ctx context.Context) *eventproto.Editor_PublicAPIEditor {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return nil
	}
	apiKeyToken := md.Get(APIKeyTokenMDKey)
	if len(apiKeyToken) == 0 {
		return nil
	}
	editor := &eventproto.Editor_PublicAPIEditor{
		// Only the obfuscated key may reach the domain events and the audit log.
		Token: accdomain.ObfuscateAPIKey(apiKeyToken[0]),
	}
	if v := md.Get(APIKeyMaintainerMDKey); len(v) > 0 {
		editor.Maintainer = v[0]
	}
	if v := md.Get(APIKeyNameMDKey); len(v) > 0 {
		editor.Name = v[0]
	}
	return editor
}
