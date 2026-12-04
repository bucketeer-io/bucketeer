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

package rpc

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestAuthStreamServerInterceptor(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc          string
		method        string
		md            metadata.MD
		expectedCode  codes.Code
		expectedEmail string
	}{
		{
			desc:         "error: no metadata",
			method:       testFullMethod,
			expectedCode: codes.Unauthenticated,
		},
		{
			desc:         "error: no authorization header",
			method:       testFullMethod,
			md:           metadata.Pairs("other", "value"),
			expectedCode: codes.Unauthenticated,
		},
		{
			desc:         "error: malformed token",
			method:       testFullMethod,
			md:           metadata.Pairs("authorization", "token"),
			expectedCode: codes.Unauthenticated,
		},
		{
			desc:          "success: skipped method",
			method:        "/grpc.health.v1.Health/Watch",
			expectedCode:  codes.OK,
			expectedEmail: "",
		},
		{
			desc:          "success: token stored in the stream context",
			method:        testFullMethod,
			md:            metadata.Pairs("authorization", "bearer token"),
			expectedCode:  codes.OK,
			expectedEmail: "test@email",
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if p.md != nil {
				ctx = metadata.NewIncomingContext(ctx, p.md)
			}
			var email string
			handlerCalled := false
			handler := func(_ interface{}, ss grpc.ServerStream) error {
				handlerCalled = true
				if token, ok := GetAccessToken(ss.Context()); ok {
					email = token.Email
				}
				return nil
			}
			err := AuthStreamServerInterceptor(&dummyVerifier{})(
				nil,
				&fakeServerStream{ctx: ctx},
				&grpc.StreamServerInfo{FullMethod: p.method},
				handler,
			)
			if p.expectedCode == codes.OK {
				require.NoError(t, err)
				assert.True(t, handlerCalled)
				assert.Equal(t, p.expectedEmail, email)
				return
			}
			assert.False(t, handlerCalled)
			assert.Equal(t, p.expectedCode, status.Code(err))
		})
	}
}
