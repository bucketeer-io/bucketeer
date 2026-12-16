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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	cachev3mock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	mockexperimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	"github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	gwproto "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
)

// The public API passes the enrollment target of a create request on as it
// got it, and returns the experiment with the enrollment the service gave it.
func TestGrpcGatewayService_CreateExperimentEnrollmentTarget(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc   string
		target *experiment.EnrollmentTarget
	}{
		{
			desc:   "no target",
			target: nil,
		},
		{
			desc:   "the default strategy",
			target: &experiment.EnrollmentTarget{},
		},
		{
			desc:   "a rule",
			target: &experiment.EnrollmentTarget{RuleId: "rule-1"},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			gs := newGrpcGatewayServiceWithMock(t, gomock.NewController(t))
			gs.environmentAPIKeyCache.(*cachev3mock.MockEnvironmentAPIKeyCache).EXPECT().Get(gomock.Any()).Return(
				&accountproto.EnvironmentAPIKey{
					Environment: &environmentproto.EnvironmentV2{Id: "ns0"},
					ApiKey: &accountproto.APIKey{
						Id:   "id-0",
						Role: accountproto.APIKey_PUBLIC_API_WRITE,
					},
				}, nil)
			created := &experiment.Experiment{Id: "exp-1"}
			if p.target != nil {
				created.Enrollment = &experiment.Enrollment{RuleId: p.target.RuleId, SamplingSeed: "seed"}
			}
			var sent *experiment.CreateExperimentRequest
			gs.experimentClient.(*mockexperimentclient.MockClient).EXPECT().CreateExperiment(
				gomock.Any(), gomock.Any(),
			).DoAndReturn(func(
				_ context.Context, req *experiment.CreateExperimentRequest, _ ...any,
			) (*experiment.CreateExperimentResponse, error) {
				sent = req
				return &experiment.CreateExperimentResponse{Experiment: created}, nil
			})
			ctx := metadata.NewIncomingContext(context.TODO(), metadata.MD{
				"authorization": []string{"test-key"},
			})
			actual, err := gs.CreateExperiment(ctx, &gwproto.CreateExperimentRequest{
				FeatureId:        "feature-1",
				GoalIds:          []string{"goal-1"},
				Name:             "experiment",
				StartAt:          1,
				StopAt:           2,
				BaseVariationId:  "variation-a",
				EnrollmentTarget: p.target,
			})
			require.NoError(t, err)
			require.NotNil(t, sent)
			if p.target == nil {
				// Nil is what creates an experiment without an enrollment.
				assert.Nil(t, sent.EnrollmentTarget)
			} else {
				require.NotNil(t, sent.EnrollmentTarget)
				assert.True(t, proto.Equal(p.target, sent.EnrollmentTarget))
			}
			assert.Equal(t, "ns0", sent.EnvironmentId)
			assert.Equal(t, "feature-1", sent.FeatureId)
			assert.Equal(t, "variation-a", sent.BaseVariationId)
			assert.True(t, proto.Equal(created, actual.Experiment))
		})
	}
}
