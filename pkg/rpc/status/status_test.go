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

package status

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	gstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const okStatusErrMsg = "no error details for status with code OK"

func assertDetails(t *testing.T, expected []proto.Message, actual []any) {
	t.Helper()
	require.Len(t, actual, len(expected))
	for i, exp := range expected {
		act, ok := actual[i].(proto.Message)
		require.True(t, ok, "detail %d is not a proto message: %v", i, actual[i])
		assert.IsType(t, exp, act, "detail %d", i)
		assert.True(t, proto.Equal(exp, act), "detail %d: expected %v, got %v", i, exp, act)
	}
}

func TestWithDetails(t *testing.T) {
	t.Parallel()
	existing, err := WithDetails(
		gstatus.New(codes.FailedPrecondition, "precondition failed"),
		wrapperspb.String("existing"),
	)
	require.NoError(t, err)
	patterns := []struct {
		desc            string
		status          *gstatus.Status
		details         []proto.Message
		expectedDetails []proto.Message
		expectedErr     string
	}{
		{
			desc:        "error: status with code OK",
			status:      gstatus.New(codes.OK, ""),
			details:     []proto.Message{wrapperspb.String("a")},
			expectedErr: okStatusErrMsg,
		},
		{
			// A typed nil (e.g. (*wrapperspb.StringValue)(nil)) is accepted by
			// anypb.New, so an untyped nil message is used to trigger the error.
			desc:        "error: nil detail message",
			status:      gstatus.New(codes.InvalidArgument, "bad request"),
			details:     []proto.Message{wrapperspb.String("a"), nil},
			expectedErr: "proto: invalid nil source message",
		},
		{
			desc:    "success: no details",
			status:  gstatus.New(codes.InvalidArgument, "bad request"),
			details: nil,
		},
		{
			desc:    "success: single detail",
			status:  gstatus.New(codes.NotFound, "not found"),
			details: []proto.Message{wrapperspb.String("a")},
		},
		{
			desc:   "success: multiple details in order",
			status: gstatus.New(codes.InvalidArgument, "bad request"),
			details: []proto.Message{
				wrapperspb.String("a"),
				wrapperspb.Int32(2),
				wrapperspb.Bool(true),
				wrapperspb.String("b"),
			},
		},
		{
			desc:   "success: appends to existing details",
			status: existing,
			details: []proto.Message{
				wrapperspb.Int32(1),
				wrapperspb.String("new"),
			},
			expectedDetails: []proto.Message{
				wrapperspb.String("existing"),
				wrapperspb.Int32(1),
				wrapperspb.String("new"),
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			st, err := WithDetails(p.status, p.details...)
			if p.expectedErr != "" {
				assert.Nil(t, st)
				require.Error(t, err)
				assert.EqualError(t, err, p.expectedErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, st)
			assert.Equal(t, p.status.Code(), st.Code())
			assert.Equal(t, p.status.Message(), st.Message())
			expected := p.details
			if p.expectedDetails != nil {
				expected = p.expectedDetails
			}
			assertDetails(t, expected, st.Details())
		})
	}
}

func TestWithDetailsValues(t *testing.T) {
	t.Parallel()
	st, err := WithDetails(
		gstatus.New(codes.InvalidArgument, "bad request"),
		wrapperspb.String("a"),
		wrapperspb.Int32(2),
	)
	require.NoError(t, err)
	details := st.Details()
	require.Len(t, details, 2)

	s, ok := details[0].(*wrapperspb.StringValue)
	require.True(t, ok, "unexpected type: %T", details[0])
	assert.Equal(t, "a", s.Value)

	i, ok := details[1].(*wrapperspb.Int32Value)
	require.True(t, ok, "unexpected type: %T", details[1])
	assert.Equal(t, int32(2), i.Value)
}

func TestMustWithDetails(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc          string
		status        *gstatus.Status
		details       []proto.Message
		expectedPanic string
	}{
		{
			desc:          "panic: status with code OK",
			status:        gstatus.New(codes.OK, ""),
			details:       []proto.Message{wrapperspb.String("a")},
			expectedPanic: okStatusErrMsg,
		},
		{
			desc:    "success: no details",
			status:  gstatus.New(codes.Internal, "internal"),
			details: nil,
		},
		{
			desc:   "success: multiple details",
			status: gstatus.New(codes.InvalidArgument, "bad request"),
			details: []proto.Message{
				wrapperspb.String("a"),
				wrapperspb.Int32(2),
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			if p.expectedPanic != "" {
				assert.PanicsWithError(t, p.expectedPanic, func() {
					_ = MustWithDetails(p.status, p.details...)
				})
				return
			}
			err := MustWithDetails(p.status, p.details...)
			require.Error(t, err)
			st, ok := gstatus.FromError(err)
			require.True(t, ok)
			assert.Equal(t, p.status.Code(), st.Code())
			assert.Equal(t, p.status.Message(), st.Message())
			assertDetails(t, p.details, st.Details())
		})
	}
}
