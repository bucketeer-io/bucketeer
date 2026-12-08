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
	"slices"
	"time"

	"go.uber.org/zap"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

const (
	// linkedHoldoutUnreadMemoryCacheTTL is how long the experiment targets
	// are kept in memory when the measured groups could not be read, or are
	// not from the same state as the experiments. Every evaluation event of
	// the environment is published in the meantime, so both are read again
	// sooner than linkedEventsMemoryCacheTTL.
	linkedHoldoutUnreadMemoryCacheTTL = 10 * time.Second

	typeHoldoutMeasuredGroups = "HoldoutMeasuredGroups"

	// codeHoldoutLinked counts the evaluation events that only the holdout
	// rule published, and codeHoldoutGroupNotRead the ones among them that
	// were published because the measured groups could not be relied on.
	// codeHoldoutOutOfRange counts the goal events the HASH range test kept
	// off the dedicated topic.
	codeHoldoutLinked       = "Linked"
	codeHoldoutGroupNotRead = "GroupNotRead"
	codeHoldoutOutOfRange   = "OutOfRange"
)

// linkedHoldoutTargets is the part of the experiment targets that links
// events to the internal experiments of the measured holdout groups of an
// environment.
//
// No SDK sends an evaluation event for a holdout group. The subscriber
// derives the rows of an internal experiment from the evaluation events on
// the target flags of its group, so those events are published to the
// dedicated topic even when their flag has no experiment of its own.
//
// The subscriber decides what an event counts for. This rule only has to
// publish every event the subscriber writes a row for, so it is wider where
// the gateway knows less: it tests the window of the group in place of the
// windows of its internal experiments, and it publishes every event when
// the measured groups cannot be relied on.
type linkedHoldoutTargets struct {
	// groupsNotRead tells that the measured groups could not be read, or
	// are not from the same state as the experiments. Nothing is then known
	// that could leave an event out, and features and hashGoals are empty.
	groupsNotRead bool
	// features holds, by flag ID, the periods in which a measured group
	// targeted the flag.
	features map[string][]linkedHoldoutTarget
	// hashGoals holds, by goal ID, the HASH groups whose internal
	// experiments are the only experiments that have the goal.
	hashGoals map[string][]*linkedHoldoutGroup
}

// linkedHoldoutGroup is a measured group with the window in which an
// evaluation event can count for it: from its start to the stop its internal
// experiments are given. No internal experiment starts before its group.
type linkedHoldoutGroup struct {
	group   *ftproto.HoldoutGroup
	startAt int64
	stopAt  int64
}

// linkedHoldoutTarget is one period in which a group targeted a flag. A flag
// that was removed and added again has one per period.
type linkedHoldoutTarget struct {
	group   *linkedHoldoutGroup
	addedAt int64
	// removedAt is 0 while the flag is a target.
	removedAt int64
}

// linkedHoldoutMatch is how the holdout rule links an evaluation event.
type linkedHoldoutMatch int

const (
	linkedHoldoutNoMatch linkedHoldoutMatch = iota
	// linkedHoldoutGroupMatch is an event on a target flag of a measured
	// group, of a user the group measures.
	linkedHoldoutGroupMatch
	// linkedHoldoutUnreadMatch is an event published because the measured
	// groups could not be relied on.
	linkedHoldoutUnreadMatch
)

// measures reports whether the internal experiments of the group can count
// an evaluation event of the user. A HASH group measures the users in the
// holdout range and in the comparison range. Any other group has no range,
// so every user counts.
//
// The subscriber takes the holdout arm from the HOLDOUT reason of the event
// and not from the hash, so an event that carries the reason of this group
// counts whatever range the user is in. The reason only adds events: the
// ranges are tested for every other event, whatever its reason.
func (g *linkedHoldoutGroup) measures(e *eventproto.EvaluationEvent, userID string) bool {
	if g.group.AssignmentType != ftproto.HoldoutGroup_HASH {
		return true
	}
	if r := e.GetReason(); r.GetType() == ftproto.Reason_HOLDOUT && r.GetHoldoutGroupId() == g.group.Id {
		return true
	}
	return g.inRange(userID)
}

// inRange reports whether the user is in the holdout range or in the
// comparison range of a HASH group.
func (g *linkedHoldoutGroup) inRange(userID string) bool {
	return evaluation.IsHeldOut(g.group, &userproto.User{Id: userID}, nil) ||
		evaluation.IsInHoldoutComparisonRange(g.group, userID)
}

// matchEvaluation reports how the holdout rule links the evaluation event:
// its timestamp is inside the window of a measured group, its flag was a
// target of that group at that time, and the group measures its user. When
// the measured groups cannot be relied on, every event is linked. An event
// without a user ID is never linked: the subscriber derives no row from it.
func (t *linkedHoldoutTargets) matchEvaluation(e *eventproto.EvaluationEvent) linkedHoldoutMatch {
	userID := e.UserId
	if userID == "" {
		userID = e.GetUser().GetId()
	}
	if userID == "" {
		return linkedHoldoutNoMatch
	}
	if t.groupsNotRead {
		return linkedHoldoutUnreadMatch
	}
	for _, target := range t.features[e.FeatureId] {
		g := target.group
		if e.Timestamp < g.startAt || e.Timestamp >= g.stopAt {
			continue
		}
		if target.addedAt > e.Timestamp || (target.removedAt != 0 && e.Timestamp >= target.removedAt) {
			continue
		}
		if g.measures(e, userID) {
			return linkedHoldoutGroupMatch
		}
	}
	return linkedHoldoutNoMatch
}

// skipsGoal reports whether the goal event is kept off the dedicated topic:
// only internal experiments of HASH groups have its goal, and its user is in
// neither range of any of those groups, so no internal experiment can count
// it. A goal that a flag experiment has too is never skipped, because that
// experiment needs the goal events of every user. Neither is a goal event
// without a user ID.
//
// A flag experiment that is bound to one strategy of its flag does not need
// the goal events of every user, and is left out of this test: hashGoals
// holds the goal as if that experiment did not have it. This answer is then
// one of two, and linkedTargets.skipsGoal asks the bound experiment as well.
func (t *linkedHoldoutTargets) skipsGoal(e *eventproto.GoalEvent) bool {
	groups, ok := t.hashGoals[e.GoalId]
	if !ok {
		return false
	}
	userID := e.UserId
	if userID == "" {
		userID = e.GetUser().GetId()
	}
	if userID == "" {
		return false
	}
	for _, g := range groups {
		if g.inRange(userID) {
			return false
		}
	}
	return true
}

// matchHoldoutEvaluation is linkedHoldoutTargets.matchEvaluation for targets
// that may have no holdout rule.
func (t *linkedTargets) matchHoldoutEvaluation(e *eventproto.EvaluationEvent) linkedHoldoutMatch {
	if t == nil || t.holdout == nil {
		return linkedHoldoutNoMatch
	}
	return t.holdout.matchEvaluation(e)
}

// skipsHoldoutGoal is linkedHoldoutTargets.skipsGoal for targets that may
// have no holdout rule.
func (t *linkedTargets) skipsHoldoutGoal(e *eventproto.GoalEvent) bool {
	if t == nil || t.holdout == nil {
		return false
	}
	return t.holdout.skipsGoal(e)
}

// buildHoldoutTargets builds the holdout rule of an environment from its
// experiments and its measured holdout groups. It returns nil, and reads
// nothing, when the experiments include no internal experiment: an
// environment whose groups have no goals has none.
//
// The measured groups are read from the cache only. When they cannot be
// read, or are not from the same state as the experiments, the rule
// publishes every evaluation event of the environment and tests no goal. It
// never fails: the events of the environment are published without it.
func (p *LinkedEventPublisher) buildHoldoutTargets(
	environmentID string,
	experiments []*experimentproto.Experiment,
) *linkedHoldoutTargets {
	// The IDs of the internal experiments, by the ID of their group.
	internal := make(map[string][]string)
	for _, exp := range experiments {
		if exp.Kind == experimentproto.Experiment_HOLDOUT {
			internal[exp.FeatureId] = append(internal[exp.FeatureId], exp.Id)
		}
	}
	if len(internal) == 0 {
		return nil
	}
	groups := make(map[string]*linkedHoldoutGroup)
	for _, group := range p.listMeasuredHoldoutGroups(environmentID) {
		groups[group.Id] = &linkedHoldoutGroup{
			group:   group,
			startAt: group.StartAt,
			stopAt:  holdoutdomain.InternalExperimentStopAt(group),
		}
	}
	if !holdoutGroupsMatchExperiments(groups, internal) {
		p.logger.Warn("The measured holdout groups and the experiments are not from the same state",
			zap.String("environmentId", environmentID),
		)
		return &linkedHoldoutTargets{groupsNotRead: true}
	}
	t := &linkedHoldoutTargets{
		features:  make(map[string][]linkedHoldoutTarget),
		hashGoals: make(map[string][]*linkedHoldoutGroup),
	}
	for _, g := range groups {
		for _, f := range g.group.Features {
			t.features[f.FeatureId] = append(t.features[f.FeatureId], linkedHoldoutTarget{
				group:     g,
				addedAt:   f.AddedAt,
				removedAt: f.RemovedAt,
			})
		}
	}
	// A goal is tested against the ranges only when every experiment that
	// has it is the internal experiment of a HASH group.
	untested := make(map[string]struct{})
	for _, exp := range experiments {
		// The audience of a bound experiment is tested apart from the ranges.
		if isLinkedBoundExperiment(exp) {
			continue
		}
		var hashGroup *linkedHoldoutGroup
		if exp.Kind == experimentproto.Experiment_HOLDOUT {
			if g := groups[exp.FeatureId]; g.group.AssignmentType == ftproto.HoldoutGroup_HASH {
				hashGroup = g
			}
		}
		for _, goalID := range exp.GoalIds {
			switch {
			case hashGroup == nil:
				untested[goalID] = struct{}{}
			case !slices.Contains(t.hashGoals[goalID], hashGroup):
				t.hashGoals[goalID] = append(t.hashGoals[goalID], hashGroup)
			}
		}
	}
	for goalID := range untested {
		delete(t.hashGoals, goalID)
	}
	return t
}

// holdoutGroupsMatchExperiments reports whether the measured groups and the
// internal experiments are from the same state of the groups: every internal
// experiment has its group, and every internal experiment such a group names
// is among the experiments.
//
// The subscriber uses the two lists as they are only then. When a group is
// missing, which is also what the empty list written after a failed read
// gives, it reads every group from the storage. When an experiment is
// missing, it reads the experiments from the experiment service. Either
// read can return targets, stops and experiments that neither list has, so
// nothing in the lists can then leave an event out.
func holdoutGroupsMatchExperiments(groups map[string]*linkedHoldoutGroup, internal map[string][]string) bool {
	for groupID, experimentIDs := range internal {
		g, ok := groups[groupID]
		if !ok {
			return false
		}
		for _, id := range []string{g.group.ExperimentId, g.group.AnalysisExperimentId} {
			if id != "" && !slices.Contains(experimentIDs, id) {
				return false
			}
		}
	}
	return true
}

// listMeasuredHoldoutGroups reads the measured holdout groups of the
// environment from the cache the subscriber reads them from. It returns nil
// when they cannot be read.
func (p *LinkedEventPublisher) listMeasuredHoldoutGroups(environmentID string) []*ftproto.HoldoutGroup {
	groups, err := p.holdoutMeasuredGroupsRedisCache.Get(environmentID)
	if err != nil {
		cacheCounter.WithLabelValues(
			callerGatewayService, typeHoldoutMeasuredGroups, cacheLayerExternal, codeMiss,
		).Inc()
		p.logger.Warn("Failed to read the measured holdout groups",
			zap.Error(err),
			zap.String("environmentId", environmentID),
		)
		return nil
	}
	cacheCounter.WithLabelValues(
		callerGatewayService, typeHoldoutMeasuredGroups, cacheLayerExternal, codeHit,
	).Inc()
	return groups.GetHoldoutGroups()
}
