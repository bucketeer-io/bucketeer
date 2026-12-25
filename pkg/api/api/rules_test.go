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

package api

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/bucketeer-io/bucketeer/v2/pkg/authz"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

// TestRelayTargets fails when a gateway RPC has neither a row of its own nor
// a relay target, or when a relay target is not a web RPC with an API key
// column, so a new gateway RPC cannot ship without naming the key role.
func TestRelayTargets(t *testing.T) {
	t.Parallel()
	desc, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(authz.GatewayService))
	require.NoError(t, err)
	methods := desc.(protoreflect.ServiceDescriptor).Methods()
	for i := 0; i < methods.Len(); i++ {
		method := string(methods.Get(i).Name())
		_, own := authz.GatewayRules["/"+authz.GatewayService+"/"+method]
		target, relayed := relayTargets[method]
		assert.NotEqual(t, own, relayed, "%s must have a gateway row or a relay target", method)
		if !relayed {
			continue
		}
		rule, ok := authz.WebRules[target]
		require.True(t, ok, "%s relays to %s, which has no rule", method, target)
		assert.True(t, rule.AcceptsKey(authz.AdminKey), "%s has no API key column", target)
	}
	assert.Len(t, relayTargets, methods.Len()-len(authz.GatewayRules))
}

func TestAcceptsKey(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc     string
		method   string
		role     accountproto.APIKey_Role
		expected bool
	}{
		{desc: "SDK row accepts its role", method: "GetEvaluations", role: accountproto.APIKey_SDK_CLIENT, expected: true},
		{desc: "SDK row rejects the other SDK role", method: "GetEvaluations", role: accountproto.APIKey_SDK_SERVER},
		{desc: "SDK row rejects a public API role", method: "GetFeatureFlags", role: accountproto.APIKey_PUBLIC_API_ADMIN},
		{desc: "SDK row names both SDK roles", method: "RegisterEvents", role: accountproto.APIKey_SDK_SERVER, expected: true},
		{desc: "relayed read accepts the read role", method: "GetFeature", role: accountproto.APIKey_PUBLIC_API_READ_ONLY, expected: true},
		{desc: "relayed read accepts a higher role", method: "GetFeature", role: accountproto.APIKey_PUBLIC_API_ADMIN, expected: true},
		{desc: "relayed write rejects the read role", method: "CreateFeature", role: accountproto.APIKey_PUBLIC_API_READ_ONLY},
		{desc: "relayed admin rejects the write role", method: "CreateAccountV2", role: accountproto.APIKey_PUBLIC_API_WRITE},
		{desc: "relayed RPC rejects an SDK role", method: "GetFeature", role: accountproto.APIKey_SDK_SERVER},
		{desc: "unknown role", method: "GetFeature", role: accountproto.APIKey_Role(99)},
		{desc: "unknown method", method: "Register", role: accountproto.APIKey_PUBLIC_API_ADMIN},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			assert.Equal(t, p.expected, acceptsKey(p.method, &accountproto.APIKey{Role: p.role}))
		})
	}
}
