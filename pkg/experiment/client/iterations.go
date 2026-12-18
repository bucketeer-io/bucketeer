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

package client

import (
	"context"

	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

// FillIterations sets the iterations of each experiment, without their
// feature snapshots, so late events of an earlier iteration still link.
func FillIterations(
	ctx context.Context,
	c proto.ExperimentServiceClient,
	experiments []*proto.Experiment,
	environmentID string,
) error {
	for _, exp := range experiments {
		// A holdout experiment has no iterations.
		if exp.Kind == proto.Experiment_HOLDOUT {
			continue
		}
		resp, err := c.ListExperimentIterations(ctx, &proto.ListExperimentIterationsRequest{
			Id:            exp.Id,
			EnvironmentId: environmentID,
		})
		if err != nil {
			return err
		}
		for _, it := range resp.Iterations {
			it.FeatureSnapshot = nil
		}
		exp.Iterations = resp.Iterations
	}
	return nil
}
