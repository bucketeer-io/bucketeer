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
	"fmt"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/encoding/protojson"

	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

// addLinkedGeneratedEnrollments adds, to a generated scenario, experiments
// that are bound to a strategy of their flag, and evaluation events around
// every time at which such an experiment can change its answer. The
// experiments are added to the experiment service and to the cache alike.
//
// A flag version gets experiments one after the other, bound or not, so that
// an event can be in the window of one and have the reason of another.
func addLinkedGeneratedEnrollments(rng *rand.Rand, s *linkedGeneratedScenario) {
	flags := []string{"flag-0", "flag-1", "flag-2", "flag-3", "flag-4"}
	rules := []string{"", "rule-1", "rule-2"}
	audiences := []int32{0, 1, 10, 50, 90, 99, 100}
	var timestamps []int64
	add := func(e *experimentproto.Experiment) {
		s.experiments = append(s.experiments, e)
		s.cachedExperiments = append(s.cachedExperiments, e)
		timestamps = append(timestamps, e.StartAt, e.StopAt)
	}
	newEnrollment := func() *experimentproto.Enrollment {
		enrollment := &experimentproto.Enrollment{
			RuleId:       rules[rng.Intn(len(rules))],
			SamplingSeed: fmt.Sprintf("seed-%d", rng.Intn(3)),
			RolloutStrategy: &ftproto.RolloutStrategy{
				Variations: []*ftproto.RolloutStrategy_Variation{
					{Variation: "variation-a", Weight: 50000},
					{Variation: "variation-b", Weight: 50000},
				},
			},
		}
		if percentage := audiences[rng.Intn(len(audiences))]; percentage > 0 {
			enrollment.RolloutStrategy.Audience = &ftproto.Audience{
				Percentage:       percentage,
				DefaultVariation: "variation-a",
			}
		}
		return enrollment
	}
	// The experiments the scenario already has on flag-0 and flag-1 are
	// bound in some scenarios, so that a flag version has no experiment
	// that is not bound.
	for _, e := range s.experiments {
		if e.Kind != experimentproto.Experiment_HOLDOUT && rng.Intn(3) == 0 {
			e.Enrollment = newEnrollment()
		}
	}
	for _, flag := range flags[2:] {
		for version := int32(1); version <= 2; version++ {
			startAt := linkedGeneratedBase - linkedGeneratedDay + rng.Int63n(2*linkedGeneratedDay)
			for i := range rng.Intn(4) {
				stopAt := startAt + 1 + rng.Int63n(4*linkedGeneratedDay)
				e := &experimentproto.Experiment{
					Id:             fmt.Sprintf("exp-%s-%d-%d", flag, version, i),
					FeatureId:      flag,
					FeatureVersion: version,
					GoalIds:        []string{"goal-flag"},
					StartAt:        startAt,
					StopAt:         stopAt,
				}
				if rng.Intn(4) != 0 {
					e.Enrollment = newEnrollment()
				}
				add(e)
				// The next experiment starts after this one stops.
				startAt = stopAt + 1 + rng.Int63n(linkedGeneratedDay)
			}
		}
	}
	// The order of the list is not the order of the windows.
	rng.Shuffle(len(s.experiments), func(i, j int) {
		s.experiments[i], s.experiments[j] = s.experiments[j], s.experiments[i]
	})
	rng.Shuffle(len(s.cachedExperiments), func(i, j int) {
		s.cachedExperiments[i], s.cachedExperiments[j] = s.cachedExperiments[j], s.cachedExperiments[i]
	})
	for _, e := range s.experiments {
		if e.Kind != experimentproto.Experiment_HOLDOUT {
			timestamps = append(timestamps, e.StartAt, e.StopAt)
		}
	}
	for i := range 600 {
		e := &eventproto.EvaluationEvent{
			FeatureId:      flags[rng.Intn(len(flags))],
			FeatureVersion: int32(1 + rng.Intn(2)),
			VariationId:    "variation-a",
			User:           &userproto.User{},
			Timestamp:      timestamps[rng.Intn(len(timestamps))] + int64(rng.Intn(3)-1),
		}
		// The user ID is in both fields, in the user only, or missing.
		userID := fmt.Sprintf("user-%d", rng.Intn(500))
		switch rng.Intn(10) {
		case 0:
			e.User.Id = userID
		case 1:
		default:
			e.UserId, e.User.Id = userID, userID
		}
		switch n := rng.Intn(10); {
		case n < 4:
			e.Reason = &ftproto.Reason{Type: ftproto.Reason_RULE, RuleId: rules[rng.Intn(len(rules))]}
		case n < 7:
			e.Reason = &ftproto.Reason{Type: ftproto.Reason_DEFAULT}
		case n < 8:
			e.Reason = &ftproto.Reason{Type: ftproto.Reason_TARGET}
		case n < 9:
			e.Reason = linkedHoldoutReason(s.groups[rng.Intn(len(s.groups))].Id)
		}
		s.events[fmt.Sprintf("b-%d", i)] = e
	}
}

// The comparison of the holdout rule, with experiments bound to a strategy
// in the environment: every event the evaluation event persister of the
// subscriber writes a row for is one the gateway published.
func TestLinkedEventPublisherPublishesEveryEnrolledEventTheSubscriberWrites(t *testing.T) {
	t.Parallel()
	type result struct {
		caches                              linkedGeneratedCaches
		events, published, written          int
		enrolledRows, notEnrolledNotWritten int
	}
	const seeds = 36
	results := make([]result, seeds)
	t.Run("scenarios", func(t *testing.T) {
		for seed := range seeds {
			caches := linkedGeneratedCaches(seed % int(linkedGeneratedCachesCount))
			t.Run(fmt.Sprintf("seed %d: %s", seed, caches), func(t *testing.T) {
				t.Parallel()
				rng := rand.New(rand.NewSource(int64(1000 + seed)))
				s := newLinkedGeneratedScenario(rng, caches)
				addLinkedGeneratedEnrollments(rng, s)
				ctrl := gomock.NewController(t)
				_, redisClient := newLinkedGeneratedRedis(t)
				redisCache := cachev3.NewRedisCache(redisClient)
				require.NoError(t, cachev3.NewExperimentsCache(redisCache).Put(
					&experimentproto.Experiments{Experiments: s.cachedExperiments}, linkedTestEnvID,
				))
				if s.cachedGroups != nil {
					accepted, err := cachev3.NewHoldoutMeasuredGroupsCache(redisCache).PutIfNewer(
						s.cachedGroups, linkedTestEnvID, 1,
					)
					require.NoError(t, err)
					require.True(t, accepted)
				}
				published := s.publishedByGateway(t, ctrl, redisClient)
				written := s.writtenBySubscriber(t, ctrl, redisClient)

				r := result{caches: caches, events: len(s.events), published: len(published), written: len(written)}
				for id, rows := range written {
					if _, ok := published[id]; !ok {
						t.Errorf("the subscriber writes %d row(s) for event %s, which the gateway did not publish\nevent: %s\nrows: %v",
							len(rows), id, protojson.Format(s.events[id]), rows)
					}
				}
				// What the scenario reached: rows written because a bound
				// experiment enrolled the event, and events on the flag
				// version of a bound experiment that got no row.
				for id, e := range s.events {
					var hasBound, hasNotBound, enrolled bool
					for _, exp := range s.experiments {
						if exp.Kind == experimentproto.Experiment_HOLDOUT ||
							exp.FeatureId != e.FeatureId || exp.FeatureVersion != e.FeatureVersion {
							continue
						}
						if !experimentdomain.HasEnrollment(exp) {
							hasNotBound = true
							continue
						}
						hasBound = true
						if experimentdomain.IsEnrolled(exp, experimentdomain.NewEvaluationFacts(e)) {
							enrolled = true
						}
					}
					if !hasBound || hasNotBound {
						continue
					}
					flagRow := false
					for _, row := range written[id] {
						if row.Id == id {
							flagRow = true
						}
					}
					// The row of the experiment is written for an enrolled
					// event, and for no other.
					assert.Equal(t, enrolled, flagRow, "event %s: %s", id, protojson.Format(e))
					if enrolled {
						r.enrolledRows++
					} else if _, ok := published[id]; !ok {
						r.notEnrolledNotWritten++
					}
				}
				results[seed] = r
			})
		}
	})
	// The comparison says nothing when the generated events never reach a
	// case: a bound experiment has to enroll events, and the gateway has to
	// keep events that are not enrolled off the topic.
	var enrolledRows, notPublished int
	for _, r := range results {
		enrolledRows += r.enrolledRows
		notPublished += r.notEnrolledNotWritten
	}
	t.Logf("rows of enrolled events: %d, events not enrolled and not published: %d", enrolledRows, notPublished)
	assert.Positive(t, enrolledRows)
	assert.Positive(t, notPublished)
}

// A goal event may be kept off the dedicated topic only when the goal event
// persister of the subscriber links it to nothing and stores no retry for
// it. The persister links a goal event to each experiment that has its goal,
// and leaves out the experiment that is bound to a strategy whose audience
// the user is outside. The test generates experiments and goal events and
// holds the gateway to that: it publishes the goal event of every user that
// an experiment of the goal can count.
func TestLinkedEventPublisherPublishesEveryGoalEventAnExperimentCanCount(t *testing.T) {
	t.Parallel()
	const seeds = 40
	var published, skipped int
	for seed := range seeds {
		rng := rand.New(rand.NewSource(int64(seed)))
		goalIDs := []string{"goal-0", "goal-1", "goal-2", "goal-3"}
		var experiments []*experimentproto.Experiment
		for i := range 1 + rng.Intn(6) {
			e := &experimentproto.Experiment{
				Id:             fmt.Sprintf("exp-%d", i),
				FeatureId:      fmt.Sprintf("flag-%d", rng.Intn(4)),
				FeatureVersion: 1,
			}
			for _, goalID := range goalIDs {
				if rng.Intn(3) == 0 {
					e.GoalIds = append(e.GoalIds, goalID)
				}
			}
			if rng.Intn(4) != 0 {
				e.Enrollment = &experimentproto.Enrollment{
					RuleId:       []string{"", "rule-1"}[rng.Intn(2)],
					SamplingSeed: fmt.Sprintf("seed-%d", rng.Intn(3)),
					RolloutStrategy: &ftproto.RolloutStrategy{
						Audience: &ftproto.Audience{
							Percentage:       []int32{0, 1, 10, 50, 90, 99, 100}[rng.Intn(7)],
							DefaultVariation: "variation-a",
						},
					},
				}
			}
			experiments = append(experiments, e)
		}
		targets := &linkedTargets{
			goals:      make(map[string]struct{}),
			enrollment: buildEnrollmentTargets(experiments),
		}
		for _, e := range experiments {
			for _, goalID := range e.GoalIds {
				targets.goals[goalID] = struct{}{}
			}
		}
		for i := range 300 {
			event := &eventproto.GoalEvent{
				GoalId: goalIDs[rng.Intn(len(goalIDs))],
				UserId: fmt.Sprintf("user-%d", i),
			}
			// What the persister does: an experiment that has the goal and
			// whose audience the user is in is looked up, and retried when
			// the user has no row.
			counted := false
			for _, e := range experiments {
				for _, goalID := range e.GoalIds {
					if goalID == event.GoalId && experimentdomain.IsInEnrollmentAudience(e, event.UserId) {
						counted = true
					}
				}
			}
			skip := targets.skipsGoal(event)
			if counted {
				require.Equal(t, linkedGoalNotSkipped, skip,
					"seed %d: an experiment can count the goal event %v", seed, event)
				published++
				continue
			}
			if targets.hasGoal(event.GoalId) && skip == linkedGoalOutOfAudience {
				skipped++
			}
		}
	}
	// Both sides were reached.
	assert.Positive(t, published)
	assert.Positive(t, skipped)
}
