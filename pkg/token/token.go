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

package token

import (
	"time"
)

// Token use values are stamped by the signer and checked by the matching
// verifier. Access, refresh, service, and demo-creation tokens share one
// signing key, so a token of one kind must not verify as another.
// Access and refresh tokens that omit the claim still verify as themselves,
// so a deployment can roll forward or back without replacing those tokens.
// A demo-creation token must carry the claim: an access token has the same
// issuer, audience, and email, and the two cannot be told apart without it.
const (
	TokenUseAccess  = "access"
	TokenUseRefresh = "refresh"
	TokenUseDemo    = "demo"
	TokenUseService = "service"
)

// Claims is shared by the service and demo-creation tokens; each kind is a named type over it.
type Claims struct {
	Issuer   string    `json:"iss"`
	Subject  string    `json:"sub,omitempty"`
	Audience string    `json:"aud"`
	Expiry   time.Time `json:"exp"`
	IssuedAt time.Time `json:"iat"`
	Email    string    `json:"email,omitempty"`
	ID       string    `json:"jti,omitempty"`
	TokenUse string    `json:"token_use"`
}

type AccessToken struct {
	Issuer        string    `json:"iss"`
	Audience      string    `json:"aud"`
	Expiry        time.Time `json:"exp"`
	IssuedAt      time.Time `json:"iat"`
	Email         string    `json:"email"`
	IsSystemAdmin bool      `json:"is_system_admin"`
	// IsServiceToken marks the caller built from a service token by the auth
	// interceptor; the verifier no longer accepts it from a signed token.
	// Service tokens are system admins that retain full write access across
	// organizations, unlike human system admins which are read-only.
	IsServiceToken bool   `json:"is_service_token"`
	TokenUse       string `json:"token_use"`
}

type RefreshToken struct {
	// iss and aud are accepted only so a token that has them can be rejected.
	// SignRefreshToken clears both. See that function.
	Issuer   string    `json:"iss,omitempty"`
	Audience string    `json:"aud,omitempty"`
	Email    string    `json:"email"`
	Expiry   time.Time `json:"exp"`
	IssuedAt time.Time `json:"iat"`
	TokenUse string    `json:"token_use"`
}

// ServiceToken names in Subject the service it was issued to.
type ServiceToken Claims

type DemoCreationToken Claims
