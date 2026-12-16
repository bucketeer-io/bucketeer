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
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	autoopsclient "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	rpcclient "github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// An experiment is rejected on a flag that is off: the flag serves the off
// variation to everyone, and the experiment would lock it in that state.
func TestCreateExperimentOnDisabledFlagIsRejected(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	featureClient := newFeatureClient(t)
	defer featureClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	setFeatureEnabled(ctx, t, featureClient, featureID, false)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	startAt := time.Now()

	_, err := c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, startAt.Add(time.Hour)),
	)
	requireFailedPrecondition(t, err, "ExperimentFeatureFlagDisabled")

	// The same request passes once the flag is on.
	setFeatureEnabled(ctx, t, featureClient, featureID, true)
	resp, err := c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, startAt.Add(time.Hour)),
	)
	require.NoError(t, err)
	stopExperiment(ctx, t, c, resp.Experiment.Id)
}

// An experiment is rejected on a flag with a progressive rollout that is
// still to run: the rollout would change the flag during the experiment.
func TestCreateExperimentOnFlagWithProgressiveRolloutIsRejected(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	autoOpsClient := newAutoOpsClient(t)
	defer autoOpsClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	startAt := time.Now()

	rollout, err := autoOpsClient.CreateProgressiveRollout(ctx, &autoopsproto.CreateProgressiveRolloutRequest{
		EnvironmentId: *environmentID,
		FeatureId:     featureID,
		ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{
			Schedules: []*autoopsproto.ProgressiveRolloutSchedule{
				{Weight: 20000, ExecuteAt: startAt.AddDate(0, 0, 3).Unix()},
				{Weight: 40000, ExecuteAt: startAt.AddDate(0, 0, 6).Unix()},
			},
			ControlVariationId: feature.Variations[0].Id,
			TargetVariationId:  feature.Variations[1].Id,
		},
	})
	require.NoError(t, err)
	rolloutID := rollout.ProgressiveRollout.Id

	_, err = c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, startAt.Add(time.Hour)),
	)
	requireFailedPrecondition(t, err, "ExperimentWaitingOrRunningProgressiveRolloutExists")

	// The same request passes once the rollout is stopped.
	_, err = autoOpsClient.StopProgressiveRollout(ctx, &autoopsproto.StopProgressiveRolloutRequest{
		EnvironmentId: *environmentID,
		Id:            rolloutID,
		StoppedBy:     autoopsproto.ProgressiveRollout_USER,
	})
	require.NoError(t, err)
	resp, err := c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, startAt.Add(time.Hour)),
	)
	require.NoError(t, err)
	stopExperiment(ctx, t, c, resp.Experiment.Id)
}

// A progressive rollout is rejected on a flag with an experiment that is
// still to run. The experiments are listed in the environment of the flag.
func TestProgressiveRolloutOnFlagWithExperimentIsRejected(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	autoOpsClient := newAutoOpsClient(t)
	defer autoOpsClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	startAt := time.Now().Add(time.Hour)

	resp, err := c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, startAt.Add(time.Hour)),
	)
	require.NoError(t, err)
	experimentID := resp.Experiment.Id
	t.Cleanup(func() { forceStopExperiment(t, experimentID) })

	newRollout := func() *autoopsproto.CreateProgressiveRolloutRequest {
		return &autoopsproto.CreateProgressiveRolloutRequest{
			EnvironmentId: *environmentID,
			FeatureId:     featureID,
			ProgressiveRolloutManualScheduleClause: &autoopsproto.ProgressiveRolloutManualScheduleClause{
				Schedules: []*autoopsproto.ProgressiveRolloutSchedule{
					{Weight: 20000, ExecuteAt: startAt.AddDate(0, 0, 3).Unix()},
					{Weight: 40000, ExecuteAt: startAt.AddDate(0, 0, 6).Unix()},
				},
				ControlVariationId: feature.Variations[0].Id,
				TargetVariationId:  feature.Variations[1].Id,
			},
		}
	}
	_, err = autoOpsClient.CreateProgressiveRollout(ctx, newRollout())
	requireFailedPrecondition(t, err, "AutoOpsWaitingOrRunningExperimentExists")

	// The same rollout is accepted once the experiment is stopped.
	stopExperiment(ctx, t, c, experimentID)
	created, err := autoOpsClient.CreateProgressiveRollout(ctx, newRollout())
	require.NoError(t, err)
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), timeout)
		defer stopCancel()
		client := newAutoOpsClient(t)
		defer client.Close()
		_, err := client.StopProgressiveRollout(stopCtx, &autoopsproto.StopProgressiveRolloutRequest{
			EnvironmentId: *environmentID,
			Id:            created.ProgressiveRollout.Id,
			StoppedBy:     autoopsproto.ProgressiveRollout_USER,
		})
		if err != nil {
			t.Logf("Failed to stop the progressive rollout %s: %v", created.ProgressiveRollout.Id, err)
		}
	})
}

// An experiment is rejected on a flag with a schedule that runs before the
// experiment stops, at creation and when its period is moved later.
func TestCreateExperimentOnFlagWithScheduleBeforeStopIsRejected(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	autoOpsClient := newAutoOpsClient(t)
	defer autoOpsClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	startAt := time.Now()
	scheduleAt := startAt.Add(2 * time.Hour)

	rule := createSchedule(ctx, t, autoOpsClient, featureID, scheduleAt)
	// The schedule is two hours away and must never run in this environment.
	t.Cleanup(func() { deleteAutoOpsRule(t, rule.Id) })

	// The experiment would still run when the schedule disables the flag.
	_, err := c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, scheduleAt.Add(time.Hour)),
	)
	requireFailedPrecondition(t, err, "ExperimentScheduledOperationBeforeStop")
	// A schedule that runs at the very second the experiment stops counts too.
	_, err = c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, scheduleAt),
	)
	requireFailedPrecondition(t, err, "ExperimentScheduledOperationBeforeStop")

	// An experiment that stops before the schedule is accepted.
	resp, err := c.CreateExperiment(
		ctx, newCreateExperimentRequest(feature, goalIDs, startAt, scheduleAt.Add(-time.Hour)),
	)
	require.NoError(t, err)
	experimentID := resp.Experiment.Id
	t.Cleanup(func() { forceStopExperiment(t, experimentID) })

	// Its period cannot be moved past the schedule afterwards.
	_, err = c.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            experimentID,
		EnvironmentId: *environmentID,
		StartAt:       wrapperspb.Int64(startAt.Unix()),
		StopAt:        wrapperspb.Int64(scheduleAt.Add(time.Hour).Unix()),
	})
	requireFailedPrecondition(t, err, "ExperimentScheduledOperationBeforeStop")
	// It can still be moved as long as it stops before the schedule.
	_, err = c.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            experimentID,
		EnvironmentId: *environmentID,
		StartAt:       wrapperspb.Int64(startAt.Unix()),
		StopAt:        wrapperspb.Int64(scheduleAt.Add(-30 * time.Minute).Unix()),
	})
	require.NoError(t, err)
}

// A schedule that runs before a running experiment stops is rejected, when it
// is created and when an existing schedule is moved earlier.
func TestScheduleBeforeRunningExperimentStopIsRejected(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	autoOpsClient := newAutoOpsClient(t)
	defer autoOpsClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	stopAt := time.Now().Add(2 * time.Hour)
	experiment := createRunningExperiment(ctx, t, c, feature, goalIDs, stopAt)
	t.Cleanup(func() { forceStopExperiment(t, experiment.Id) })

	newScheduleRequest := func(at time.Time) *autoopsproto.CreateAutoOpsRuleRequest {
		return &autoopsproto.CreateAutoOpsRuleRequest{
			EnvironmentId: *environmentID,
			FeatureId:     featureID,
			OpsType:       autoopsproto.OpsType_SCHEDULE,
			DatetimeClauses: []*autoopsproto.DatetimeClause{
				{Time: at.Unix(), ActionType: autoopsproto.ActionType_DISABLE},
			},
		}
	}

	// The schedule would disable the flag while the experiment runs.
	_, err := autoOpsClient.CreateAutoOpsRule(ctx, newScheduleRequest(stopAt.Add(-time.Hour)))
	requireFailedPrecondition(t, err, "AutoOpsScheduleBeforeExperimentStop")
	// A schedule that runs at the very second the experiment stops counts too.
	_, err = autoOpsClient.CreateAutoOpsRule(ctx, newScheduleRequest(stopAt))
	requireFailedPrecondition(t, err, "AutoOpsScheduleBeforeExperimentStop")

	// A schedule that runs after the experiment is accepted.
	resp, err := autoOpsClient.CreateAutoOpsRule(ctx, newScheduleRequest(stopAt.Add(time.Hour)))
	require.NoError(t, err)
	rule := resp.AutoOpsRule
	// The schedule is hours away and must never run in this environment.
	t.Cleanup(func() { deleteAutoOpsRule(t, rule.Id) })
	require.Len(t, rule.Clauses, 1)

	// It cannot be moved before the end of the experiment afterwards.
	_, err = autoOpsClient.UpdateAutoOpsRule(ctx, &autoopsproto.UpdateAutoOpsRuleRequest{
		Id:            rule.Id,
		EnvironmentId: *environmentID,
		DatetimeClauseChanges: []*autoopsproto.DatetimeClauseChange{{
			Id:         rule.Clauses[0].Id,
			ChangeType: autoopsproto.ChangeType_UPDATE,
			Clause: &autoopsproto.DatetimeClause{
				Time:       stopAt.Add(-time.Hour).Unix(),
				ActionType: autoopsproto.ActionType_DISABLE,
			},
		}},
	})
	requireFailedPrecondition(t, err, "AutoOpsScheduleBeforeExperimentStop")
}

// A flag trigger is never held back by an experiment. When it turns the flag
// off, the running experiment is stopped, and the flag, which the experiment
// locked, can be edited again.
func TestFlagTriggerTurningFlagOffStopsRunningExperiment(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	featureClient := newFeatureClient(t)
	defer featureClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	require.True(t, feature.Enabled)
	goalIDs := createGoals(ctx, t, c, 1)
	experiment := createRunningExperiment(ctx, t, c, feature, goalIDs, time.Now().Add(time.Hour))
	t.Cleanup(func() { forceStopExperiment(t, experiment.Id) })

	// The running experiment locks the flag against an update.
	description := "edited after the experiment was stopped"
	_, err := featureClient.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
		Description:   wrapperspb.String(description),
	})
	require.Equal(t, codes.FailedPrecondition, status.Code(err), "the flag must be locked: %v", err)

	triggerURL := createFlagTrigger(ctx, t, featureClient, featureID, featureproto.FlagTrigger_Action_OFF)
	beforeTrigger := time.Now().Unix()
	callFlagTrigger(t, triggerURL)

	// The trigger turned the flag off.
	triggered := getFeature(ctx, t, featureID)
	assert.False(t, triggered.Enabled)
	assert.Greater(t, triggered.Version, feature.Version)

	// The experiment is stopped the way a user stops it before its end.
	stopped := getExperiment(ctx, t, c, experiment.Id)
	assert.Equal(t, experimentproto.Experiment_FORCE_STOPPED, stopped.Status)
	assert.GreaterOrEqual(t, stopped.StoppedAt, beforeTrigger)
	assert.LessOrEqual(t, stopped.StoppedAt, time.Now().Unix())

	// The flag is editable again.
	_, err = featureClient.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
		Description:   wrapperspb.String(description),
	})
	require.NoError(t, err)
	assert.Equal(t, description, getFeature(ctx, t, featureID).Description)
}

// A flag trigger that asks for the state the flag is already in changes
// nothing, so the running experiment keeps running.
func TestFlagTriggerThatChangesNothingStopsNothing(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	featureClient := newFeatureClient(t)
	defer featureClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	require.True(t, feature.Enabled)
	goalIDs := createGoals(ctx, t, c, 1)
	experiment := createRunningExperiment(ctx, t, c, feature, goalIDs, time.Now().Add(time.Hour))
	t.Cleanup(func() { forceStopExperiment(t, experiment.Id) })

	// The flag is on, and the trigger turns it on.
	triggerURL := createFlagTrigger(ctx, t, featureClient, featureID, featureproto.FlagTrigger_Action_ON)
	callFlagTrigger(t, triggerURL)

	// The flag was not written.
	triggered := getFeature(ctx, t, featureID)
	assert.True(t, triggered.Enabled)
	assert.Equal(t, feature.Version, triggered.Version)

	// The experiment was not touched.
	running := getExperiment(ctx, t, c, experiment.Id)
	assert.Equal(t, experimentproto.Experiment_RUNNING, running.Status)
	assert.Equal(t, experiment.StoppedAt, running.StoppedAt)
}

func newCreateExperimentRequest(
	feature *featureproto.Feature,
	goalIDs []string,
	startAt, stopAt time.Time,
) *experimentproto.CreateExperimentRequest {
	return &experimentproto.CreateExperimentRequest{
		FeatureId:       feature.Id,
		StartAt:         startAt.Unix(),
		StopAt:          stopAt.Unix(),
		GoalIds:         goalIDs,
		Name:            strings.Join(goalIDs, ","),
		BaseVariationId: feature.Variations[0].Id,
		EnvironmentId:   *environmentID,
	}
}

// createRunningExperiment creates an experiment and starts it at once,
// instead of waiting for the batch job that starts the waiting experiments.
// stopAt must be more than a minute away.
//
// The experiment is created with a start time that is still to come. The
// batch job leaves such an experiment alone, so it cannot start it between
// the two calls below, which would make the second one fail. Starting the
// experiment by hand moves its start time to now.
func createRunningExperiment(
	ctx context.Context,
	t *testing.T,
	client experimentclient.Client,
	feature *featureproto.Feature,
	goalIDs []string,
	stopAt time.Time,
) *experimentproto.Experiment {
	t.Helper()
	startAt := stopAt.Add(-time.Minute)
	require.True(t, startAt.After(time.Now()), "stopAt is too close: %v", stopAt)
	resp, err := client.CreateExperiment(ctx, newCreateExperimentRequest(feature, goalIDs, startAt, stopAt))
	require.NoError(t, err)
	_, err = client.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            resp.Experiment.Id,
		EnvironmentId: *environmentID,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	})
	require.NoError(t, err)
	experiment := getExperiment(ctx, t, client, resp.Experiment.Id)
	require.Equal(t, experimentproto.Experiment_RUNNING, experiment.Status)
	return experiment
}

func getExperiment(
	ctx context.Context,
	t *testing.T,
	client experimentclient.Client,
	id string,
) *experimentproto.Experiment {
	t.Helper()
	resp, err := client.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id:            id,
		EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	return resp.Experiment
}

// forceStopExperiment stops an experiment when a test ends, so that it does
// not stay running in the environment. The context of the test is done by
// then, so it uses its own. It ignores an experiment that is already stopped.
func forceStopExperiment(t *testing.T, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := newExperimentClient(t)
	defer client.Close()
	stopExperiment(ctx, t, client, id)
}

func setFeatureEnabled(
	ctx context.Context,
	t *testing.T,
	client featureclient.Client,
	featureID string,
	enabled bool,
) {
	t.Helper()
	_, err := client.UpdateFeature(ctx, &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
		Enabled:       wrapperspb.Bool(enabled),
	})
	require.NoError(t, err)
}

// createSchedule creates an auto ops rule that disables the flag once at the
// given time.
func createSchedule(
	ctx context.Context,
	t *testing.T,
	client autoopsclient.Client,
	featureID string,
	at time.Time,
) *autoopsproto.AutoOpsRule {
	t.Helper()
	resp, err := client.CreateAutoOpsRule(ctx, &autoopsproto.CreateAutoOpsRuleRequest{
		EnvironmentId: *environmentID,
		FeatureId:     featureID,
		OpsType:       autoopsproto.OpsType_SCHEDULE,
		DatetimeClauses: []*autoopsproto.DatetimeClause{
			{Time: at.Unix(), ActionType: autoopsproto.ActionType_DISABLE},
		},
	})
	require.NoError(t, err)
	return resp.AutoOpsRule
}

// deleteAutoOpsRule deletes a rule when a test ends. The context of the test
// is done by then, so it uses its own.
func deleteAutoOpsRule(t *testing.T, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	client := newAutoOpsClient(t)
	defer client.Close()
	_, err := client.DeleteAutoOpsRule(ctx, &autoopsproto.DeleteAutoOpsRuleRequest{
		Id:            id,
		EnvironmentId: *environmentID,
	})
	if err != nil {
		t.Logf("Failed to delete the auto ops rule %s: %v", id, err)
	}
}

// createFlagTrigger creates a webhook trigger for the flag and returns the
// URL that fires it.
func createFlagTrigger(
	ctx context.Context,
	t *testing.T,
	client featureclient.Client,
	featureID string,
	action featureproto.FlagTrigger_Action,
) string {
	t.Helper()
	resp, err := client.CreateFlagTrigger(ctx, &featureproto.CreateFlagTriggerRequest{
		EnvironmentId: *environmentID,
		FeatureId:     featureID,
		Type:          featureproto.FlagTrigger_Type_WEBHOOK,
		Action:        action,
		Description:   fmt.Sprintf("%s-trigger-%s", prefixTestName, newUUID(t)),
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.GetUrl())
	return resp.GetUrl()
}

// callFlagTrigger fires a trigger the way an external system does: an
// unauthenticated POST to its URL. The call answers once the flag is written
// and the experiments of the flag are dealt with.
func callFlagTrigger(t *testing.T, triggerURL string) {
	t.Helper()
	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			// The e2e environments serve a self-signed certificate.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // #nosec G402
		},
	}
	req, err := http.NewRequest(http.MethodPost, triggerURL, strings.NewReader(""))
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func newAutoOpsClient(t *testing.T) autoopsclient.Client {
	t.Helper()
	creds, err := rpcclient.NewPerRPCCredentials(*orgOwnerDefaultAccessTokenPath)
	if err != nil {
		t.Fatal("Failed to create RPC credentials:", err)
	}
	client, err := autoopsclient.NewClient(
		fmt.Sprintf("%s:%d", *webGatewayAddr, *webGatewayPort),
		*webGatewayCert,
		rpcclient.WithPerRPCCredentials(creds),
		rpcclient.WithDialTimeout(30*time.Second),
		rpcclient.WithBlock(),
	)
	if err != nil {
		t.Fatal("Failed to create auto ops client:", err)
	}
	return client
}

// requireFailedPrecondition asserts that the request was rejected by the
// check that the message key names, and not by another precondition.
func requireFailedPrecondition(t *testing.T, err error, messageKey string) {
	t.Helper()
	require.Error(t, err)
	st := status.Convert(err)
	require.Equal(t, codes.FailedPrecondition, st.Code(), "unexpected error: %v", err)
	for _, detail := range st.Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok {
			require.Equal(t, messageKey, info.Metadata["messageKey"], "unexpected error: %v", err)
			return
		}
	}
	t.Fatalf("the error has no error info: %v", err)
}
