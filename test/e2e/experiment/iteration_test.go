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

package experiment

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	btproto "github.com/bucketeer-io/bucketeer/v2/proto/batch"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	ecproto "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

// iterationResultTimeout bounds the wait for the calculator to write the
// result of an iteration.
const iterationResultTimeout = 5 * time.Minute

// An experiment starts with iteration 1, which has the ID of the experiment
// and the flag as it was when the experiment started. The flag is locked while
// an iteration runs and can be updated once it stops. The next iteration
// takes the flag as it is then, and stopping the experiment stops it.
func TestExperimentIterationLifecycle(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), 2*timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	experiment := createRunningExperiment(ctx, t, c, feature, goalIDs, time.Now().Add(time.Hour))
	t.Cleanup(func() { forceStopExperiment(t, experiment.Id) })

	iterations := listIterations(ctx, t, c, experiment.Id)
	require.Len(t, iterations, 1)
	first := iterations[0]
	assert.Equal(t, experiment.Id, first.Id)
	assert.Equal(t, int32(1), first.Sequence)
	assert.Equal(t, experimentproto.Experiment_RUNNING, first.Status)
	assert.Equal(t, experiment.FeatureVersion, first.FeatureVersion)
	assert.Equal(t, experiment.StartAt, first.StartAt)
	assert.Equal(t, experiment.StopAt, first.StopAt)
	assert.Zero(t, first.StoppedAt)
	require.NotNil(t, first.FeatureSnapshot)
	assert.Equal(t, feature.SamplingSeed, first.FeatureSnapshot.SamplingSeed)
	assert.True(t, proto.Equal(feature.DefaultStrategy, first.FeatureSnapshot.DefaultStrategy))

	_, err := startIteration(ctx, c, &experimentproto.StartExperimentIterationRequest{Id: experiment.Id})
	requireIterationRejected(t, err, "a new iteration can only start")
	err = updateDefaultStrategy(ctx, featureClient, feature)
	requireFailedPrecondition(t, err, "HasRunningExperiment")

	stopped := stopIteration(ctx, t, c, experiment.Id)
	assert.Equal(t, first.Id, stopped.Id)
	assert.Equal(t, experimentproto.Experiment_FORCE_STOPPED, stopped.Status)
	assert.NotZero(t, stopped.StoppedAt)
	assert.Equal(t, experimentproto.Experiment_RUNNING, getExperiment(ctx, t, c, experiment.Id).Status)
	_, err = c.StopExperimentIteration(ctx, &experimentproto.StopExperimentIterationRequest{
		Id:            experiment.Id,
		EnvironmentId: *environmentID,
	})
	requireIterationRejected(t, err, "no iteration of the experiment is running")

	require.NoError(t, updateDefaultStrategy(ctx, featureClient, feature))
	updated := getFeature(ctx, t, featureID)
	require.Greater(t, updated.Version, feature.Version)
	waitPastSecond(stopped.StoppedAt)

	_, err = startIteration(ctx, c, &experimentproto.StartExperimentIterationRequest{
		Id:     experiment.Id,
		StopAt: experiment.StopAt + 60,
	})
	requireIterationRejected(t, err, "the iteration must stop after now")

	second, err := startIteration(ctx, c, &experimentproto.StartExperimentIterationRequest{
		Id:               experiment.Id,
		EnrollmentTarget: &experimentproto.EnrollmentTarget{},
	})
	require.NoError(t, err)
	// Read again: the start may write the rollout to the flag.
	updated = getFeature(ctx, t, featureID)
	assert.Equal(t, int32(2), second.Sequence)
	assert.Equal(t, experimentproto.Experiment_RUNNING, second.Status)
	assert.Equal(t, updated.Version, second.FeatureVersion)
	assert.Equal(t, experiment.StopAt, second.StopAt)
	assert.Greater(t, second.StartAt, stopped.StoppedAt)
	assert.False(t, second.ResetSamplingSeed)
	require.NotNil(t, second.Enrollment)
	assert.Empty(t, second.Enrollment.RuleId)
	assert.True(t, proto.Equal(updated.DefaultStrategy.RolloutStrategy, second.Enrollment.RolloutStrategy))
	require.NotNil(t, second.FeatureSnapshot)
	assert.True(t, proto.Equal(updated.DefaultStrategy, second.FeatureSnapshot.DefaultStrategy))

	// The experiment runs with the latest iteration.
	running := getExperiment(ctx, t, c, experiment.Id)
	assert.Equal(t, second.FeatureVersion, running.FeatureVersion)
	assert.True(t, proto.Equal(second.Enrollment, running.Enrollment))

	iterations = listIterations(ctx, t, c, experiment.Id)
	require.Len(t, iterations, 2)
	assert.Equal(t, first.Id, iterations[0].Id)
	assert.Equal(t, second.Id, iterations[1].Id)
	// The first iteration keeps the flag it ran with.
	assert.True(t, proto.Equal(feature.DefaultStrategy, iterations[0].FeatureSnapshot.DefaultStrategy))
	assert.Equal(t, feature.Version, iterations[0].FeatureVersion)

	// A stop for the first iteration leaves the second one running.
	_, err = c.StopExperimentIteration(ctx, &experimentproto.StopExperimentIterationRequest{
		Id:            first.Id,
		EnvironmentId: *environmentID,
	})
	requireIterationRejected(t, err, "no iteration of the experiment is running")

	stopExperiment(ctx, t, c, experiment.Id)
	iterations = listIterations(ctx, t, c, experiment.Id)
	require.Len(t, iterations, 2)
	assert.Equal(t, experimentproto.Experiment_FORCE_STOPPED, iterations[1].Status)
	assert.NotZero(t, iterations[1].StoppedAt)
	_, err = startIteration(ctx, c, &experimentproto.StartExperimentIterationRequest{Id: experiment.Id})
	requireIterationRejected(t, err, "a new iteration can only start")
}

// An iteration that resets the sampling seed writes a new flag version, and
// it can stop before the experiment.
func TestStartIterationWithResetSamplingSeed(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	experiment := createRunningExperiment(ctx, t, c, feature, goalIDs, time.Now().Add(time.Hour))
	t.Cleanup(func() { forceStopExperiment(t, experiment.Id) })

	stopped := stopIteration(ctx, t, c, experiment.Id)
	waitPastSecond(stopped.StoppedAt)
	stopAt := experiment.StopAt - 600
	second, err := startIteration(ctx, c, &experimentproto.StartExperimentIterationRequest{
		Id:                experiment.Id,
		ResetSamplingSeed: true,
		StopAt:            stopAt,
	})
	require.NoError(t, err)

	reseeded := getFeature(ctx, t, featureID)
	assert.NotEqual(t, feature.SamplingSeed, reseeded.SamplingSeed)
	assert.Equal(t, feature.Version+1, reseeded.Version)
	assert.True(t, second.ResetSamplingSeed)
	assert.Equal(t, reseeded.Version, second.FeatureVersion)
	assert.Equal(t, stopAt, second.StopAt)
	require.NotNil(t, second.FeatureSnapshot)
	assert.Equal(t, reseeded.SamplingSeed, second.FeatureSnapshot.SamplingSeed)
	assert.Equal(t, reseeded.Version, getExperiment(ctx, t, c, experiment.Id).FeatureVersion)

	iterations := listIterations(ctx, t, c, experiment.Id)
	require.Len(t, iterations, 2)
	assert.Equal(t, feature.SamplingSeed, iterations[0].FeatureSnapshot.SamplingSeed)
	assert.Equal(t, second.Id, stopIteration(ctx, t, c, second.Id).Id)
}

// Each iteration counts the events of its own flag version and period, an
// event of an earlier iteration that arrives after the next one started is
// still counted in it, and the calculator writes a result for each one.
func TestIterationsCountTheirOwnEvents(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	experiment := s.startExperiment(t, nil)
	all := func(enrollmentUser) bool { return true }
	s.requireCounts(t, experiment, all)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	first := stopIteration(ctx, t, s.experimentClient, experiment.Id)
	waitPastSecond(first.StoppedAt)
	second, err := startIteration(ctx, s.experimentClient, &experimentproto.StartExperimentIterationRequest{
		Id:                experiment.Id,
		ResetSamplingSeed: true,
	})
	require.NoError(t, err)
	refreshExperimentCache(t)

	// The users of iteration 2 are evaluated with the reseeded flag.
	next := *s
	next.feature = getFeature(ctx, t, s.feature.Id)
	require.Equal(t, second.FeatureVersion, next.feature.Version)
	next.users = nil
	next.pickUsers(t, targetedUserID(t, s.feature))
	next.requireCounts(t, iterationAsExperiment(experiment, second), all)

	// Users of iteration 1 whose events arrive after iteration 2 started.
	firstWindow := iterationAsExperiment(experiment, first)
	want := wantAllCounted(s.users)
	evaluatedAt := first.StoppedAt - 1
	late := make([]*eventproto.Event, 0, 4)
	for i := 0; i < 4; i++ {
		user := &userproto.User{Id: newEnrollmentUserID(t)}
		e := s.evaluate(t, s.feature, user)
		c := want[e.VariationId]
		c.users++
		c.events++
		want[e.VariationId] = c
		late = append(late, newEnrollmentEvent(t, &eventproto.EvaluationEvent{
			Timestamp:      evaluatedAt,
			FeatureId:      e.FeatureId,
			FeatureVersion: e.FeatureVersion,
			UserId:         user.Id,
			VariationId:    e.VariationId,
			User:           user,
			Reason:         e.Reason,
			Tag:            s.feature.Tags[0],
		}))
	}
	registerUntilCounted(t, "the late evaluation rows of iteration 1", late, want, func() (map[string]variationCount, error) {
		return s.evaluationCounts(firstWindow)
	})

	// The calculator writes one result per iteration.
	requireIterationResult(t, s, experiment.Id, first.Id, totalUsers(want))
	requireIterationResult(t, s, experiment.Id, second.Id, totalUsers(wantAllCounted(next.users)))
}

// An experiment that stopped on its flag version does not take the events of
// a later experiment on the same flag version, even when it is listed first.
func TestEventsCountWhenAnEarlierExperimentSharesTheFlagVersion(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	// Experiments are listed by name, so this one comes first.
	earlier := createStoppingExperiment(ctx, t, s, fmt.Sprintf("%s-a-earlier-%s", prefixTestName, newUUID(t)))
	waitUntilStopped(ctx, t, s.experimentClient, earlier)

	experiment := s.startExperiment(t, nil)
	require.Equal(t, earlier.FeatureVersion, experiment.FeatureVersion)
	s.requireCounts(t, experiment, func(enrollmentUser) bool { return true })
}

// ---- helpers ----

func listIterations(
	ctx context.Context,
	t *testing.T,
	c experimentclient.Client,
	id string,
) []*experimentproto.ExperimentIteration {
	t.Helper()
	resp, err := c.ListExperimentIterations(ctx, &experimentproto.ListExperimentIterationsRequest{
		Id:            id,
		EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	return resp.Iterations
}

func startIteration(
	ctx context.Context,
	c experimentclient.Client,
	req *experimentproto.StartExperimentIterationRequest,
) (*experimentproto.ExperimentIteration, error) {
	req.EnvironmentId = *environmentID
	resp, err := c.StartExperimentIteration(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Iteration, nil
}

func stopIteration(
	ctx context.Context,
	t *testing.T,
	c experimentclient.Client,
	id string,
) *experimentproto.ExperimentIteration {
	t.Helper()
	resp, err := c.StopExperimentIteration(ctx, &experimentproto.StopExperimentIterationRequest{
		Id:            id,
		EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	return resp.Iteration
}

// waitPastSecond waits until the second after stoppedAt: the next iteration
// cannot start in the second the previous one stopped.
func waitPastSecond(stoppedAt int64) {
	for time.Now().Unix() <= stoppedAt {
		time.Sleep(200 * time.Millisecond)
	}
}

func requireIterationRejected(t *testing.T, err error, message string) {
	t.Helper()
	require.Error(t, err)
	st := status.Convert(err)
	require.Equal(t, codes.FailedPrecondition, st.Code(), "unexpected error: %v", err)
	require.Contains(t, st.Message(), message)
}

// updateDefaultStrategy changes the default strategy of the flag to a
// rollout that splits the users evenly between its two variations.
func updateDefaultStrategy(
	ctx context.Context,
	c featureclient.Client,
	feature *featureproto.Feature,
) error {
	_, err := c.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            feature.Id,
		EnvironmentId: *environmentID,
		DefaultStrategy: &featureproto.Strategy{
			Type: featureproto.Strategy_ROLLOUT,
			RolloutStrategy: &featureproto.RolloutStrategy{
				Variations: []*featureproto.RolloutStrategy_Variation{
					{Variation: feature.Variations[0].Id, Weight: 50000},
					{Variation: feature.Variations[1].Id, Weight: 50000},
				},
			},
		},
	})
	return err
}

// iterationAsExperiment returns the experiment with the flag version and
// period of the iteration, which is what its rows are counted for.
func iterationAsExperiment(
	experiment *experimentproto.Experiment,
	it *experimentproto.ExperimentIteration,
) *experimentproto.Experiment {
	e := proto.Clone(experiment).(*experimentproto.Experiment)
	e.FeatureVersion = it.FeatureVersion
	e.StartAt = it.StartAt
	e.StopAt = it.StopAt
	if it.StoppedAt > 0 {
		e.StopAt = min(it.StopAt, it.StoppedAt)
	}
	return e
}

func targetedUserID(t *testing.T, feature *featureproto.Feature) string {
	t.Helper()
	for _, target := range feature.Targets {
		if len(target.Users) > 0 {
			return target.Users[0]
		}
	}
	t.Fatal("the flag has no targeted user")
	return ""
}

func wantAllCounted(users []enrollmentUser) map[string]variationCount {
	want := make(map[string]variationCount)
	for _, u := range users {
		c := want[u.evaluation.VariationId]
		c.users++
		c.events++
		want[u.evaluation.VariationId] = c
	}
	return want
}

func totalUsers(counts map[string]variationCount) int64 {
	var total int64
	for _, c := range counts {
		total += c.users
	}
	return total
}

// requireIterationResult runs the calculator until the result of the
// iteration counts the users.
func requireIterationResult(t *testing.T, s *enrollmentScenario, experimentID, iterationID string, users int64) {
	t.Helper()
	batchClient := newBatchClient(t)
	defer batchClient.Close()
	deadline := time.Now().Add(iterationResultTimeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := batchClient.ExecuteBatchJob(ctx, &btproto.BatchJobRequest{Job: btproto.BatchJob_ExperimentCalculator})
		if err != nil {
			t.Logf("ExecuteBatchJob %s: %v", btproto.BatchJob_ExperimentCalculator, err)
		}
		resp, err := s.counterClient.GetExperimentResult(ctx, &ecproto.GetExperimentResultRequest{
			ExperimentId:  experimentID,
			EnvironmentId: *environmentID,
			IterationId:   iterationID,
		})
		cancel()
		if err == nil && resp.ExperimentResult.TotalEvaluationUserCount == users {
			assert.Equal(t, iterationID, resp.ExperimentResult.Id)
			return
		}
		if time.Now().After(deadline) {
			require.NoError(t, err, "result of iteration %s", iterationID)
			require.Equal(t, users, resp.ExperimentResult.TotalEvaluationUserCount,
				"users in the result of iteration %s", iterationID)
		}
		time.Sleep(enrollmentResendInterval)
	}
}

// createStoppingExperiment creates an experiment on the flag of the scenario
// that counts every user, starts it, and lets it stop on its own a few
// seconds after the start.
func createStoppingExperiment(
	ctx context.Context,
	t *testing.T,
	s *enrollmentScenario,
	name string,
) *experimentproto.Experiment {
	t.Helper()
	// The start is ahead of the status job, and the stop ahead of the start.
	now := time.Now()
	created, err := s.experimentClient.CreateExperiment(ctx, &experimentproto.CreateExperimentRequest{
		EnvironmentId:   *environmentID,
		FeatureId:       s.feature.Id,
		GoalIds:         []string{s.goalID},
		Name:            name,
		StartAt:         now.Add(2 * time.Minute).Unix(),
		StopAt:          now.Add(2*time.Minute + 15*time.Second).Unix(),
		BaseVariationId: s.variationA,
	})
	require.NoError(t, err)
	t.Cleanup(func() { forceStopExperiment(t, created.Experiment.Id) })
	_, err = s.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            created.Experiment.Id,
		EnvironmentId: *environmentID,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	})
	require.NoError(t, err)
	return getExperiment(ctx, t, s.experimentClient, created.Experiment.Id)
}

// waitUntilStopped runs the status job until it stores the experiment as
// stopped.
func waitUntilStopped(
	ctx context.Context,
	t *testing.T,
	c experimentclient.Client,
	experiment *experimentproto.Experiment,
) {
	t.Helper()
	batchClient := newBatchClient(t)
	defer batchClient.Close()
	for time.Now().Unix() <= experiment.StopAt {
		time.Sleep(time.Second)
	}
	for i := 0; i < retryTimes; i++ {
		_, err := batchClient.ExecuteBatchJob(ctx, &btproto.BatchJobRequest{Job: btproto.BatchJob_ExperimentStatusUpdater})
		if err != nil {
			t.Logf("ExecuteBatchJob %s: %v", btproto.BatchJob_ExperimentStatusUpdater, err)
		}
		if getExperiment(ctx, t, c, experiment.Id).Status == experimentproto.Experiment_STOPPED {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("experiment %s did not stop", experiment.Id)
}
