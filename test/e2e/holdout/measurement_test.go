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

package holdout

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/anypb"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	btclient "github.com/bucketeer-io/bucketeer/v2/pkg/batch/client"
	ecclient "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	btproto "github.com/bucketeer-io/bucketeer/v2/proto/batch"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	ecproto "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	gatewayproto "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

// The measurement tests register SDK events on the gateway and read what the
// subscriber wrote for them through the event counter API of the web
// gateway, so they do not depend on which data warehouse is behind it.
//
// Nothing between the two is synchronous, and an event that arrives before
// one of these has caught up with a change of a group or an experiment is
// dropped, not kept for later:
//   - the experiments and the measured groups in Redis, which the subscriber
//     refreshes on the domain event of the change. The tests also run the
//     ExperimentCacher and HoldoutGroupCacher jobs themselves, so neither the
//     event nor the cron schedule of the jobs is waited for.
//   - the targets the gateway routes events by, which each gateway pod keeps
//     in memory for one minute unless the domain event evicts them first.
//   - the subscription of the data warehouse persisters, where they
//     subscribe only while an experiment runs and look for one every few
//     seconds.
//
// The tests therefore register the same events, with the same event IDs,
// every eventResendInterval until the rows are counted (registerUntil). A
// row has an ID made from the ID of its event, so an event that is written
// twice is counted once in every data warehouse.
const (
	// measurementTimeout bounds one registerUntil: the minute the gateway
	// can keep stale targets, and two more for the persisters to subscribe,
	// flush and write.
	measurementTimeout = 3 * time.Minute
	// measurementPollInterval is the time between two reads of the counts.
	measurementPollInterval = 2 * time.Second
	// eventResendInterval is the time between two registrations of the same
	// events.
	eventResendInterval = 10 * time.Second
	// experimentResultTimeout bounds the wait for a calculated result. The
	// test starts the ExperimentCalculator job itself; one run calculates
	// every experiment of every environment, so the bound follows the one
	// of test/e2e/eventcounter.
	experimentResultTimeout = 5 * time.Minute
	// experimentResultPollInterval is the time between two reads of the
	// result. The job is started again before each read, unless it runs.
	experimentResultPollInterval = 10 * time.Second
	// holdoutQuietWindow is how long a test waits before it reads a count
	// that must have stayed at zero, after the events that could have raised
	// it were registered and an event registered with them was counted.
	holdoutQuietWindow = 15 * time.Second
)

// A group with goals is measured: the evaluation events on its target flags
// give its internal experiment the held-out user and the user of the
// comparison range, the goal events of those users are linked to it, and a
// goal event that is sent after the stop for a time before it still is.
//
// One target flag has an experiment of its own, which is given the users who
// were served normally and never the held-out users. It runs until the end
// of the test, so the persisters stay subscribed after the group stopped.
// The other target flag has no experiment: the evaluation events on it are
// for the group alone, and the users who evaluate only that flag are
// counted like the others.
//
// Waits: the flag on the gateway and the group serving
// (cachePropagationTimeout each), three registerUntil (measurementTimeout
// each) and one calculated result (experimentResultTimeout). Worst case
// 19 minutes; about a minute when every part follows its change in seconds.
func TestMeasurementOfGroupWithGoals(t *testing.T) {
	lockServing(t)
	client := newFeatureClient(t)
	experimentClient := newExperimentClient(t)
	counterClient := newEventCounterClient(t)
	goal := createGoal(t, experimentClient)
	tag := newTag(t)
	flag := createEnabledFeature(t, client, tag)
	onVariation, holdoutVariation := variationID(flag, "A"), variationID(flag, "C")
	plainFlag := createEnabledFeature(t, client, tag)
	refreshFeatureCache(t, tag, flag.Id, plainFlag.Id)

	// A fifth of the users is held out and another fifth is compared with
	// them, which leaves users the group does not measure.
	spec := servingHashSpec()
	spec.percentage = 20
	req := spec.request(t)
	req.GoalIds = []string{goal}
	group := createHoldoutGroup(t, client, req)
	addHoldoutFeatures(t, client, group.Id, target(flag, "C"), target(plainFlag, "C"))
	running := startHoldoutGroup(t, client, group.Id)
	require.NotEmpty(t, running.ExperimentId)
	internal := getExperiment(t, experimentClient, running.ExperimentId)
	// The experiment of the flag starts after the group, so the group held
	// its members out of the flag for the whole of the experiment.
	flagExperiment := startFlagExperiment(t, experimentClient, flag, goal)
	refreshExperimentCaches(t)

	// The users evaluate the flags on the gateway, and the evaluation
	// events are the ones an SDK sends for what the gateway answered. Two
	// held-out users, two users of the comparison range and the user of
	// neither range use the flag that has an experiment. One more held-out
	// user and one more user of the comparison range use only the flag
	// that has none.
	heldOut, compared, unmeasured := pickRangeUsers(t, running, 3, 3, 1)
	plainHeldOut, plainCompared := heldOut[2], compared[2]
	heldOut, compared = heldOut[:2], compared[:2]
	var served []servedEvaluation
	for _, userID := range heldOut {
		served = append(served, heldOutEvaluation(t, tag, flag.Id, userID, holdoutVariation, group.Id))
	}
	for _, userID := range append(append([]string{}, compared...), unmeasured...) {
		served = append(served, normalEvaluation(t, tag, flag.Id, userID, onVariation))
	}
	requireServedVersion(t, flagExperiment, served)
	served = append(served,
		heldOutEvaluation(t, tag, plainFlag.Id, plainHeldOut, variationID(plainFlag, "C"), group.Id),
		normalEvaluation(t, tag, plainFlag.Id, plainCompared, variationID(plainFlag, "A")),
	)
	evaluatedAt := max(time.Now().Unix(), flagExperiment.StartAt)
	evaluations := newEvaluationEvents(t, served, tag, evaluatedAt)

	// Each held-out user and each user of the comparison range has one row
	// under the ID of the group, whichever flag the user evaluated. The
	// user outside both ranges has none there, and is counted for the
	// experiment of the flag like the users of the comparison range. The
	// rows of the experiment of the flag show that the events of the
	// held-out users were processed with them.
	measured := map[string]variationCount{
		holdoutdomain.InHoldoutVariationID:    oneRowEach(3),
		holdoutdomain.NotInHoldoutVariationID: oneRowEach(3),
	}
	registerUntil(t, "the evaluation rows", evaluations,
		evaluationCountsAre(counterClient, experimentRows(internal), measured),
		evaluationCountsAre(counterClient, experimentRows(flagExperiment), map[string]variationCount{
			onVariation: oneRowEach(3),
		}),
	)

	// One held-out user and one user of the comparison range reach the
	// goal, and so does the user outside both ranges.
	goalAt := max(time.Now().Unix(), evaluatedAt)
	goals := []*eventproto.Event{
		newGoalEvent(t, goal, heldOut[0], tag, goalAt),
		newGoalEvent(t, goal, compared[0], tag, goalAt),
		newGoalEvent(t, goal, unmeasured[0], tag, goalAt),
	}
	registerUntil(t, "the goal rows", goals,
		goalCountsAre(counterClient, experimentRows(internal), goal, map[string]variationCount{
			holdoutdomain.InHoldoutVariationID:    oneRowEach(1),
			holdoutdomain.NotInHoldoutVariationID: oneRowEach(1),
		}),
		goalCountsAre(counterClient, experimentRows(flagExperiment), goal, map[string]variationCount{
			onVariation: oneRowEach(2),
		}),
	)
	waitForExperimentResult(t, counterClient, internal.Id, goal, map[string]resultCount{
		holdoutdomain.InHoldoutVariationID:    {evaluation: oneRowEach(3), goal: oneRowEach(1)},
		holdoutdomain.NotInHoldoutVariationID: {evaluation: oneRowEach(3), goal: oneRowEach(1)},
	})

	// The other two users reach the goal one second before the stop, and
	// their SDKs send the goal events after it. The stop is later than the
	// goal events above, so that second is not before the evaluations.
	waitUntilUnix(t, goalAt)
	stopped := stopHoldoutGroup(t, client, group.Id)
	internal = getExperiment(t, experimentClient, running.ExperimentId)
	require.Equal(t, experimentproto.Experiment_STOPPED, internal.Status)
	require.Equal(t, stopped.StoppedAt, internal.StopAt)
	// The persisters read the experiments from Redis. The caches are
	// written again before the events are sent, so the events are linked
	// to the stopped experiment and not to what was cached while it ran.
	refreshExperimentCaches(t)
	lateGoalAt := stopped.StoppedAt - 1
	require.GreaterOrEqual(t, lateGoalAt, evaluatedAt, "a goal event older than the evaluation of its user has no row to link to")
	lateGoals := []*eventproto.Event{
		newGoalEvent(t, goal, heldOut[1], tag, lateGoalAt),
		newGoalEvent(t, goal, compared[1], tag, lateGoalAt),
	}
	registerUntil(t, "the goal rows of the events sent after the stop", lateGoals,
		goalCountsAre(counterClient, experimentRows(internal), goal, map[string]variationCount{
			holdoutdomain.InHoldoutVariationID:    oneRowEach(2),
			holdoutdomain.NotInHoldoutVariationID: oneRowEach(2),
		}),
		goalCountsAre(counterClient, experimentRows(flagExperiment), goal, map[string]variationCount{
			onVariation: oneRowEach(3),
		}),
	)

	// The experiment of the flag never counted a held-out user: neither the
	// evaluation with the HOLDOUT reason nor the goal event.
	flagEvaluations := requireEvaluationCounts(t, counterClient, experimentRows(flagExperiment))
	assert.Zero(t, flagEvaluations[holdoutVariation], "evaluation rows of the holdout variation")
	assert.Equal(t, oneRowEach(3), flagEvaluations[onVariation])
	flagGoals := requireGoalCounts(t, counterClient, experimentRows(flagExperiment), goal)
	assert.Zero(t, flagGoals[holdoutVariation], "goal rows of the holdout variation")
	assert.Equal(t, oneRowEach(3), flagGoals[onVariation])
	// The group still has one evaluation row for each user it measures.
	assert.Equal(t, measured, requireEvaluationCounts(t, counterClient, experimentRows(internal)))
}

// A group without goals is not measured: it has no internal experiment, and
// the evaluation events on its target flag give no row under the ID of the
// group, for the held-out user or for the user who is served normally.
//
// The target flag has an experiment of its own, so that the events are
// processed by the persisters at all. Its count of the user who was served
// normally shows that they were, and it does not count the held-out user.
// What is not counted is read again after holdoutQuietWindow, because an
// event that is not written has nothing to wait for.
//
// Waits: the flag on the gateway and the group serving
// (cachePropagationTimeout each), one registerUntil (measurementTimeout),
// the registration the gateway accepts in full (timeout) and
// holdoutQuietWindow. Worst case just over 9 minutes; under a minute when
// every part follows its change in seconds.
func TestMeasurementOfGroupWithoutGoals(t *testing.T) {
	lockServing(t)
	client := newFeatureClient(t)
	experimentClient := newExperimentClient(t)
	counterClient := newEventCounterClient(t)
	goal := createGoal(t, experimentClient)
	tag := newTag(t)
	flag := createEnabledFeature(t, client, tag)
	onVariation, holdoutVariation := variationID(flag, "A"), variationID(flag, "C")
	refreshFeatureCache(t, tag, flag.Id)

	// Half of the users are held out, so every other user is in the
	// comparison range and would be counted if the group had goals.
	group := createHoldoutGroup(t, client, servingHashSpec().request(t))
	addHoldoutFeatures(t, client, group.Id, target(flag, "C"))
	running := startHoldoutGroup(t, client, group.Id)
	assert.Empty(t, running.ExperimentId)
	assert.Empty(t, listInternalExperiments(t, experimentClient, group.Id))
	flagExperiment := startFlagExperiment(t, experimentClient, flag, goal)
	refreshExperimentCaches(t)

	heldOut, compared, _ := pickRangeUsers(t, running, 1, 1, 0)
	served := []servedEvaluation{
		heldOutEvaluation(t, tag, flag.Id, heldOut[0], holdoutVariation, group.Id),
		normalEvaluation(t, tag, flag.Id, compared[0], onVariation),
	}
	requireServedVersion(t, flagExperiment, served)
	evaluatedAt := max(time.Now().Unix(), flagExperiment.StartAt)
	evaluations := newEvaluationEvents(t, served, tag, evaluatedAt)
	registerUntil(t, "the evaluation row of the experiment of the flag", evaluations,
		evaluationCountsAre(counterClient, experimentRows(flagExperiment), map[string]variationCount{
			onVariation: oneRowEach(1),
		}),
	)

	// The events are registered once more, so that both are processed after
	// the experiment of the flag is known to be listed. The gateway has to
	// accept both: what is read below is only worth something for an event
	// that was sent.
	registerAllEvents(t, evaluations)
	time.Sleep(holdoutQuietWindow)
	assert.Empty(t, getHoldoutGroup(t, client, group.Id).ExperimentId)
	assert.Empty(t, listInternalExperiments(t, experimentClient, group.Id))
	derived := requireEvaluationCounts(t, counterClient, holdoutGroupRows(running))
	assert.Zero(t, derived[holdoutdomain.InHoldoutVariationID], "rows derived for the held-out user")
	assert.Zero(t, derived[holdoutdomain.NotInHoldoutVariationID], "rows derived for the user served normally")
	flagEvaluations := requireEvaluationCounts(t, counterClient, experimentRows(flagExperiment))
	assert.Zero(t, flagEvaluations[holdoutVariation], "evaluation rows of the holdout variation")
	assert.Equal(t, oneRowEach(1), flagEvaluations[onVariation])
}

// ---- users ----

// pickRangeUsers returns users of the three ranges of a HASH group: held
// out, in the comparison range, and in neither. It uses the shared
// evaluation library against the seed and the range the server assigned.
func pickRangeUsers(
	t *testing.T,
	g *featureproto.HoldoutGroup,
	heldOut, compared, unmeasured int,
) (heldOutIDs, comparedIDs, unmeasuredIDs []string) {
	t.Helper()
	require.Equal(t, featureproto.HoldoutGroup_HASH, g.AssignmentType)
	require.NotEmpty(t, g.SamplingSeed)
	for i := 0; i < 2000; i++ {
		if len(heldOutIDs) == heldOut && len(comparedIDs) == compared && len(unmeasuredIDs) == unmeasured {
			break
		}
		id := newUserID(t)
		switch {
		case evaluation.IsHeldOut(g, &userproto.User{Id: id}, nil):
			if len(heldOutIDs) < heldOut {
				heldOutIDs = append(heldOutIDs, id)
			}
		case evaluation.IsInHoldoutComparisonRange(g, id):
			if len(comparedIDs) < compared {
				comparedIDs = append(comparedIDs, id)
			}
		default:
			if len(unmeasuredIDs) < unmeasured {
				unmeasuredIDs = append(unmeasuredIDs, id)
			}
		}
	}
	require.Len(t, heldOutIDs, heldOut, "held-out users")
	require.Len(t, comparedIDs, compared, "users of the comparison range")
	require.Len(t, unmeasuredIDs, unmeasured, "users of neither range")
	return heldOutIDs, comparedIDs, unmeasuredIDs
}

// ---- experiments ----

// startFlagExperiment creates an experiment on the flag with the goal and
// starts it, which sets its start_at to the time of the start. The
// experiment is stopped when the test ends.
//
// start_at is kept in the future so the ExperimentStatusUpdater cron cannot
// start the experiment between CreateExperiment and the manual start, which
// would make the second call fail with an invalid status.
func startFlagExperiment(
	t *testing.T,
	client experimentclient.Client,
	flag *featureproto.Feature,
	goalID string,
) *experimentproto.Experiment {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	now := time.Now()
	stopAt := now.Add(2 * servingWindow)
	startAt := now.Add(servingWindow)
	require.True(t, startAt.After(now), "stopAt is too close: %v", stopAt)
	created, err := client.CreateExperiment(ctx, &experimentproto.CreateExperimentRequest{
		EnvironmentId:   holdoutEnv.id,
		FeatureId:       flag.Id,
		Name:            prefixed("experiment", newUUID(t)),
		Description:     "e2e-test-holdout-experiment",
		GoalIds:         []string{goalID},
		StartAt:         startAt.Unix(),
		StopAt:          stopAt.Unix(),
		BaseVariationId: variationID(flag, "A"),
	})
	require.NoError(t, err)
	id := created.Experiment.Id
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		_, err := client.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
			Id:            id,
			EnvironmentId: holdoutEnv.id,
			Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
				Status: experimentproto.Experiment_FORCE_STOPPED,
			},
		})
		if err != nil {
			t.Logf("cleanup: stop experiment %s: %v", id, err)
		}
	})
	_, err = client.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            id,
		EnvironmentId: holdoutEnv.id,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	})
	require.NoError(t, err)
	experiment := getExperiment(t, client, id)
	require.Equal(t, experimentproto.Experiment_RUNNING, experiment.Status)
	return experiment
}

// refreshExperimentCaches writes the measured groups and the experiments of
// every environment to Redis, where the gateway and the persisters read
// them. The measured groups come first: a reader that finds an internal
// experiment looks for its group.
func refreshExperimentCaches(t *testing.T) {
	t.Helper()
	runBatchJob(t, btproto.BatchJob_HoldoutGroupCacher)
	runBatchJob(t, btproto.BatchJob_ExperimentCacher)
}

// ---- events ----

// servedEvaluation is the evaluation of a flag the gateway gave a user.
type servedEvaluation struct {
	userID     string
	evaluation *featureproto.Evaluation
}

// heldOutEvaluation waits until the gateway serves the user the holdout
// variation of the flag, with the HOLDOUT reason of the group.
func heldOutEvaluation(t *testing.T, tag, featureID, userID, holdoutVariationID, groupID string) servedEvaluation {
	t.Helper()
	resp := waitForHoldoutServing(t, tag, userID, featureID, holdoutVariationID)
	requireHoldoutEvaluation(t, resp.Evaluations.Evaluations, featureID, holdoutVariationID, groupID)
	return servedEvaluation{userID: userID, evaluation: findEvaluation(resp.Evaluations.Evaluations, featureID)}
}

// normalEvaluation returns the evaluation of a user the group does not hold
// out: the default variation of the flag.
func normalEvaluation(t *testing.T, tag, featureID, userID, variationID string) servedEvaluation {
	t.Helper()
	resp := grpcGetEvaluations(t, tag, userID)
	requireNormalEvaluation(t, resp.Evaluations.Evaluations, featureID, variationID, featureproto.Reason_DEFAULT)
	return servedEvaluation{userID: userID, evaluation: findEvaluation(resp.Evaluations.Evaluations, featureID)}
}

// requireServedVersion checks that the evaluations are of the flag of the
// experiment, in the flag version the experiment is for: an evaluation
// event of another version is not counted for it.
func requireServedVersion(t *testing.T, flagExperiment *experimentproto.Experiment, served []servedEvaluation) {
	t.Helper()
	for _, s := range served {
		require.Equal(t, flagExperiment.FeatureId, s.evaluation.FeatureId, "flag served to %s", s.userID)
		require.Equal(t, flagExperiment.FeatureVersion, s.evaluation.FeatureVersion, "flag version served to %s", s.userID)
	}
}

// newEvaluationEvents returns the evaluation events an SDK sends for the
// evaluations it got from the gateway: each repeats the flag version, the
// variation and the reason of its evaluation.
func newEvaluationEvents(
	t *testing.T,
	served []servedEvaluation,
	tag string,
	timestamp int64,
) []*eventproto.Event {
	t.Helper()
	events := make([]*eventproto.Event, 0, len(served))
	for _, s := range served {
		event, err := anypb.New(&eventproto.EvaluationEvent{
			Timestamp:      timestamp,
			FeatureId:      s.evaluation.FeatureId,
			FeatureVersion: s.evaluation.FeatureVersion,
			UserId:         s.userID,
			VariationId:    s.evaluation.VariationId,
			User:           &userproto.User{Id: s.userID},
			Reason:         s.evaluation.Reason,
			Tag:            tag,
		})
		require.NoError(t, err)
		events = append(events, &eventproto.Event{Id: newUUID(t), Event: event})
	}
	return events
}

func newGoalEvent(t *testing.T, goalID, userID, tag string, timestamp int64) *eventproto.Event {
	t.Helper()
	event, err := anypb.New(&eventproto.GoalEvent{
		Timestamp: timestamp,
		GoalId:    goalID,
		UserId:    userID,
		Value:     1,
		User:      &userproto.User{Id: userID},
		Tag:       tag,
	})
	require.NoError(t, err)
	return &eventproto.Event{Id: newUUID(t), Event: event}
}

// registerEvents registers the events with the client SDK key of the holdout
// environment and reports whether the gateway accepted every one of them. An
// event the gateway rejects for good fails the test. An error of the call,
// or an event the gateway asks to send again, is logged: the callers
// register the events again.
func registerEvents(t *testing.T, events []*eventproto.Event) bool {
	t.Helper()
	c := newOneShotGatewayClient(t, holdoutEnv.clientKeyPath)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := c.RegisterEvents(ctx, &gatewayproto.RegisterEventsRequest{Events: events})
	if err != nil {
		t.Logf("RegisterEvents: %v", err)
		return false
	}
	for id, e := range resp.Errors {
		require.True(t, e.Retriable, "event %s was rejected: %s", id, e.Message)
		t.Logf("RegisterEvents: event %s is to be sent again: %s", id, e.Message)
	}
	return len(resp.Errors) == 0
}

// registerAllEvents registers the events until the gateway accepts every
// one of them in the same call. It fails the test after timeout.
func registerAllEvents(t *testing.T, events []*eventproto.Event) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !registerEvents(t, events) {
		require.False(t, time.Now().After(deadline), "the gateway did not accept the events in %v", timeout)
		time.Sleep(pollInterval)
	}
}

// countCheck reads counts and reports whether they are the expected ones,
// with a description of what it read.
type countCheck func() (ok bool, read string)

// registerUntil registers the events, and registers them again every
// eventResendInterval, until every check passes. It fails the test after
// measurementTimeout.
func registerUntil(t *testing.T, what string, events []*eventproto.Event, checks ...countCheck) {
	t.Helper()
	deadline := time.Now().Add(measurementTimeout)
	var registeredAt time.Time
	for {
		if time.Since(registeredAt) >= eventResendInterval {
			registerEvents(t, events)
			registeredAt = time.Now()
		}
		passed := true
		reads := make([]string, 0, len(checks))
		for _, check := range checks {
			ok, read := check()
			passed = passed && ok
			reads = append(reads, read)
		}
		if passed {
			return
		}
		if time.Now().After(deadline) {
			require.FailNow(t, fmt.Sprintf("%s are not counted after %v", what, measurementTimeout), "%v", reads)
		}
		time.Sleep(measurementPollInterval)
	}
}

// ---- counts ----

// rowScope names rows of the data warehouse: the ones written for a feature
// ID and version, of the given variations, in a time range. The experiments
// of a flag version, and the internal experiments of a holdout group, are
// counted from such rows.
type rowScope struct {
	featureID      string
	featureVersion int32
	variationIDs   []string
	startAt, endAt int64
}

func (s rowScope) String() string {
	return fmt.Sprintf("%s:%d", s.featureID, s.featureVersion)
}

// experimentRows are the rows the calculator reads for the experiment: its
// feature ID and version, inside its window.
func experimentRows(e *experimentproto.Experiment) rowScope {
	return rowScope{
		featureID:      e.FeatureId,
		featureVersion: e.FeatureVersion,
		variationIDs:   variationIDs(e),
		startAt:        e.StartAt,
		endAt:          e.StopAt,
	}
}

// holdoutGroupRows are the rows an internal experiment of the group would
// read from the start of the group on, whether the group has one or not.
func holdoutGroupRows(g *featureproto.HoldoutGroup) rowScope {
	return rowScope{
		featureID:      g.Id,
		featureVersion: holdoutdomain.InternalExperimentFeatureVersion,
		variationIDs:   []string{holdoutdomain.InHoldoutVariationID, holdoutdomain.NotInHoldoutVariationID},
		startAt:        g.StartAt,
		endAt:          g.StopAt,
	}
}

func newEventCounterClient(t *testing.T) ecclient.Client {
	t.Helper()
	opts, err := dialOptions(*orgOwnerDefaultAccessTokenPath)
	require.NoError(t, err)
	c, err := ecclient.NewClient(webGatewayTarget(), *webGatewayCert, opts...)
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

// variationCount is what is counted from the rows of one variation: the
// users who have a row, and the rows. A row that is appended twice with the
// same ID is one row.
type variationCount struct {
	users, events int64
}

// oneRowEach is the count of n users with one row each. A user of these
// tests has one evaluation event and at most one goal event, so a second
// row for a user shows in the events and not in the users.
func oneRowEach(n int64) variationCount {
	return variationCount{users: n, events: n}
}

// evaluationCounts returns the count of the evaluation rows in the scope,
// by variation.
func evaluationCounts(client ecclient.Client, scope rowScope) (map[string]variationCount, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := client.GetExperimentEvaluationCount(ctx, &ecproto.GetExperimentEvaluationCountRequest{
		EnvironmentId:  holdoutEnv.id,
		StartAt:        scope.startAt,
		EndAt:          scope.endAt,
		FeatureId:      scope.featureID,
		FeatureVersion: scope.featureVersion,
		VariationIds:   scope.variationIDs,
	})
	if err != nil {
		return nil, err
	}
	return variationCounts(resp.VariationCounts), nil
}

// goalCounts returns the count of the rows of the goal in the scope, by
// variation.
func goalCounts(client ecclient.Client, scope rowScope, goalID string) (map[string]variationCount, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := client.GetExperimentGoalCount(ctx, &ecproto.GetExperimentGoalCountRequest{
		EnvironmentId:  holdoutEnv.id,
		StartAt:        scope.startAt,
		EndAt:          scope.endAt,
		GoalId:         goalID,
		FeatureId:      scope.featureID,
		FeatureVersion: scope.featureVersion,
		VariationIds:   scope.variationIDs,
	})
	if err != nil {
		return nil, err
	}
	return variationCounts(resp.VariationCounts), nil
}

// variationCounts returns the count of every variation that has rows.
func variationCounts(counts []*ecproto.VariationCount) map[string]variationCount {
	byVariation := make(map[string]variationCount, len(counts))
	for _, c := range counts {
		count := toVariationCount(c)
		if count != (variationCount{}) {
			byVariation[c.VariationId] = count
		}
	}
	return byVariation
}

func toVariationCount(c *ecproto.VariationCount) variationCount {
	return variationCount{users: c.GetUserCount(), events: c.GetEventCount()}
}

// evaluationCountsAre checks that the variations of the scope that have
// evaluation rows are exactly the ones of want, with those counts.
func evaluationCountsAre(client ecclient.Client, scope rowScope, want map[string]variationCount) countCheck {
	return func() (bool, string) {
		got, err := evaluationCounts(client, scope)
		if err != nil {
			return false, fmt.Sprintf("evaluation rows of %s: %v", scope, err)
		}
		return reflect.DeepEqual(want, got),
			fmt.Sprintf("evaluation rows of %s: got %+v, want %+v", scope, got, want)
	}
}

// goalCountsAre is evaluationCountsAre for the rows of the goal.
func goalCountsAre(
	client ecclient.Client,
	scope rowScope,
	goalID string,
	want map[string]variationCount,
) countCheck {
	return func() (bool, string) {
		got, err := goalCounts(client, scope, goalID)
		if err != nil {
			return false, fmt.Sprintf("goal rows of %s: %v", scope, err)
		}
		return reflect.DeepEqual(want, got),
			fmt.Sprintf("goal rows of %s: got %+v, want %+v", scope, got, want)
	}
}

func requireEvaluationCounts(t *testing.T, client ecclient.Client, scope rowScope) map[string]variationCount {
	t.Helper()
	counts, err := evaluationCounts(client, scope)
	require.NoError(t, err, "evaluation rows of %s", scope)
	return counts
}

func requireGoalCounts(
	t *testing.T,
	client ecclient.Client,
	scope rowScope,
	goalID string,
) map[string]variationCount {
	t.Helper()
	counts, err := goalCounts(client, scope, goalID)
	require.NoError(t, err, "goal rows of %s", scope)
	return counts
}

// ---- calculated results ----

// resultCount is what a calculated result has for one variation: the count
// of its evaluation rows and the count of its rows of the goal.
type resultCount struct {
	evaluation, goal variationCount
}

// waitForExperimentResult waits until the calculated result of the
// experiment has, for the goal, exactly the counts of want in every
// variation. It starts the ExperimentCalculator job before each read: the
// job answers at once and calculates in the background, and refuses a start
// while a calculation runs, which is as good as a start.
func waitForExperimentResult(
	t *testing.T,
	client ecclient.Client,
	experimentID, goalID string,
	want map[string]resultCount,
) {
	t.Helper()
	batchClient := newBatchClient(t)
	deadline := time.Now().Add(experimentResultTimeout)
	for {
		startExperimentCalculator(t, batchClient)
		time.Sleep(experimentResultPollInterval)
		got, err := experimentResultCounts(client, experimentID, goalID)
		if err == nil && reflect.DeepEqual(want, got) {
			return
		}
		if time.Now().After(deadline) {
			require.NoError(t, err, "result of experiment %s", experimentID)
			require.Equal(t, want, got,
				"result of experiment %s after %v", experimentID, experimentResultTimeout)
		}
	}
}

func startExperimentCalculator(t *testing.T, client btclient.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, err := client.ExecuteBatchJob(ctx, &btproto.BatchJobRequest{Job: btproto.BatchJob_ExperimentCalculator})
	if err != nil && status.Code(err) != codes.ResourceExhausted {
		t.Logf("ExecuteBatchJob %s: %v", btproto.BatchJob_ExperimentCalculator, err)
	}
}

// experimentResultCounts reads the calculated result of the experiment and
// returns the counts of each variation for the goal. A result that is not
// calculated yet is an error.
func experimentResultCounts(
	client ecclient.Client,
	experimentID, goalID string,
) (map[string]resultCount, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := client.GetExperimentResult(ctx, &ecproto.GetExperimentResultRequest{
		ExperimentId:  experimentID,
		EnvironmentId: holdoutEnv.id,
	})
	if err != nil {
		return nil, err
	}
	for _, goalResult := range resp.ExperimentResult.GetGoalResults() {
		if goalResult.GoalId != goalID {
			continue
		}
		counts := make(map[string]resultCount, len(goalResult.VariationResults))
		for _, v := range goalResult.VariationResults {
			counts[v.VariationId] = resultCount{
				evaluation: toVariationCount(v.GetEvaluationCount()),
				goal:       toVariationCount(v.GetExperimentCount()),
			}
		}
		return counts, nil
	}
	return nil, fmt.Errorf("the result of experiment %s has no goal %s", experimentID, goalID)
}
