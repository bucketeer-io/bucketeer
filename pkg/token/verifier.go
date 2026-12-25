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
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"os"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

type Verifier interface {
	VerifyAccessToken(string) (*AccessToken, error)
	VerifyRefreshToken(string) (*RefreshToken, error)
	VerifyServiceToken(string) (*ServiceToken, error)
	VerifyDemoCreationToken(string) (*DemoCreationToken, error)
	VerifyDelegatedToken(string) (*DelegatedToken, error)
}

type verifier struct {
	issuer    string
	audience  string
	algorithm jose.SignatureAlgorithm
	pubKey    *rsa.PublicKey
}

func NewVerifier(keyPath, issuer, audience string) (Verifier, error) {
	data, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, err
	}
	key, err := parseRSAPublicKey(data)
	if err != nil {
		return nil, err
	}
	return &verifier{
		issuer:    issuer,
		audience:  audience,
		algorithm: jose.RS256,
		pubKey:    key,
	}, nil
}

func (v *verifier) VerifyAccessToken(rawAccessToken string) (*AccessToken, error) {
	jws, err := jose.ParseSigned(rawAccessToken, []jose.SignatureAlgorithm{v.algorithm})
	if err != nil {
		return nil, fmt.Errorf("malformed jwt: %w", err)
	}
	payload, err := jws.Verify(v.pubKey)
	if err != nil {
		return nil, fmt.Errorf("invalid jwt: %w", err)
	}
	t := &AccessToken{}
	if err := json.Unmarshal(payload, t); err != nil {
		return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
	}
	// Empty token_use is a token issued before the claim existed, including
	// the service token. It still verifies here so the process can roll
	// forward or back without a new token. Refresh and demo verifiers do
	// not accept that token as their own kind.
	if t.TokenUse != "" && t.TokenUse != TokenUseAccess {
		return nil, fmt.Errorf("unexpected token_use %q, expected %q", t.TokenUse, TokenUseAccess)
	}
	if t.Issuer != v.issuer {
		return nil, fmt.Errorf("id token issued by a different provider, expected %q got %q", v.issuer, t.Issuer)
	}
	if t.Audience != v.audience {
		return nil, fmt.Errorf("expected audience %q got %q", v.audience, t.Audience)
	}
	if t.Expiry.Before(time.Now()) {
		return nil, fmt.Errorf("token is expired (Token Expiry: %v)", t.Expiry)
	}
	if t.Email == "" {
		return nil, fmt.Errorf("email must be not empty")
	}
	return t, nil
}

func (v *verifier) VerifyRefreshToken(rawRefreshToken string) (*RefreshToken, error) {
	jws, err := jose.ParseSigned(rawRefreshToken, []jose.SignatureAlgorithm{v.algorithm})
	if err != nil {
		return nil, fmt.Errorf("malformed jwt: %w", err)
	}
	payload, err := jws.Verify(v.pubKey)
	if err != nil {
		return nil, fmt.Errorf("invalid jwt: %w", err)
	}
	t := &RefreshToken{}
	if err := json.Unmarshal(payload, t); err != nil {
		return nil, fmt.Errorf("failed to unmarshal claims: %w", err)
	}
	switch t.TokenUse {
	case TokenUseRefresh:
		// A refresh token must not carry iss or aud. The previous access and
		// demo verifiers treat those claims as sufficient and ignore token_use.
		if t.Issuer != "" || t.Audience != "" {
			return nil, fmt.Errorf("refresh token must not include iss or aud")
		}
	case "":
		// Issued before token_use. Those refresh tokens also have no iss or aud.
		// An access token always has both, so it cannot take this path.
		if t.Issuer != "" || t.Audience != "" {
			return nil, fmt.Errorf("unexpected token_use %q, expected %q", t.TokenUse, TokenUseRefresh)
		}
	default:
		return nil, fmt.Errorf("unexpected token_use %q, expected %q", t.TokenUse, TokenUseRefresh)
	}
	if t.Expiry.Before(time.Now()) {
		return nil, fmt.Errorf("token is expired (Token Expiry: %v)", t.Expiry)
	}
	if t.Email == "" {
		return nil, fmt.Errorf("email must be not empty")
	}
	return t, nil
}

func (v *verifier) VerifyServiceToken(rawServiceToken string) (*ServiceToken, error) {
	t, err := v.verifyClaims(rawServiceToken, TokenUseService)
	if err != nil {
		return nil, err
	}
	if t.Subject == "" {
		return nil, fmt.Errorf("sub must be not empty")
	}
	if t.ID == "" {
		return nil, fmt.Errorf("jti must be not empty")
	}
	return (*ServiceToken)(t), nil
}

func (v *verifier) VerifyDemoCreationToken(rawDemoToken string) (*DemoCreationToken, error) {
	t, err := v.verifyClaims(rawDemoToken, TokenUseDemo)
	if err != nil {
		return nil, err
	}
	if t.Email == "" {
		return nil, fmt.Errorf("email must be not empty")
	}
	return (*DemoCreationToken)(t), nil
}

func (v *verifier) VerifyDelegatedToken(rawDelegatedToken string) (*DelegatedToken, error) {
	t := &DelegatedToken{}
	if err := v.verifyPayload(rawDelegatedToken, TokenUseDelegated, t, &t.Claims); err != nil {
		return nil, err
	}
	for name, value := range map[string]string{
		"email":           t.Email,
		"api_key_id":      t.APIKeyID,
		"api_key_role":    t.APIKeyRole,
		"environment_id":  t.EnvironmentID,
		"organization_id": t.OrganizationID,
	} {
		if value == "" {
			return nil, fmt.Errorf("%s must be not empty", name)
		}
	}
	return t, nil
}

func (v *verifier) verifyClaims(raw, tokenUse string) (*Claims, error) {
	t := &Claims{}
	if err := v.verifyPayload(raw, tokenUse, t, t); err != nil {
		return nil, err
	}
	return t, nil
}

// verifyPayload checks the signature, unmarshals the payload into dst, and
// checks the kind, issuer, audience and expiry of its claims.
func (v *verifier) verifyPayload(raw, tokenUse string, dst any, t *Claims) error {
	jws, err := jose.ParseSigned(raw, []jose.SignatureAlgorithm{v.algorithm})
	if err != nil {
		return fmt.Errorf("malformed jwt: %w", err)
	}
	payload, err := jws.Verify(v.pubKey)
	if err != nil {
		return fmt.Errorf("invalid jwt: %w", err)
	}
	if err := json.Unmarshal(payload, dst); err != nil {
		return fmt.Errorf("failed to unmarshal claims: %w", err)
	}
	if err := checkTokenUse(t.TokenUse, tokenUse); err != nil {
		return err
	}
	if t.Issuer != v.issuer {
		return fmt.Errorf("%s token issued by a different provider, expected %q got %q", tokenUse, v.issuer, t.Issuer)
	}
	if t.Audience != v.audience {
		return fmt.Errorf("expected audience %q got %q", v.audience, t.Audience)
	}
	if t.Expiry.Before(time.Now()) {
		return fmt.Errorf("token is expired (Token Expiry: %v)", t.Expiry)
	}
	return nil
}

func checkTokenUse(got, want string) error {
	if got != want {
		return fmt.Errorf("unexpected token_use %q, expected %q", got, want)
	}
	return nil
}

func parseRSAPublicKey(data []byte) (*rsa.PublicKey, error) {
	input := data
	block, _ := pem.Decode(data)
	if block != nil {
		input = block.Bytes
	}
	parsedKey, err := x509.ParsePKIXPublicKey(input)
	if err != nil {
		cert, err := x509.ParseCertificate(input)
		if err != nil {
			return nil, err
		}
		parsedKey = cert.PublicKey
	}
	pubKey, ok := parsedKey.(*rsa.PublicKey)
	if !ok {
		return nil, fmt.Errorf("key is not a valid RSA public key")
	}
	return pubKey, nil
}
