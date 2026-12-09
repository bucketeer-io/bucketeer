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
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	gatewayclient "github.com/bucketeer-io/bucketeer/v2/pkg/api/client"
	ecclient "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	rpcclient "github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	btproto "github.com/bucketeer-io/bucketeer/v2/proto/batch"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	ecproto "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	gatewayproto "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
	"github.com/bucketeer-io/bucketeer/v2/test/e2e/util"
)

// The enrollment tests create an experiment that is bound to one strategy of
// its flag, register the events SDKs send for users the flag served in every
// way it can, and read what was counted through the event counter API of the
// web gateway, so they do not depend on which data warehouse is behind it.
//
// Nothing between the registration and the count is synchronous: the
// experiments in Redis, the targets each gateway pod keeps in memory for a
// minute, and the data warehouse persisters, which subscribe only while an
// experiment runs. An event that arrives before one of them has caught up is
// dropped. The tests therefore register the same events, with the same event
// IDs, every enrollmentResendInterval until the rows are counted. A row has
// an ID made from the ID of its event, so an event that is written twice is
// counted once.
const (
	// enrollmentMeasurementTimeout bounds the wait for one set of counts.
	enrollmentMeasurementTimeout = 3 * time.Minute
	// enrollmentPollInterval is the time between two reads of the counts.
	enrollmentPollInterval = 2 * time.Second
	// enrollmentResendInterval is the time between two registrations of the
	// same events.
	enrollmentResendInterval = 10 * time.Second
	// enrollmentQuietWindow is how long a test waits before it reads again a
	// count that must not have grown, after the events that could have
	// raised it were registered and the events registered with them were
	// counted.
	enrollmentQuietWindow = 15 * time.Second

	// The rule of the flag matches the users who have this attribute.
	enrollmentRuleAttribute = "plan"
	enrollmentRuleValue     = "beta"
	// Half of the users a rollout of the flag matches are in its audience.
	enrollmentAudiencePercentage = 50
	// usersPerArm is how many users of each kind a test sends.
	usersPerArm = 2
)

// An experiment bound to a rule counts the users the rule enrolled: the users
// the rule matched who are in its audience. It does not count the users of
// the rule who are outside the audience, the users the default strategy
// served, a targeted user or a user who got the off variation, and it links
// no goal event of theirs.
func TestExperimentBoundToRule(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	experiment := s.startExperiment(t, &experimentproto.EnrollmentTarget{RuleId: s.ruleID})
	require.NotNil(t, experiment.Enrollment)
	assert.Equal(t, s.ruleID, experiment.Enrollment.RuleId)
	s.requireCounts(t, experiment, func(u enrollmentUser) bool {
		return u.kind == servedByRule && u.inAudience
	})
}

// An experiment bound to the default strategy counts the users the default
// strategy enrolled, and no user a rule or a target served.
func TestExperimentBoundToDefaultStrategy(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	experiment := s.startExperiment(t, &experimentproto.EnrollmentTarget{})
	require.NotNil(t, experiment.Enrollment)
	assert.Empty(t, experiment.Enrollment.RuleId)
	s.requireCounts(t, experiment, func(u enrollmentUser) bool {
		return u.kind == servedByDefaultStrategy && u.inAudience
	})
}

// An experiment created without a target has no enrollment, and counts every
// evaluation of the flag version: every user of the scenario, whatever
// served them, and their goal events.
func TestExperimentWithoutEnrollmentTarget(t *testing.T) {
	t.Parallel()
	s := newEnrollmentScenario(t)
	experiment := s.startExperiment(t, nil)
	require.Nil(t, experiment.Enrollment)
	s.requireCounts(t, experiment, func(enrollmentUser) bool { return true })
}

// A target is rejected when it names no rule of the flag, when its strategy
// serves one variation, as a fixed strategy or as a rollout that gives a
// weight to one variation only, and when the rollout gives the base variation
// no user. The experiment that is created has the variations its strategy
// serves. The period of an experiment is rejected when it overlaps the period
// of another experiment of the flag that is not finished and one of the two
// has an enrollment.
func TestCreateExperimentEnrollmentTargetRejections(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	experimentClient := newExperimentClient(t)
	// The experiments this test creates are stopped by cleanups that use the
	// client. Cleanups run last registered first, and after every deferred
	// call, so the client is closed by the first cleanup registered.
	t.Cleanup(experimentClient.Close)
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	goalIDs := createGoals(ctx, t, experimentClient, 1)

	// The flag has three variations, and its default strategy serves
	// variation A. One rule is a rollout that divides its users between
	// variations A and B and lists variation C with a weight of 0. Another
	// is a rollout that gives every user variation A. The last one serves
	// variation B.
	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	variationC := newUUID(t)
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
		VariationChanges: []*featureproto.VariationChange{
			{
				ChangeType: featureproto.ChangeType_CREATE,
				Variation: &featureproto.Variation{
					Id:          variationC,
					Value:       "C",
					Name:        "Variation C",
					Description: "Thing does C",
				},
			},
		},
	})
	feature := getFeature(ctx, t, featureID)
	require.Len(t, feature.Variations, 3)
	variationA, variationB := feature.Variations[0].Id, feature.Variations[1].Id
	require.Equal(t, variationC, feature.Variations[2].Id)
	newRollout := func(weightA, weightB int32) *featureproto.Strategy {
		return &featureproto.Strategy{
			Type: featureproto.Strategy_ROLLOUT,
			RolloutStrategy: &featureproto.RolloutStrategy{
				Variations: []*featureproto.RolloutStrategy_Variation{
					{Variation: variationA, Weight: weightA},
					{Variation: variationB, Weight: weightB},
					{Variation: variationC, Weight: 0},
				},
			},
		}
	}
	rolloutRule := newEnrollmentRule(t, "rollout", newRollout(50000, 50000))
	oneWeightRule := newEnrollmentRule(t, "one-weight", newRollout(100000, 0))
	fixedRule := newEnrollmentRule(t, "fixed", &featureproto.Strategy{
		Type:          featureproto.Strategy_FIXED,
		FixedStrategy: &featureproto.FixedStrategy{Variation: variationB},
	})
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
		RuleChanges: []*featureproto.RuleChange{
			{ChangeType: featureproto.ChangeType_CREATE, Rule: rolloutRule},
			{ChangeType: featureproto.ChangeType_CREATE, Rule: oneWeightRule},
			{ChangeType: featureproto.ChangeType_CREATE, Rule: fixedRule},
		},
	})
	feature = getFeature(ctx, t, featureID)
	variationIDs := func(e *experimentproto.Experiment) []string {
		ids := make([]string, 0, len(e.Variations))
		for _, v := range e.Variations {
			ids = append(ids, v.Id)
		}
		return ids
	}

	// The experiments wait for a period that has not started, so no job
	// starts them during the test.
	now := time.Now()
	startAt, stopAt := now.Add(time.Hour), now.Add(2*time.Hour)
	create := func(
		target *experimentproto.EnrollmentTarget,
		baseVariationID string,
		startAt, stopAt time.Time,
	) (*experimentproto.Experiment, error) {
		resp, err := experimentClient.CreateExperiment(ctx, &experimentproto.CreateExperimentRequest{
			EnvironmentId:    *environmentID,
			FeatureId:        featureID,
			GoalIds:          goalIDs,
			Name:             fmt.Sprintf("%s-enrollment-%s", prefixTestName, newUUID(t)),
			StartAt:          startAt.Unix(),
			StopAt:           stopAt.Unix(),
			BaseVariationId:  baseVariationID,
			EnrollmentTarget: target,
		})
		if err != nil {
			return nil, err
		}
		id := resp.Experiment.Id
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()
			stopExperiment(ctx, t, experimentClient, id)
		})
		return resp.Experiment, nil
	}

	rejections := []struct {
		desc            string
		target          *experimentproto.EnrollmentTarget
		baseVariationID string
		expected        codes.Code
	}{
		{
			desc:            "the rule is not a rule of the flag",
			target:          &experimentproto.EnrollmentTarget{RuleId: newUUID(t)},
			baseVariationID: variationA,
			expected:        codes.InvalidArgument,
		},
		{
			desc:            "the rule serves one variation",
			target:          &experimentproto.EnrollmentTarget{RuleId: fixedRule.Id},
			baseVariationID: variationB,
			expected:        codes.FailedPrecondition,
		},
		{
			desc:            "the default strategy serves one variation",
			target:          &experimentproto.EnrollmentTarget{},
			baseVariationID: variationA,
			expected:        codes.FailedPrecondition,
		},
		{
			desc:            "the rollout of the rule gives a weight to one variation",
			target:          &experimentproto.EnrollmentTarget{RuleId: oneWeightRule.Id},
			baseVariationID: variationA,
			expected:        codes.FailedPrecondition,
		},
		{
			desc:            "the base variation has a weight of 0 in the rollout",
			target:          &experimentproto.EnrollmentTarget{RuleId: rolloutRule.Id},
			baseVariationID: variationC,
			expected:        codes.InvalidArgument,
		},
	}
	for _, r := range rejections {
		_, err := create(r.target, r.baseVariationID, startAt, stopAt)
		assert.Equal(t, r.expected, status.Code(err), "%s: %v", r.desc, err)
	}

	// The experiment that is created keeps the rule, the sampling seed and
	// the rollout the flag has, and the API returns them.
	bound, err := create(&experimentproto.EnrollmentTarget{RuleId: rolloutRule.Id}, variationA, startAt, stopAt)
	require.NoError(t, err)
	expected := &experimentproto.Enrollment{
		RuleId:          rolloutRule.Id,
		SamplingSeed:    feature.SamplingSeed,
		RolloutStrategy: rolloutRule.Strategy.RolloutStrategy,
	}
	assert.True(t, proto.Equal(expected, bound.Enrollment), "created with %v", bound.Enrollment)
	got, err := experimentClient.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id:            bound.Id,
		EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	assert.True(t, proto.Equal(expected, got.Experiment.Enrollment), "read %v", got.Experiment.Enrollment)
	// Its variations are the ones the rollout gives a weight to. Variation C
	// gets no user from the rule, and is not an arm of the experiment.
	assert.Equal(t, []string{variationA, variationB}, variationIDs(bound))
	assert.Equal(t, []string{variationA, variationB}, variationIDs(got.Experiment))

	// No other experiment of the flag can have a period that overlaps the
	// period of the bound experiment, with a target or without one. Both
	// ends of a period are part of it.
	_, err = create(nil, variationA, startAt, stopAt)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "no target, the same period: %v", err)
	_, err = create(&experimentproto.EnrollmentTarget{RuleId: rolloutRule.Id}, variationA, startAt, stopAt)
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "a target, the same period: %v", err)
	_, err = create(nil, variationA, stopAt, stopAt.Add(time.Hour))
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "starts at the second the other stops: %v", err)
	later, err := create(nil, variationA, stopAt.Add(time.Hour), stopAt.Add(2*time.Hour))
	require.NoError(t, err, "a period after the period of the bound experiment")
	assert.Nil(t, later.Enrollment)
	// An experiment without a target has every variation of the flag.
	assert.Equal(t, []string{variationA, variationB, variationC}, variationIDs(later))

	// A change of period is checked like a new period. Another change of
	// the experiment is not.
	_, err = experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            later.Id,
		EnvironmentId: *environmentID,
		StartAt:       wrapperspb.Int64(stopAt.Unix()),
		StopAt:        wrapperspb.Int64(stopAt.Add(time.Hour).Unix()),
	})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "moved into the period of the bound experiment: %v", err)
	_, err = experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            later.Id,
		EnvironmentId: *environmentID,
		StartAt:       wrapperspb.Int64(stopAt.Add(2 * time.Hour).Unix()),
		StopAt:        wrapperspb.Int64(stopAt.Add(3 * time.Hour).Unix()),
	})
	assert.NoError(t, err, "moved to another period after the bound experiment")
	updated, err := experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            bound.Id,
		EnvironmentId: *environmentID,
		Description:   wrapperspb.String("a new description"),
	})
	require.NoError(t, err, "the description of the bound experiment")
	// An update leaves the enrollment as it was created.
	assert.True(t, proto.Equal(expected, updated.Experiment.Enrollment), "updated to %v", updated.Experiment.Enrollment)
}

// Two experiments without an enrollment can have the same period on one
// flag, as they could before an experiment could be bound.
func TestExperimentsWithoutEnrollmentTargetCanOverlap(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := newExperimentClient(t)
	defer c.Close()
	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	goalIDs := createGoals(ctx, t, c, 1)
	startAt := time.Now().Add(time.Hour)
	stopAt := startAt.Add(time.Hour)
	first := createExperimentWithMultiGoals(ctx, t, c, featureID, feature.Variations[0].Id, goalIDs, startAt, stopAt)
	second := createExperimentWithMultiGoals(ctx, t, c, featureID, feature.Variations[0].Id, goalIDs, startAt, stopAt)
	assert.Nil(t, first.Enrollment)
	assert.Nil(t, second.Enrollment)
	// The period of one can be moved inside the period of the other.
	_, err := c.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            second.Id,
		EnvironmentId: *environmentID,
		StartAt:       wrapperspb.Int64(startAt.Add(time.Minute).Unix()),
		StopAt:        wrapperspb.Int64(stopAt.Add(-time.Minute).Unix()),
	})
	assert.NoError(t, err)
	stopExperiment(ctx, t, c, first.Id)
	stopExperiment(ctx, t, c, second.Id)
}

// Two creations with a target, for the same flag and the same period, sent
// at the same moment, cannot both be stored. The period is checked while the
// row of the flag is locked, so the second sees the first.
func TestConcurrentCreateExperimentWithTheSameTargetAndPeriod(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	experimentClient := newExperimentClient(t)
	t.Cleanup(experimentClient.Close)
	featureClient := newFeatureClient(t)
	defer featureClient.Close()

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	variationA, variationB := feature.Variations[0].Id, feature.Variations[1].Id
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:            featureID,
		EnvironmentId: *environmentID,
		DefaultStrategy: &featureproto.Strategy{
			Type: featureproto.Strategy_ROLLOUT,
			RolloutStrategy: &featureproto.RolloutStrategy{
				Variations: []*featureproto.RolloutStrategy_Variation{
					{Variation: variationA, Weight: 50000},
					{Variation: variationB, Weight: 50000},
				},
			},
		},
	})
	goalIDs := createGoals(ctx, t, experimentClient, 1)
	startAt := time.Now().Add(time.Hour)
	stopAt := startAt.Add(time.Hour)

	const requests = 8
	type result struct {
		id  string
		err error
	}
	results := make([]result, requests)
	names := make([]string, requests)
	for i := range names {
		names[i] = fmt.Sprintf("%s-overlap-%d-%s", prefixTestName, i, newUUID(t))
	}
	var created []string
	// Cleanups run last registered first. This one is registered after the
	// close, so the experiments are stopped while the client is still open.
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), timeout)
		defer stopCancel()
		for _, id := range created {
			stopExperiment(stopCtx, t, experimentClient, id)
		}
	})

	var ready sync.WaitGroup
	ready.Add(requests)
	start := make(chan struct{})
	var done sync.WaitGroup
	done.Add(requests)
	for i := 0; i < requests; i++ {
		go func(i int) {
			defer done.Done()
			ready.Done()
			<-start
			resp, err := experimentClient.CreateExperiment(ctx, &experimentproto.CreateExperimentRequest{
				EnvironmentId:    *environmentID,
				FeatureId:        featureID,
				GoalIds:          goalIDs,
				Name:             names[i],
				StartAt:          startAt.Unix(),
				StopAt:           stopAt.Unix(),
				BaseVariationId:  variationA,
				EnrollmentTarget: &experimentproto.EnrollmentTarget{},
			})
			if err != nil {
				results[i].err = err
				return
			}
			results[i].id = resp.Experiment.Id
		}(i)
	}
	ready.Wait()
	close(start)
	done.Wait()

	var succeeded int
	for _, r := range results {
		if r.err != nil {
			assert.Equal(t, codes.FailedPrecondition, status.Code(r.err), "%v", r.err)
			assert.Contains(t, status.Convert(r.err).Message(), "overlaps")
			continue
		}
		succeeded++
		created = append(created, r.id)
	}
	assert.Equal(t, 1, succeeded, "creations that were stored: %d", succeeded)
}

// ---- scenario ----

// servedBy is what served a user of the scenario.
type servedBy int

const (
	servedByRule servedBy = iota
	servedByDefaultStrategy
	servedByTarget
	servedByOffVariation
)

func (s servedBy) String() string {
	switch s {
	case servedByRule:
		return "rule"
	case servedByDefaultStrategy:
		return "default strategy"
	case servedByTarget:
		return "target"
	default:
		return "off variation"
	}
}

// enrollmentUser is a user of the scenario, with the evaluation of the flag
// an SDK got for the user.
type enrollmentUser struct {
	user *userproto.User
	kind servedBy
	// inAudience tells whether a user a rollout served is in its audience.
	inAudience bool
	evaluation *featureproto.Evaluation
}

func (u enrollmentUser) String() string {
	return fmt.Sprintf("%s (%s, in audience: %t, variation %s)",
		u.user.Id, u.kind, u.inAudience, u.evaluation.VariationId)
}

// enrollmentScenario is a flag that serves users in every way a flag can,
// and users of each way.
//
// The flag has two variations. A rule, for the users with an attribute, and
// the default strategy are both rollouts that split their audience evenly
// between the two variations, with an audience of half of the users. The
// users outside the audience get variation A. One user is targeted with
// variation B, which is also the off variation.
type enrollmentScenario struct {
	feature                *featureproto.Feature
	ruleID                 string
	variationA, variationB string
	goalID                 string
	users                  []enrollmentUser

	experimentClient experimentclient.Client
	counterClient    ecclient.Client
}

func newEnrollmentScenario(t *testing.T) *enrollmentScenario {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	s := &enrollmentScenario{
		experimentClient: newExperimentClient(t),
		counterClient:    newEventCounterClient(t),
	}
	t.Cleanup(func() {
		s.experimentClient.Close()
		s.counterClient.Close()
	})
	featureClient := newFeatureClient(t)
	defer featureClient.Close()
	s.goalID = createGoal(ctx, t, s.experimentClient)

	featureID := createFeatureID(t)
	createFeature(ctx, t, featureID)
	feature := getFeature(ctx, t, featureID)
	s.variationA, s.variationB = feature.Variations[0].Id, feature.Variations[1].Id
	newRollout := func() *featureproto.Strategy {
		return &featureproto.Strategy{
			Type: featureproto.Strategy_ROLLOUT,
			RolloutStrategy: &featureproto.RolloutStrategy{
				Variations: []*featureproto.RolloutStrategy_Variation{
					{Variation: s.variationA, Weight: 50000},
					{Variation: s.variationB, Weight: 50000},
				},
				Audience: &featureproto.Audience{
					Percentage:       enrollmentAudiencePercentage,
					DefaultVariation: s.variationA,
				},
			},
		}
	}
	rule := newEnrollmentRule(t, enrollmentRuleValue, newRollout())
	s.ruleID = rule.Id
	targeted := newEnrollmentUserID(t)
	updateEnrollmentFeature(t, featureClient, &featureproto.UpdateFeatureRequest{
		Id:              featureID,
		EnvironmentId:   *environmentID,
		DefaultStrategy: newRollout(),
		RuleChanges: []*featureproto.RuleChange{
			{ChangeType: featureproto.ChangeType_CREATE, Rule: rule},
		},
		TargetChanges: []*featureproto.TargetChange{
			{
				ChangeType: featureproto.ChangeType_UPDATE,
				Target:     &featureproto.Target{Variation: s.variationB, Users: []string{targeted}},
			},
		},
	})
	s.feature = getFeature(ctx, t, featureID)
	require.True(t, s.feature.Enabled)
	require.Len(t, s.feature.Rules, 1)
	require.Equal(t, s.variationB, s.feature.OffVariation)

	s.pickUsers(t, targeted)
	return s
}

// pickUsers evaluates the flag for new users, with the evaluation library
// the gateway and the server SDKs evaluate with, until it has usersPerArm
// users of each kind: served each variation by the rule inside its audience,
// served by the rule outside its audience, and the same three for the
// default strategy. It adds the targeted user and a user who got the off
// variation.
func (s *enrollmentScenario) pickUsers(t *testing.T, targeted string) {
	t.Helper()
	type arm struct {
		kind        servedBy
		inAudience  bool
		variationID string
	}
	picked := make(map[arm]int)
	const arms = 6
	for i := 0; i < 5000 && len(s.users) < arms*usersPerArm; i++ {
		user := &userproto.User{Id: newEnrollmentUserID(t)}
		kind, reason, strategy := servedByDefaultStrategy, featureproto.Reason_DEFAULT, s.feature.DefaultStrategy
		if i%2 == 0 {
			user.Data = map[string]string{enrollmentRuleAttribute: enrollmentRuleValue}
			kind, reason, strategy = servedByRule, featureproto.Reason_RULE, s.feature.Rules[0].Strategy
		}
		e := s.evaluate(t, s.feature, user)
		require.Equal(t, reason, e.Reason.Type, "user %s", user.Id)
		if kind == servedByRule {
			require.Equal(t, s.ruleID, e.Reason.RuleId, "user %s", user.Id)
		}
		inAudience := evaluation.IsInAudience(
			strategy.RolloutStrategy, s.feature.Id, user.Id, s.feature.SamplingSeed,
		)
		if !inAudience {
			// A user outside the audience gets its default variation.
			require.Equal(t, s.variationA, e.VariationId, "user %s", user.Id)
		}
		a := arm{kind: kind, inAudience: inAudience, variationID: e.VariationId}
		if picked[a] == usersPerArm {
			continue
		}
		picked[a]++
		s.users = append(s.users, enrollmentUser{user: user, kind: kind, inAudience: inAudience, evaluation: e})
	}
	require.Len(t, s.users, arms*usersPerArm, "users of the rule and of the default strategy: %v", picked)

	target := &userproto.User{Id: targeted}
	e := s.evaluate(t, s.feature, target)
	require.Equal(t, featureproto.Reason_TARGET, e.Reason.Type)
	require.Equal(t, s.variationB, e.VariationId)
	s.users = append(s.users, enrollmentUser{user: target, kind: servedByTarget, evaluation: e})

	// The flag cannot be turned off while an experiment locks it. The
	// evaluation is the one an SDK gets for this flag version when the flag
	// is off.
	off := proto.Clone(s.feature).(*featureproto.Feature)
	off.Enabled = false
	offUser := &userproto.User{Id: newEnrollmentUserID(t)}
	e = s.evaluate(t, off, offUser)
	require.Equal(t, featureproto.Reason_OFF_VARIATION, e.Reason.Type)
	require.Equal(t, s.variationB, e.VariationId)
	s.users = append(s.users, enrollmentUser{user: offUser, kind: servedByOffVariation, evaluation: e})
}

func (s *enrollmentScenario) evaluate(
	t *testing.T,
	feature *featureproto.Feature,
	user *userproto.User,
) *featureproto.Evaluation {
	t.Helper()
	evaluations, err := evaluation.NewEvaluator().EvaluateFeatures(
		[]*featureproto.Feature{feature}, user, nil, nil, "",
	)
	require.NoError(t, err)
	require.Len(t, evaluations.Evaluations, 1)
	e := evaluations.Evaluations[0]
	require.Equal(t, feature.Id, e.FeatureId)
	require.Equal(t, feature.Version, e.FeatureVersion)
	require.NotNil(t, e.Reason)
	return e
}

// startExperiment creates an experiment on the flag of the scenario, with the
// target or without one, starts it, and writes the experiments to Redis,
// where the gateway and the persisters read them. The experiment is stopped
// when the test ends.
func (s *enrollmentScenario) startExperiment(
	t *testing.T,
	target *experimentproto.EnrollmentTarget,
) *experimentproto.Experiment {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	now := time.Now()
	created, err := s.experimentClient.CreateExperiment(ctx, &experimentproto.CreateExperimentRequest{
		EnvironmentId:    *environmentID,
		FeatureId:        s.feature.Id,
		GoalIds:          []string{s.goalID},
		Name:             fmt.Sprintf("%s-enrollment-%s", prefixTestName, newUUID(t)),
		StartAt:          now.Unix(),
		StopAt:           now.Add(time.Hour).Unix(),
		BaseVariationId:  s.variationA,
		EnrollmentTarget: target,
	})
	require.NoError(t, err)
	id := created.Experiment.Id
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		stopExperiment(ctx, t, s.experimentClient, id)
	})
	// The experiment is for the flag version the users were evaluated with.
	require.Equal(t, s.feature.Version, created.Experiment.FeatureVersion)
	if target != nil {
		strategy := s.feature.DefaultStrategy
		if target.RuleId != "" {
			strategy = s.feature.Rules[0].Strategy
		}
		require.True(t, proto.Equal(&experimentproto.Enrollment{
			RuleId:          target.RuleId,
			SamplingSeed:    s.feature.SamplingSeed,
			RolloutStrategy: strategy.RolloutStrategy,
		}, created.Experiment.Enrollment), "created with %v", created.Experiment.Enrollment)
	}
	// Starting the experiment sets its start_at to the time of the start.
	_, err = s.experimentClient.UpdateExperiment(ctx, &experimentproto.UpdateExperimentRequest{
		Id:            id,
		EnvironmentId: *environmentID,
		Status: &experimentproto.UpdateExperimentRequest_UpdatedStatus{
			Status: experimentproto.Experiment_RUNNING,
		},
	})
	require.NoError(t, err)
	resp, err := s.experimentClient.GetExperiment(ctx, &experimentproto.GetExperimentRequest{
		Id:            id,
		EnvironmentId: *environmentID,
	})
	require.NoError(t, err)
	require.Equal(t, experimentproto.Experiment_RUNNING, resp.Experiment.Status)
	// The bound strategy already has the rollout, so the start writes
	// nothing and the flag stays on the version the experiment was created on.
	flagAfter := getFeature(ctx, t, s.feature.Id)
	require.Equal(t, s.feature.Version, flagAfter.Version)
	require.Equal(t, flagAfter.Version, resp.Experiment.FeatureVersion)
	if target != nil {
		require.Equal(t, flagAfter.SamplingSeed, resp.Experiment.Enrollment.SamplingSeed)
	}
	refreshExperimentCache(t)
	return resp.Experiment
}

// requireCounts registers the evaluation event of every user of the scenario
// and waits until the experiment counts exactly the users of counted. It
// then does the same with a goal event of every user. After each, it
// registers the events once more and reads the counts again after
// enrollmentQuietWindow: the users who are not counted have nothing to wait
// for, and the counts must not have grown.
func (s *enrollmentScenario) requireCounts(
	t *testing.T,
	experiment *experimentproto.Experiment,
	counted func(u enrollmentUser) bool,
) {
	t.Helper()
	want := make(map[string]variationCount)
	for _, u := range s.users {
		if counted(u) {
			c := want[u.evaluation.VariationId]
			c.users++
			c.events++
			want[u.evaluation.VariationId] = c
		}
	}
	// Both variations have users, so a user who is counted under the wrong
	// variation is seen.
	require.NotZero(t, want[s.variationA], "users of variation A in %v", s.users)
	require.NotZero(t, want[s.variationB], "users of variation B in %v", s.users)

	evaluatedAt := max(time.Now().Unix(), experiment.StartAt)
	evaluations := make([]*eventproto.Event, 0, len(s.users))
	for _, u := range s.users {
		evaluations = append(evaluations, newEnrollmentEvent(t, &eventproto.EvaluationEvent{
			Timestamp:      evaluatedAt,
			FeatureId:      u.evaluation.FeatureId,
			FeatureVersion: u.evaluation.FeatureVersion,
			UserId:         u.user.Id,
			VariationId:    u.evaluation.VariationId,
			User:           u.user,
			Reason:         u.evaluation.Reason,
			Tag:            s.feature.Tags[0],
		}))
	}
	evaluationCounts := func() (map[string]variationCount, error) {
		return s.evaluationCounts(experiment)
	}
	registerUntilCounted(t, "the evaluation rows", evaluations, want, evaluationCounts)
	registerAllEnrollmentEvents(t, evaluations)
	time.Sleep(enrollmentQuietWindow)
	got, err := evaluationCounts()
	require.NoError(t, err)
	assert.Equal(t, want, got, "evaluation rows after %v, users: %v", enrollmentQuietWindow, s.users)

	// Every user reaches the goal, after the evaluation: a goal event older
	// than the evaluation of its user is dropped.
	goalAt := max(time.Now().Unix(), evaluatedAt)
	goals := make([]*eventproto.Event, 0, len(s.users))
	for _, u := range s.users {
		goals = append(goals, newEnrollmentEvent(t, &eventproto.GoalEvent{
			Timestamp: goalAt,
			GoalId:    s.goalID,
			UserId:    u.user.Id,
			Value:     1,
			User:      u.user,
			Tag:       s.feature.Tags[0],
		}))
	}
	goalCounts := func() (map[string]variationCount, error) {
		return s.goalCounts(experiment)
	}
	registerUntilCounted(t, "the goal rows", goals, want, goalCounts)
	registerAllEnrollmentEvents(t, goals)
	time.Sleep(enrollmentQuietWindow)
	got, err = goalCounts()
	require.NoError(t, err)
	assert.Equal(t, want, got, "goal rows after %v, users: %v", enrollmentQuietWindow, s.users)
	// The evaluation rows did not change while the goal events were linked.
	got, err = evaluationCounts()
	require.NoError(t, err)
	assert.Equal(t, want, got, "evaluation rows at the end, users: %v", s.users)
}

// ---- counts ----

// variationCount is what is counted from the rows of one variation: the
// users who have a row, and the rows. A user of these tests has one
// evaluation event and one goal event, so a second row for a user shows in
// the events and not in the users.
type variationCount struct {
	users, events int64
}

// evaluationCounts returns the count of the evaluation rows the calculator
// reads for the experiment, by variation: the rows of its flag version
// inside its window.
func (s *enrollmentScenario) evaluationCounts(
	experiment *experimentproto.Experiment,
) (map[string]variationCount, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := s.counterClient.GetExperimentEvaluationCount(ctx, &ecproto.GetExperimentEvaluationCountRequest{
		EnvironmentId:  *environmentID,
		StartAt:        experiment.StartAt,
		EndAt:          experiment.StopAt,
		FeatureId:      experiment.FeatureId,
		FeatureVersion: experiment.FeatureVersion,
		VariationIds:   []string{s.variationA, s.variationB},
	})
	if err != nil {
		return nil, err
	}
	return variationCounts(resp.VariationCounts), nil
}

// goalCounts is evaluationCounts for the rows of the goal.
func (s *enrollmentScenario) goalCounts(
	experiment *experimentproto.Experiment,
) (map[string]variationCount, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	resp, err := s.counterClient.GetExperimentGoalCount(ctx, &ecproto.GetExperimentGoalCountRequest{
		EnvironmentId:  *environmentID,
		StartAt:        experiment.StartAt,
		EndAt:          experiment.StopAt,
		GoalId:         s.goalID,
		FeatureId:      experiment.FeatureId,
		FeatureVersion: experiment.FeatureVersion,
		VariationIds:   []string{s.variationA, s.variationB},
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
		count := variationCount{users: c.GetUserCount(), events: c.GetEventCount()}
		if count != (variationCount{}) {
			byVariation[c.VariationId] = count
		}
	}
	return byVariation
}

// registerUntilCounted registers the events, and registers them again every
// enrollmentResendInterval, until the counts that are read are the ones of
// want. It fails the test after enrollmentMeasurementTimeout.
func registerUntilCounted(
	t *testing.T,
	what string,
	events []*eventproto.Event,
	want map[string]variationCount,
	read func() (map[string]variationCount, error),
) {
	t.Helper()
	deadline := time.Now().Add(enrollmentMeasurementTimeout)
	var registeredAt time.Time
	for {
		if time.Since(registeredAt) >= enrollmentResendInterval {
			registerEnrollmentEvents(t, events)
			registeredAt = time.Now()
		}
		got, err := read()
		if err == nil && reflect.DeepEqual(want, got) {
			return
		}
		if time.Now().After(deadline) {
			require.NoError(t, err, what)
			require.Equal(t, want, got, "%s after %v", what, enrollmentMeasurementTimeout)
		}
		time.Sleep(enrollmentPollInterval)
	}
}

// ---- events ----

func newEnrollmentEvent(t *testing.T, event proto.Message) *eventproto.Event {
	t.Helper()
	e, err := anypb.New(event)
	require.NoError(t, err)
	return &eventproto.Event{Id: newUUID(t), Event: e}
}

// registerEnrollmentEvents registers the events with the client SDK key and
// reports whether the gateway accepted every one of them. An event the
// gateway rejects for good fails the test. An error of the call, or an event
// the gateway asks to send again, is logged: the callers register the events
// again.
func registerEnrollmentEvents(t *testing.T, events []*eventproto.Event) bool {
	t.Helper()
	c := newEnrollmentGatewayClient(t)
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

// registerAllEnrollmentEvents registers the events until the gateway accepts
// every one of them in the same call. It fails the test after timeout.
func registerAllEnrollmentEvents(t *testing.T, events []*eventproto.Event) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !registerEnrollmentEvents(t, events) {
		require.False(t, time.Now().After(deadline), "the gateway did not accept the events in %v", timeout)
		time.Sleep(enrollmentPollInterval)
	}
}

// ---- flag and clients ----

// newEnrollmentRule returns a rule for the users whose attribute has the
// value.
func newEnrollmentRule(t *testing.T, value string, strategy *featureproto.Strategy) *featureproto.Rule {
	t.Helper()
	return &featureproto.Rule{
		Id:       newUUID(t),
		Strategy: strategy,
		Clauses: []*featureproto.Clause{
			{
				Id:        newUUID(t),
				Attribute: enrollmentRuleAttribute,
				Operator:  featureproto.Clause_EQUALS,
				Values:    []string{value},
			},
		},
	}
}

func updateEnrollmentFeature(
	t *testing.T,
	client featureclient.Client,
	req *featureproto.UpdateFeatureRequest,
) {
	t.Helper()
	for i := 0; i < deadlockRetryAttempts; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err := client.UpdateFeature(ctx, req)
		cancel()
		if err == nil {
			return
		}
		if i < deadlockRetryAttempts-1 && util.IsDeadlockError(err) {
			t.Logf("Retrying UpdateFeature (attempt %d/%d) for %s: %v", i+1, deadlockRetryAttempts, req.Id, err)
			time.Sleep(time.Duration(i+1) * time.Second)
			continue
		}
		require.NoError(t, err, "update feature %s", req.Id)
	}
}

func newEnrollmentUserID(t *testing.T) string {
	t.Helper()
	if *testID != "" {
		return fmt.Sprintf("%s-%s-user-id-%s", prefixTestName, *testID, newUUID(t))
	}
	return fmt.Sprintf("%s-user-id-%s", prefixTestName, newUUID(t))
}

// refreshExperimentCache writes the experiments of every environment to
// Redis, so that neither the domain event of the change nor the schedule of
// the job is waited for.
func refreshExperimentCache(t *testing.T) {
	t.Helper()
	client := newBatchClient(t)
	defer client.Close()
	var err error
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		_, err = client.ExecuteBatchJob(ctx, &btproto.BatchJobRequest{Job: btproto.BatchJob_ExperimentCacher})
		cancel()
		if err == nil || status.Code(err) != codes.Unavailable {
			break
		}
		time.Sleep(5 * time.Second)
	}
	require.NoError(t, err, "ExecuteBatchJob %s", btproto.BatchJob_ExperimentCacher)
}

func newEnrollmentGatewayClient(t *testing.T) gatewayclient.Client {
	t.Helper()
	creds, err := gatewayclient.NewPerRPCCredentials(*apiKeyPath)
	require.NoError(t, err, "create RPC credentials")
	client, err := gatewayclient.NewClient(
		fmt.Sprintf("%s:%d", *gatewayAddr, *gatewayPort),
		*gatewayCert,
		rpcclient.WithPerRPCCredentials(creds),
		rpcclient.WithDialTimeout(30*time.Second),
		rpcclient.WithBlock(),
	)
	require.NoError(t, err, "create gateway client")
	return client
}

func newEventCounterClient(t *testing.T) ecclient.Client {
	t.Helper()
	creds, err := rpcclient.NewPerRPCCredentials(*orgOwnerDefaultAccessTokenPath)
	require.NoError(t, err, "create RPC credentials")
	client, err := ecclient.NewClient(
		fmt.Sprintf("%s:%d", *webGatewayAddr, *webGatewayPort),
		*webGatewayCert,
		rpcclient.WithPerRPCCredentials(creds),
		rpcclient.WithDialTimeout(30*time.Second),
		rpcclient.WithBlock(),
	)
	require.NoError(t, err, "create event counter client")
	return client
}
