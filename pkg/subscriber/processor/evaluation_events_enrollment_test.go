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

package processor

import (
	"fmt"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const (
	enrollmentRuleID = "rule-1"
	enrollmentSeed   = "flag-seed"
	// enrollmentAudience is the percentage of the audience of the bound
	// strategy in these tests.
	enrollmentAudience = int32(30)
	enrollmentEventAt  = exposureDayStart + 10
)

// enrollmentStrategy is a rollout strategy that splits its audience between
// two variations. A percentage of 0 is a strategy without an audience.
func enrollmentStrategy(percentage int32) *ftproto.RolloutStrategy {
	strategy := &ftproto.RolloutStrategy{
		Variations: []*ftproto.RolloutStrategy_Variation{
			{Variation: "variation-a", Weight: 50000},
			{Variation: "variation-b", Weight: 50000},
		},
	}
	if percentage > 0 {
		strategy.Audience = &ftproto.Audience{Percentage: percentage, DefaultVariation: "variation-a"}
	}
	return strategy
}

// boundExperiment is exposureFlagExperiment bound to a rule of the flag, or
// to the default strategy when ruleID is empty.
func boundExperiment(ruleID string) *exproto.Experiment {
	e := exposureFlagExperiment()
	e.Id = "exp-bound"
	e.Enrollment = &exproto.Enrollment{
		RuleId:          ruleID,
		SamplingSeed:    enrollmentSeed,
		RolloutStrategy: enrollmentStrategy(enrollmentAudience),
	}
	return e
}

func ruleReason(ruleID string) *ftproto.Reason {
	return &ftproto.Reason{Type: ftproto.Reason_RULE, RuleId: ruleID}
}

// isInBoundAudience tells whether the user is in the audience of the strategy
// boundExperiment is bound to.
func isInBoundAudience(userID string) bool {
	return evaluation.IsInAudience(
		enrollmentStrategy(enrollmentAudience), exposureFlagID, userID, enrollmentSeed,
	)
}

// enrollmentUser returns the first user ID that the test accepts.
func enrollmentUser(t *testing.T, accept func(userID string) bool) string {
	t.Helper()
	for i := 0; i < 100000; i++ {
		id := fmt.Sprintf("user-%d", i)
		if accept(id) {
			return id
		}
	}
	require.FailNow(t, "no user ID was accepted")
	return ""
}

// enrollmentUserIDs are user IDs picked by where they hash for the audience
// of boundExperiment.
type enrollmentUserIDs struct {
	in  string
	out string
}

func enrollmentUsers(t *testing.T) enrollmentUserIDs {
	t.Helper()
	return enrollmentUserIDs{
		in:  enrollmentUser(t, isInBoundAudience),
		out: enrollmentUser(t, func(id string) bool { return !isInBoundAudience(id) }),
	}
}

// checkExperimentBeforeEnrollment is checkExperiment as it was before an
// experiment could be bound to a strategy, except that an experiment that
// ended before the event no longer hides one listed after it. An experiments
// list without a bound experiment must give what it gives.
func checkExperimentBeforeEnrollment(
	e *eventproto.EvaluationEvent,
	experiments []*exproto.Experiment,
) error {
	var exp, ended *exproto.Experiment
	for _, candidate := range experiments {
		if candidate.Kind == exproto.Experiment_HOLDOUT {
			continue
		}
		if candidate.FeatureId != e.FeatureId || candidate.FeatureVersion != e.FeatureVersion {
			continue
		}
		if candidate.StopAt < e.Timestamp {
			if ended == nil {
				ended = candidate
			}
			continue
		}
		exp = candidate
		break
	}
	if exp == nil {
		exp = ended
	}
	if exp == nil {
		return ErrExperimentNotFound
	}
	if exp.StopAt < e.Timestamp {
		return ErrEvaluationEventIssuedAfterExperimentEnded
	}
	if e.GetReason().GetType() == ftproto.Reason_HOLDOUT {
		return ErrEvaluationEventHeldOut
	}
	return nil
}

func TestEvalEvtWriterCheckExperimentWithEnrollment(t *testing.T) {
	t.Parallel()
	users := enrollmentUsers(t)
	// The earlier and the later experiment share the flag version. The
	// earlier one ended when the later one started.
	const boundary = exposureDayStart
	earlier := func(e *exproto.Experiment) *exproto.Experiment {
		e.Id += "-earlier"
		e.Status = exproto.Experiment_STOPPED
		e.StopAt = boundary - 1
		return e
	}
	later := func(e *exproto.Experiment) *exproto.Experiment {
		e.Id += "-later"
		e.StartAt = boundary
		return e
	}
	enrolledEvent := func(change func(e *eventproto.EvaluationEvent)) *eventproto.EvaluationEvent {
		e := exposureEvent(users.in, enrollmentEventAt, ruleReason(enrollmentRuleID))
		if change != nil {
			change(e)
		}
		return e
	}
	patterns := []struct {
		desc        string
		experiments []*exproto.Experiment
		event       *eventproto.EvaluationEvent
		expected    error
	}{
		// One experiment bound to a rule.
		{
			desc:        "bound to a rule: enrolled",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(nil),
		},
		{
			desc:        "bound to a rule: at the start",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = exposureGroupStartAt }),
		},
		{
			desc:        "bound to a rule: at the stop",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = exposureGroupStopAt }),
		},
		{
			desc:        "bound to a rule: before the start",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = exposureGroupStartAt - 1 }),
			expected:    ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: after the stop",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = exposureGroupStopAt + 1 }),
			expected:    ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: served by another rule",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Reason = ruleReason("rule-2") }),
			expected:    ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: served by the default strategy",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Reason = servedNormallyReason() }),
			expected:    ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: served by an individual target",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Reason = &ftproto.Reason{Type: ftproto.Reason_TARGET}
			}),
			expected: ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: served the off variation",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Reason = &ftproto.Reason{Type: ftproto.Reason_OFF_VARIATION}
			}),
			expected: ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: held out",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Reason = heldOutReason(exposureGroupID) }),
			expected:    ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: without a reason",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Reason = nil }),
			expected:    ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: a user outside the audience",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.UserId = users.out
				e.User = &userproto.User{Id: users.out}
			}),
			expected: ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: the user ID is read from the user when the event has none",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.UserId = ""
				e.User = &userproto.User{Id: users.out}
			}),
			expected: ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to a rule: another version of the flag",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.FeatureVersion++ }),
			expected:    ErrExperimentNotFound,
		},
		{
			desc:        "bound to a rule: another flag",
			experiments: []*exproto.Experiment{boundExperiment(enrollmentRuleID)},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.FeatureId = "flag-2" }),
			expected:    ErrExperimentNotFound,
		},
		// One experiment bound to the default strategy.
		{
			desc:        "bound to the default strategy: enrolled",
			experiments: []*exproto.Experiment{boundExperiment("")},
			event:       enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Reason = servedNormallyReason() }),
		},
		{
			desc:        "bound to the default strategy: served by a rule",
			experiments: []*exproto.Experiment{boundExperiment("")},
			event:       enrolledEvent(nil),
			expected:    ErrEvaluationEventNotEnrolled,
		},
		{
			desc:        "bound to the default strategy: a user outside the audience",
			experiments: []*exproto.Experiment{boundExperiment("")},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Reason = servedNormallyReason()
				e.UserId = users.out
				e.User = &userproto.User{Id: users.out}
			}),
			expected: ErrEvaluationEventNotEnrolled,
		},
		// The internal experiment of a holdout group is never bound.
		{
			desc: "an internal experiment of a holdout group is not asked",
			experiments: []*exproto.Experiment{
				func() *exproto.Experiment {
					e := boundExperiment(enrollmentRuleID)
					e.Kind = exproto.Experiment_HOLDOUT
					return e
				}(),
			},
			event:    enrolledEvent(nil),
			expected: ErrExperimentNotFound,
		},
		// Two bound experiments on one flag version, one after the other.
		// Each takes the events of its own window, in either order of the
		// list.
		{
			desc: "two bound experiments: an event of the later window, later listed last",
			experiments: []*exproto.Experiment{
				earlier(boundExperiment(enrollmentRuleID)), later(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = boundary }),
		},
		{
			desc: "two bound experiments: an event of the later window, later listed first",
			experiments: []*exproto.Experiment{
				later(boundExperiment(enrollmentRuleID)), earlier(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = boundary }),
		},
		{
			desc: "two bound experiments: an event of the earlier window",
			experiments: []*exproto.Experiment{
				later(boundExperiment(enrollmentRuleID)), earlier(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = boundary - 1 }),
		},
		{
			desc: "two bound experiments on two rules: the event of one rule is enrolled by its experiment",
			experiments: []*exproto.Experiment{
				earlier(boundExperiment("rule-2")), later(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = boundary }),
		},
		{
			desc: "two bound experiments on two rules: the event of the other rule is in the window of neither",
			experiments: []*exproto.Experiment{
				earlier(boundExperiment("rule-2")), later(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Timestamp = boundary
				e.Reason = ruleReason("rule-2")
			}),
			expected: ErrEvaluationEventNotEnrolled,
		},
		// An experiment that is not bound, then a bound one, on one flag
		// version. The one that is not bound keeps the test it has.
		{
			desc: "not bound then bound: an enrolled event of the later window",
			experiments: []*exproto.Experiment{
				earlier(exposureFlagExperiment()), later(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = boundary }),
		},
		{
			desc: "not bound then bound: an enrolled event of the later window, bound listed first",
			experiments: []*exproto.Experiment{
				later(boundExperiment(enrollmentRuleID)), earlier(exposureFlagExperiment()),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = boundary }),
		},
		{
			desc: "not bound then bound: an event of the later window that is not enrolled",
			experiments: []*exproto.Experiment{
				earlier(exposureFlagExperiment()), later(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Timestamp = boundary
				e.Reason = servedNormallyReason()
			}),
			expected: ErrEvaluationEventIssuedAfterExperimentEnded,
		},
		{
			desc: "not bound then bound: any event of the earlier window",
			experiments: []*exproto.Experiment{
				later(boundExperiment(enrollmentRuleID)), earlier(exposureFlagExperiment()),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Timestamp = boundary - 1
				e.Reason = servedNormallyReason()
				e.UserId = users.out
			}),
		},
		// A bound experiment, then one that is not bound.
		{
			desc: "bound then not bound: an enrolled event of the earlier window",
			experiments: []*exproto.Experiment{
				earlier(boundExperiment(enrollmentRuleID)), later(exposureFlagExperiment()),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) { e.Timestamp = boundary - 1 }),
		},
		{
			desc: "bound then not bound: any event of the later window",
			experiments: []*exproto.Experiment{
				earlier(boundExperiment(enrollmentRuleID)), later(exposureFlagExperiment()),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Timestamp = boundary
				e.Reason = servedNormallyReason()
				e.UserId = users.out
			}),
		},
		{
			desc: "bound then not bound: an event of the earlier window that is not enrolled",
			experiments: []*exproto.Experiment{
				later(exposureFlagExperiment()), earlier(boundExperiment(enrollmentRuleID)),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Timestamp = boundary - 10
				e.UserId = users.out
			}),
			expected: ErrEvaluationEventNotEnrolled,
		},
		{
			desc: "bound then not bound: a held-out user in the later window",
			experiments: []*exproto.Experiment{
				earlier(boundExperiment(enrollmentRuleID)), later(exposureFlagExperiment()),
			},
			event: enrolledEvent(func(e *eventproto.EvaluationEvent) {
				e.Timestamp = boundary
				e.Reason = heldOutReason(exposureGroupID)
			}),
			expected: ErrEvaluationEventHeldOut,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			w := &evalEvtWriter{}
			assert.Equal(t, p.expected, w.checkExperiment(p.event, p.experiments))
		})
	}
}

// An experiment that ended before the event does not hide another one of the
// same flag version, whatever the order of the list.
func TestEvalEvtWriterCheckExperimentSkipsEndedExperiment(t *testing.T) {
	t.Parallel()
	ended := func() *exproto.Experiment {
		e := exposureFlagExperiment()
		e.Id = "exp-flag-ended"
		e.Status = exproto.Experiment_STOPPED
		e.StopAt = exposureDayStart - 1
		return e
	}
	running := exposureFlagExperiment
	patterns := []struct {
		desc        string
		experiments []*exproto.Experiment
		timestamp   int64
		expected    error
	}{
		{
			desc:        "ended listed first, event after it ended",
			experiments: []*exproto.Experiment{ended(), running()},
			timestamp:   exposureDayStart,
		},
		{
			desc:        "ended listed last, event after it ended",
			experiments: []*exproto.Experiment{running(), ended()},
			timestamp:   exposureDayStart,
		},
		{
			desc:        "ended listed first, event before it ended",
			experiments: []*exproto.Experiment{ended(), running()},
			timestamp:   exposureDayStart - 1,
		},
		{
			desc:        "only the ended one",
			experiments: []*exproto.Experiment{ended()},
			timestamp:   exposureDayStart,
			expected:    ErrEvaluationEventIssuedAfterExperimentEnded,
		},
		{
			desc:        "both ended",
			experiments: []*exproto.Experiment{ended(), running()},
			timestamp:   exposureGroupStopAt + 1,
			expected:    ErrEvaluationEventIssuedAfterExperimentEnded,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			w := &evalEvtWriter{}
			event := exposureEvent("user-1", p.timestamp, servedNormallyReason())
			assert.Equal(t, p.expected, w.checkExperiment(event, p.experiments))
		})
	}
}

// An experiments list without a bound experiment is tested as it was before
// an experiment could be bound: for every event of the grid, checkExperiment
// gives what the test it replaced gives.
func TestEvalEvtWriterCheckExperimentWithoutEnrollmentIsUnchanged(t *testing.T) {
	t.Parallel()
	users := enrollmentUsers(t)
	stopped := func() *exproto.Experiment {
		e := exposureFlagExperiment()
		e.Id = "exp-flag-stopped"
		e.Status = exproto.Experiment_STOPPED
		e.StopAt = exposureDayStart - 1
		return e
	}
	following := func() *exproto.Experiment {
		e := exposureFlagExperiment()
		e.Id = "exp-flag-following"
		e.StartAt = exposureDayStart
		return e
	}
	otherVersion := func() *exproto.Experiment {
		e := exposureFlagExperiment()
		e.Id = "exp-flag-other-version"
		e.FeatureVersion++
		return e
	}
	lists := map[string][]*exproto.Experiment{
		"no experiment":                  nil,
		"one experiment":                 {exposureFlagExperiment()},
		"with an internal experiment":    {exposureMeasurementExperiment(), exposureFlagExperiment()},
		"stopped then following":         {stopped(), following()},
		"following then stopped":         {following(), stopped()},
		"experiments on two versions":    {otherVersion(), exposureFlagExperiment()},
		"only an internal experiment":    {exposureMeasurementExperiment()},
		"an experiment of another flag":  {func() *exproto.Experiment { e := exposureFlagExperiment(); e.FeatureId = "flag-2"; return e }()},
		"stopped, following and another": {stopped(), otherVersion(), following()},
	}
	reasons := map[string]*ftproto.Reason{
		"no reason":              nil,
		"DEFAULT":                servedNormallyReason(),
		"RULE":                   ruleReason(enrollmentRuleID),
		"RULE without an ID":     ruleReason(""),
		"TARGET":                 {Type: ftproto.Reason_TARGET},
		"OFF_VARIATION":          {Type: ftproto.Reason_OFF_VARIATION},
		"PREREQUISITE":           {Type: ftproto.Reason_PREREQUISITE},
		"HOLDOUT":                heldOutReason(exposureGroupID),
		"HOLDOUT with a rule":    {Type: ftproto.Reason_HOLDOUT, RuleId: enrollmentRuleID},
		"an unknown reason type": {Type: ftproto.Reason_Type(99)},
	}
	timestamps := []int64{
		exposureGroupStartAt - 1,
		exposureGroupStartAt,
		exposureDayStart - 1,
		exposureDayStart,
		exposureGroupStopAt,
		exposureGroupStopAt + 1,
	}
	versions := []int32{exposureFlagVersion - 1, exposureFlagVersion, exposureFlagVersion + 1}
	userIDs := []string{users.in, users.out, ""}
	w := &evalEvtWriter{}
	var checked, linked int
	for listName, experiments := range lists {
		for reasonName, reason := range reasons {
			for _, timestamp := range timestamps {
				for _, version := range versions {
					for _, userID := range userIDs {
						event := exposureEvent(userID, timestamp, reason)
						event.FeatureVersion = version
						expected := checkExperimentBeforeEnrollment(event, experiments)
						got := w.checkExperiment(event, experiments)
						require.Equal(
							t, expected, got,
							"experiments: %s, reason: %s, timestamp: %d, version: %d, user: %q",
							listName, reasonName, timestamp, version, userID,
						)
						checked++
						if got == nil {
							linked++
						}
					}
				}
			}
		}
	}
	// The grid has events on both sides of the test.
	assert.NotZero(t, linked)
	assert.Less(t, linked, checked)
}

func TestEvalEvtWriterWritesEnrolledEvents(t *testing.T) {
	t.Parallel()
	users := enrollmentUsers(t)
	newHarness := func(t *testing.T, experiments ...*exproto.Experiment) *evalWriterHarness {
		h := newEvalWriterHarness(t).withExperiments(experiments...).withAppend(nil, nil)
		// The counters of each test have their own label.
		h.writer.subscriberType = "enrollment:" + t.Name()
		return h
	}
	handled := func(h *evalWriterHarness, code string) float64 {
		return testutil.ToFloat64(subscriberHandledCounter.WithLabelValues(h.writer.subscriberType, code))
	}

	t.Run("an enrolled event is written as for an experiment that is not bound", func(t *testing.T) {
		t.Parallel()
		event := func() *eventproto.EvaluationEvent {
			return exposureEvent(users.in, enrollmentEventAt, ruleReason(enrollmentRuleID))
		}
		bound := newHarness(t, boundExperiment(enrollmentRuleID))
		assert.Empty(t, bound.write(eventDWHMap{"evt": event()}))
		rows := bound.lastRows()
		require.Len(t, rows, 1)
		assert.Equal(t, float64(1), handled(bound, codeLinked))
		assert.Zero(t, handled(bound, codeEvaluationEventNotEnrolled))

		notBound := newHarness(t, exposureFlagExperiment())
		assert.Empty(t, notBound.write(eventDWHMap{"evt": event()}))
		expected := notBound.lastRows()
		require.Len(t, expected, 1)
		assert.True(t, proto.Equal(expected["evt"], rows["evt"]), "expected %v, got %v", expected["evt"], rows["evt"])
	})

	t.Run("events that are not enrolled are not written and are counted", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, boundExperiment(enrollmentRuleID))
		fails := h.write(eventDWHMap{
			"enrolled":     exposureEvent(users.in, enrollmentEventAt, ruleReason(enrollmentRuleID)),
			"other-rule":   exposureEvent(users.in, enrollmentEventAt, ruleReason("rule-2")),
			"default":      exposureEvent(users.in, enrollmentEventAt, servedNormallyReason()),
			"target":       exposureEvent(users.in, enrollmentEventAt, &ftproto.Reason{Type: ftproto.Reason_TARGET}),
			"off":          exposureEvent(users.in, enrollmentEventAt, &ftproto.Reason{Type: ftproto.Reason_OFF_VARIATION}),
			"out":          exposureEvent(users.out, enrollmentEventAt, ruleReason(enrollmentRuleID)),
			"before-start": exposureEvent(users.in, exposureGroupStartAt-1, ruleReason(enrollmentRuleID)),
			"after-stop":   exposureEvent(users.in, exposureGroupStopAt+1, ruleReason(enrollmentRuleID)),
			"other-version": func() *eventproto.EvaluationEvent {
				e := exposureEvent(users.in, enrollmentEventAt, ruleReason(enrollmentRuleID))
				e.FeatureVersion++
				return e
			}(),
		})
		// An event that is not enrolled is acknowledged: it is never written.
		assert.Empty(t, fails)
		rows := h.lastRows()
		require.Len(t, rows, 1)
		require.Contains(t, rows, "enrolled")
		assert.Equal(t, users.in, rows["enrolled"].UserId)
		assert.Equal(t, float64(1), handled(h, codeLinked))
		assert.Equal(t, float64(7), handled(h, codeEvaluationEventNotEnrolled))
		assert.Equal(t, float64(1), handled(h, codeExperimentNotFound))
		assert.Zero(t, handled(h, codeEventIssuedAfterExperimentEnded))
	})

	t.Run("an experiment bound to the default strategy", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, boundExperiment(""))
		fails := h.write(eventDWHMap{
			"enrolled": exposureEvent(users.in, enrollmentEventAt, servedNormallyReason()),
			"rule":     exposureEvent(users.in, enrollmentEventAt, ruleReason(enrollmentRuleID)),
			"out":      exposureEvent(users.out, enrollmentEventAt, servedNormallyReason()),
		})
		assert.Empty(t, fails)
		rows := h.lastRows()
		require.Len(t, rows, 1)
		require.Contains(t, rows, "enrolled")
		assert.Equal(t, float64(2), handled(h, codeEvaluationEventNotEnrolled))
	})

	t.Run("an experiment that is not bound writes every event of its flag version", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t, exposureFlagExperiment())
		fails := h.write(eventDWHMap{
			"rule":       exposureEvent(users.in, enrollmentEventAt, ruleReason(enrollmentRuleID)),
			"other-rule": exposureEvent(users.in, enrollmentEventAt, ruleReason("rule-2")),
			"default":    exposureEvent(users.in, enrollmentEventAt, servedNormallyReason()),
			"target":     exposureEvent(users.in, enrollmentEventAt, &ftproto.Reason{Type: ftproto.Reason_TARGET}),
			"out":        exposureEvent(users.out, enrollmentEventAt, ruleReason(enrollmentRuleID)),
			// Before the start: an experiment that is not bound has no test
			// of the start.
			"before-start": exposureEvent(users.in, exposureGroupStartAt-1, ruleReason(enrollmentRuleID)),
		})
		assert.Empty(t, fails)
		assert.Len(t, h.lastRows(), 6)
		assert.Equal(t, float64(6), handled(h, codeLinked))
		assert.Zero(t, handled(h, codeEvaluationEventNotEnrolled))
	})
}

// The rows derived for a holdout group do not depend on the enrollment: they
// are written for an event that is not enrolled as for one that is.
func TestEvalEvtWriterHoldoutExposureWithBoundExperiment(t *testing.T) {
	t.Parallel()
	group := exposureHashGroup()
	inComparison := func(id string) bool { return evaluation.IsInHoldoutComparisonRange(group, id) }
	isHeldOut := func(id string) bool { return evaluation.IsHeldOut(group, &userproto.User{Id: id}, nil) }
	comparisonIn := enrollmentUser(t, func(id string) bool { return inComparison(id) && isInBoundAudience(id) })
	comparisonOut := enrollmentUser(t, func(id string) bool { return inComparison(id) && !isInBoundAudience(id) })
	heldOut := enrollmentUser(t, isHeldOut)
	newHarness := func(t *testing.T) *evalWriterHarness {
		h := newEvalWriterHarness(t).
			withExperiments(boundExperiment(enrollmentRuleID), exposureMeasurementExperiment()).
			withCachedGroups(exposureHashGroup()).
			withAppend(nil, nil)
		h.withKeys()
		h.writer.subscriberType = "enrollment:" + t.Name()
		return h
	}
	derivedRowID := "evt:" + exposureGroupID

	t.Run("an enrolled event gets the row of the experiment and the derived row", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		fails := h.write(eventDWHMap{
			"evt": exposureEvent(comparisonIn, enrollmentEventAt, ruleReason(enrollmentRuleID)),
		})
		assert.Empty(t, fails)
		rows := h.lastRows()
		require.Len(t, rows, 2)
		require.Contains(t, rows, "evt")
		assert.Equal(t, exposureFlagID, rows["evt"].FeatureId)
		require.Contains(t, rows, derivedRowID)
		assert.Equal(t, holdoutdomain.NotInHoldoutVariationID, rows[derivedRowID].VariationId)
	})

	t.Run("an event served by another strategy gets only the derived row", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		fails := h.write(eventDWHMap{
			"evt": exposureEvent(comparisonIn, enrollmentEventAt, servedNormallyReason()),
		})
		assert.Empty(t, fails)
		rows := h.lastRows()
		require.Len(t, rows, 1)
		require.Contains(t, rows, derivedRowID)
		assert.Equal(t, holdoutdomain.NotInHoldoutVariationID, rows[derivedRowID].VariationId)
	})

	t.Run("an event of a user outside the audience gets only the derived row", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		fails := h.write(eventDWHMap{
			"evt": exposureEvent(comparisonOut, enrollmentEventAt, ruleReason(enrollmentRuleID)),
		})
		assert.Empty(t, fails)
		rows := h.lastRows()
		require.Len(t, rows, 1)
		require.Contains(t, rows, derivedRowID)
	})

	t.Run("a held-out user gets only the derived row", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		fails := h.write(eventDWHMap{
			"evt": exposureEvent(heldOut, enrollmentEventAt, heldOutReason(exposureGroupID)),
		})
		assert.Empty(t, fails)
		rows := h.lastRows()
		require.Len(t, rows, 1)
		require.Contains(t, rows, derivedRowID)
		assert.Equal(t, holdoutdomain.InHoldoutVariationID, rows[derivedRowID].VariationId)
	})

	// The derived rows are the ones written when the experiment of the flag
	// is not bound.
	t.Run("the derived row is the row written beside an experiment that is not bound", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		assert.Empty(t, h.write(eventDWHMap{
			"evt": exposureEvent(comparisonOut, enrollmentEventAt, ruleReason(enrollmentRuleID)),
		}))
		notBound := newEvalWriterHarness(t).
			withExperiments(exposureFlagExperiment(), exposureMeasurementExperiment()).
			withCachedGroups(exposureHashGroup()).
			withAppend(nil, nil)
		notBound.withKeys()
		assert.Empty(t, notBound.write(eventDWHMap{
			"evt": exposureEvent(comparisonOut, enrollmentEventAt, ruleReason(enrollmentRuleID)),
		}))
		expected := notBound.lastRows()
		require.Len(t, expected, 2)
		got := h.lastRows()[derivedRowID]
		assert.True(t, proto.Equal(expected[derivedRowID], got), "expected %v, got %v", expected[derivedRowID], got)
	})
}
