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
	"errors"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	autoopsclient "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client"
	aodomain "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	aoproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	linkedEventsMemoryCacheTTL = 1 * time.Minute
	// Bounds reloads when evictions keep arriving during a load
	linkedTargetsMaxLoadAttempts = 3
	// Detached from the request since Track publishes in the background
	linkedEventsTrackPublishTimeout = 10 * time.Second

	topicEvaluationDWH = "EvaluationDWH"
	topicEvaluationOPS = "EvaluationOPS"
	topicGoalDWH       = "GoalDWH"
	topicGoalOPS       = "GoalOPS"

	linkedTargetsExperiments  = "experiments"
	linkedTargetsAutoOpsRules = "autoOpsRules"

	typeLinkedTargets = "LinkedTargets"
	typeExperiments   = "Experiments"
	typeAutoOpsRules  = "AutoOpsRules"

	codeLoadFailed = "LoadFailed"
)

var (
	errLinkedTargetsLoadFailed = errors.New("gateway: failed to load linked targets")
	errLinkedTargetsEvicted    = errors.New("gateway: linked targets kept being evicted while loading")
	errInvalidLinkedEvent      = errors.New("gateway: invalid linked event")
)

// LinkedEventTopics holds the dedicated publishers. A nil publisher disables that topic.
type LinkedEventTopics struct {
	EvaluationDWH publisher.Publisher
	EvaluationOPS publisher.Publisher
	GoalDWH       publisher.Publisher
	GoalOPS       publisher.Publisher
}

func (t LinkedEventTopics) enabled() bool {
	return t.EvaluationDWH != nil || t.EvaluationOPS != nil || t.GoalDWH != nil || t.GoalOPS != nil
}

// LinkedEventPublisher publishes events linked to experiments or auto ops rules to dedicated topics.
// The internal experiments of the measured holdout groups are experiments too:
// the evaluation events on the target flags of a group are linked to them.
type LinkedEventPublisher struct {
	topics                          LinkedEventTopics
	experimentsRedisCache           cachev3.ExperimentsCache
	autoOpsRulesRedisCache          cachev3.AutoOpsRulesCache
	holdoutMeasuredGroupsRedisCache cachev3.HoldoutMeasuredGroupsCache
	experimentClient                experimentclient.Client
	autoOpsClient                   autoopsclient.Client
	memoryCacheTTL                  time.Duration
	mu                              sync.RWMutex
	// Keyed by environment ID and target kind
	targets map[string]*linkedTargets
	// Bumped on eviction so an in-flight load does not store a stale snapshot
	generations map[string]uint64
	flightgroup singleflight.Group
	now         func() time.Time
	logger      *zap.Logger
}

type linkedTargets struct {
	// featureID:featureVersion of the experiments that count every evaluation of their flag version,
	// or featureID:variationID of active event rate clauses
	features map[string]struct{}
	goals    map[string]struct{}
	// The holdout rule of the experiment targets. Nil when the experiments include no internal experiment.
	holdout *linkedHoldoutTargets
	// The rule of the experiments bound to one strategy of their flag. Nil when the experiments include none.
	enrollment *linkedEnrollmentTargets
	expiresAt  time.Time
}

func (t *linkedTargets) hasFeature(key string) bool {
	if t == nil {
		return false
	}
	_, ok := t.features[key]
	return ok
}

func (t *linkedTargets) hasGoal(goalID string) bool {
	if t == nil {
		return false
	}
	_, ok := t.goals[goalID]
	return ok
}

func linkedTargetsKey(environmentID, kind string) string {
	return environmentID + ":" + kind
}

// NewLinkedEventPublisher returns nil when no dedicated topic is configured.
func NewLinkedEventPublisher(
	topics LinkedEventTopics,
	redisCache cache.MultiGetCache,
	experimentClient experimentclient.Client,
	autoOpsClient autoopsclient.Client,
	logger *zap.Logger,
) *LinkedEventPublisher {
	if !topics.enabled() {
		return nil
	}
	return &LinkedEventPublisher{
		topics:                          topics,
		experimentsRedisCache:           cachev3.NewExperimentsCache(redisCache),
		autoOpsRulesRedisCache:          cachev3.NewAutoOpsRulesCache(redisCache, cachev3.NonPersistentAutoOpsRulesCacheTTL),
		holdoutMeasuredGroupsRedisCache: cachev3.NewHoldoutMeasuredGroupsCache(redisCache),
		experimentClient:                experimentClient,
		autoOpsClient:                   autoOpsClient,
		memoryCacheTTL:                  linkedEventsMemoryCacheTTL,
		targets:                         make(map[string]*linkedTargets),
		generations:                     make(map[string]uint64),
		now:                             time.Now,
		logger:                          logger.Named("linked-event-publisher"),
	}
}

// Publish publishes the events linked to experiments or auto ops rules to the dedicated topics
// and returns the errors by event ID.
func (p *LinkedEventPublisher) Publish(
	ctx context.Context,
	environmentID string,
	goals []publisher.Message,
	evaluations []publisher.Message,
) map[string]error {
	errs := make(map[string]error)
	if p.topics.GoalDWH == nil && p.topics.GoalOPS == nil {
		goals = nil
	}
	if p.topics.EvaluationDWH == nil && p.topics.EvaluationOPS == nil {
		evaluations = nil
	}
	if len(goals) == 0 && len(evaluations) == 0 {
		return errs
	}
	// Load only the targets this batch needs, so an unrelated lookup failure does not reject it
	var experiments, autoOpsRules *linkedTargets
	for _, r := range []struct {
		kind                 string
		evalTopic, goalTopic publisher.Publisher
		dst                  **linkedTargets
	}{
		{linkedTargetsExperiments, p.topics.EvaluationDWH, p.topics.GoalDWH, &experiments},
		{linkedTargetsAutoOpsRules, p.topics.EvaluationOPS, p.topics.GoalOPS, &autoOpsRules},
	} {
		needEvaluations := len(evaluations) > 0 && r.evalTopic != nil
		needGoals := len(goals) > 0 && r.goalTopic != nil
		if !needEvaluations && !needGoals {
			continue
		}
		t, err := p.getTargets(ctx, environmentID, r.kind)
		if err != nil {
			// The caller gave up on the request, so nobody waits for the result
			if !isCallerContextErr(err) {
				p.logger.Error("Failed to load linked targets",
					zap.Error(err),
					zap.String("environmentId", environmentID),
					zap.String("kind", r.kind),
				)
			}
			if needEvaluations {
				evaluations = failLoad(evaluations, errs)
			}
			if needGoals {
				goals = failLoad(goals, errs)
			}
			continue
		}
		*r.dst = t
	}
	evalDWH, evalOPS := p.linkEvaluations(experiments, autoOpsRules, environmentID, evaluations)
	goalDWH, goalOPS := p.linkGoals(experiments, autoOpsRules, environmentID, goals)
	p.publish(ctx, p.topics.EvaluationDWH, evalDWH, topicEvaluationDWH, environmentID, errs)
	p.publish(ctx, p.topics.EvaluationOPS, evalOPS, topicEvaluationOPS, environmentID, errs)
	p.publish(ctx, p.topics.GoalDWH, goalDWH, topicGoalDWH, environmentID, errs)
	p.publish(ctx, p.topics.GoalOPS, goalOPS, topicGoalOPS, environmentID, errs)
	return errs
}

// failLoad marks the events as retriable failures and drops them from the batch
func failLoad(messages []publisher.Message, errs map[string]error) []publisher.Message {
	for _, m := range messages {
		errs[m.GetId()] = errLinkedTargetsLoadFailed
	}
	linkedEventCounter.WithLabelValues(codeAll, codeLoadFailed).Add(float64(len(messages)))
	return nil
}

// linkEvaluations returns the evaluations linked to experiments (DWH) and auto ops rules (OPS).
// An evaluation is linked to experiments by the experiment of its flag or by the holdout rule.
// An experiment that is not bound to a strategy links every evaluation of its flag version.
// One that is bound links the evaluations it can count, whatever their timestamp:
// the subscriber tests the window of the experiment.
// The auto ops rules are matched apart from both.
// The enrollment rule and the holdout rule are applied only when the topic they decide for is configured.
func (p *LinkedEventPublisher) linkEvaluations(
	experiments, autoOpsRules *linkedTargets,
	environmentID string,
	evaluations []publisher.Message,
) (dwh, ops []publisher.Message) {
	var holdoutLinked, holdoutGroupNotRead, notEnrolled float64
	for _, m := range evaluations {
		e := &eventproto.EvaluationEvent{}
		if !p.unmarshalEvent(m, e, typeEvaluation, environmentID) {
			continue
		}
		key := linkedFeatureKey(e.FeatureId, e.FeatureVersion)
		if experiments.hasFeature(key) {
			dwh = append(dwh, m)
		} else if p.topics.EvaluationDWH != nil {
			if experiments.enrollsEvaluation(key, e) {
				dwh = append(dwh, m)
			} else if match := experiments.matchHoldoutEvaluation(e); match != linkedHoldoutNoMatch {
				// The holdout rule publishes the events it needs on its own
				dwh = append(dwh, m)
				holdoutLinked++
				if match == linkedHoldoutUnreadMatch {
					holdoutGroupNotRead++
				}
			} else if experiments.hasBoundExperiment(key) {
				// Kept off the topic: no experiment of the flag version can
				// count the event, and no holdout group needs it.
				notEnrolled++
			}
		}
		if autoOpsRules.hasFeature(e.FeatureId + ":" + e.VariationId) {
			ops = append(ops, m)
		}
	}
	if holdoutLinked > 0 {
		linkedHoldoutEventCounter.WithLabelValues(typeEvaluation, codeHoldoutLinked).Add(holdoutLinked)
	}
	if holdoutGroupNotRead > 0 {
		linkedHoldoutEventCounter.WithLabelValues(typeEvaluation, codeHoldoutGroupNotRead).Add(holdoutGroupNotRead)
	}
	if notEnrolled > 0 {
		linkedEnrollmentEventCounter.WithLabelValues(typeEvaluation, codeEnrollmentNotEnrolled).Add(notEnrolled)
	}
	return dwh, ops
}

// linkGoals returns the goals linked to experiments (DWH) and auto ops rules (OPS).
// A goal event is not linked to experiments when every experiment that has its goal is unable to count its user:
// an experiment bound to a strategy whose audience the user is outside,
// or the internal experiments of a holdout group that does not measure the user.
// That test is applied only when the topic it decides for is configured.
func (p *LinkedEventPublisher) linkGoals(
	experiments, autoOpsRules *linkedTargets,
	environmentID string,
	goals []publisher.Message,
) (dwh, ops []publisher.Message) {
	var holdoutOutOfRange, outOfAudience float64
	for _, m := range goals {
		e := &eventproto.GoalEvent{}
		if !p.unmarshalEvent(m, e, typeGoal, environmentID) {
			continue
		}
		if experiments.hasGoal(e.GoalId) {
			skip := linkedGoalNotSkipped
			if p.topics.GoalDWH != nil {
				skip = experiments.skipsGoal(e)
			}
			switch skip {
			case linkedGoalOutOfRange:
				holdoutOutOfRange++
			case linkedGoalOutOfAudience:
				outOfAudience++
			default:
				dwh = append(dwh, m)
			}
		}
		if autoOpsRules.hasGoal(e.GoalId) {
			ops = append(ops, m)
		}
	}
	if holdoutOutOfRange > 0 {
		linkedHoldoutEventCounter.WithLabelValues(typeGoal, codeHoldoutOutOfRange).Add(holdoutOutOfRange)
	}
	if outOfAudience > 0 {
		linkedEnrollmentEventCounter.WithLabelValues(typeGoal, codeEnrollmentOutOfAudience).Add(outOfAudience)
	}
	return dwh, ops
}

func (p *LinkedEventPublisher) publish(
	ctx context.Context,
	pub publisher.Publisher,
	messages []publisher.Message,
	topic, environmentID string,
	errs map[string]error,
) {
	if pub == nil || len(messages) == 0 {
		return
	}
	multiErrs := pub.PublishMulti(ctx, messages)
	var repeatableErrors, nonRepeatableErrors float64
	for id, err := range multiErrs {
		if errors.Is(err, publisher.ErrBadMessage) {
			nonRepeatableErrors++
		} else {
			repeatableErrors++
		}
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			p.logger.Error("Failed to publish linked event",
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("topic", topic),
				zap.String("id", id),
			)
		}
		// Prefer a retriable error when the event failed on multiple topics
		if _, ok := errs[id]; !ok || !errors.Is(err, publisher.ErrBadMessage) {
			errs[id] = err
		}
	}
	linkedEventCounter.WithLabelValues(topic, codeNonRepeatableError).Add(nonRepeatableErrors)
	linkedEventCounter.WithLabelValues(topic, codeRepeatableError).Add(repeatableErrors)
	linkedEventCounter.WithLabelValues(topic, codeOK).Add(float64(len(messages) - len(multiErrs)))
}

func (p *LinkedEventPublisher) unmarshalEvent(
	m publisher.Message,
	dst proto.Message,
	eventType, environmentID string,
) bool {
	err := errInvalidLinkedEvent
	if ev, ok := m.(*eventproto.Event); ok && ev.Event != nil {
		err = ev.Event.UnmarshalTo(dst)
	}
	if err != nil {
		p.logger.Error("Failed to unmarshal linked event",
			zap.Error(err),
			zap.String("environmentId", environmentID),
			zap.String("type", eventType),
			zap.String("id", m.GetId()),
		)
		linkedEventCounter.WithLabelValues(eventType, codeUnmarshalFailed).Inc()
		return false
	}
	return true
}

func (p *LinkedEventPublisher) getTargets(ctx context.Context, environmentID, kind string) (*linkedTargets, error) {
	key := linkedTargetsKey(environmentID, kind)
	p.mu.RLock()
	t, ok := p.targets[key]
	p.mu.RUnlock()
	if ok && p.now().Before(t.expiresAt) {
		cacheCounter.WithLabelValues(callerGatewayService, typeLinkedTargets, cacheLayerInMemory, codeHit).Inc()
		return t, nil
	}
	cacheCounter.WithLabelValues(callerGatewayService, typeLinkedTargets, cacheLayerInMemory, codeMiss).Inc()
	ch := p.flightgroup.DoChan(key, func() (interface{}, error) {
		innerCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), singleflightFetchTimeout)
		defer cancel()
		return p.loadTargets(innerCtx, environmentID, kind)
	})
	select {
	case res := <-ch:
		if res.Err != nil {
			return nil, res.Err
		}
		return res.Val.(*linkedTargets), nil
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %w", errCallerCanceled, ctx.Err())
	}
}

// Evict drops the environment's targets when its experiments, auto ops rules or holdout groups change.
func (p *LinkedEventPublisher) Evict(environmentID string) {
	kinds := []string{linkedTargetsExperiments, linkedTargetsAutoOpsRules}
	p.mu.Lock()
	for _, kind := range kinds {
		delete(p.targets, linkedTargetsKey(environmentID, kind))
	}
	p.generations[environmentID]++
	p.mu.Unlock()
	for _, kind := range kinds {
		p.flightgroup.Forget(linkedTargetsKey(environmentID, kind))
	}
}

// loadTargets builds the environment's linked targets of the kind and stores them in memory.
// When the environment is evicted while loading, it reloads so waiting callers do not get the stale targets.
func (p *LinkedEventPublisher) loadTargets(ctx context.Context, environmentID, kind string) (*linkedTargets, error) {
	for attempt := 1; ; attempt++ {
		p.mu.RLock()
		generation := p.generations[environmentID]
		p.mu.RUnlock()
		t, err := p.buildTargets(ctx, environmentID, kind)
		if err != nil {
			return nil, err
		}
		p.mu.Lock()
		evicted := p.generations[environmentID] != generation
		if evicted && attempt < linkedTargetsMaxLoadAttempts {
			p.mu.Unlock()
			continue
		}
		if !evicted {
			p.targets[linkedTargetsKey(environmentID, kind)] = t
		}
		// Drop expired entries of idle environments
		now := p.now()
		for id, entry := range p.targets {
			if !now.Before(entry.expiresAt) {
				delete(p.targets, id)
			}
		}
		p.mu.Unlock()
		if evicted {
			return nil, errLinkedTargetsEvicted
		}
		return t, nil
	}
}

func (p *LinkedEventPublisher) buildTargets(ctx context.Context, environmentID, kind string) (*linkedTargets, error) {
	t := &linkedTargets{
		features: make(map[string]struct{}),
		goals:    make(map[string]struct{}),
	}
	switch kind {
	case linkedTargetsExperiments:
		experiments, err := p.listExperiments(ctx, environmentID)
		if err != nil {
			return nil, err
		}
		iterationExperiments := experimentdomain.FlattenIterationsAsExperiments(experiments, p.now())
		for _, exp := range iterationExperiments {
			for _, goalID := range exp.GoalIds {
				t.goals[goalID] = struct{}{}
			}
			// No evaluation event carries the feature ID of an internal experiment, which is the ID of its group.
			// An experiment bound to a strategy counts only some evaluations of its flag version:
			// the enrollment rule links them.
			if exp.Kind != experimentproto.Experiment_HOLDOUT && !experimentdomain.HasEnrollment(exp) {
				t.features[linkedFeatureKey(exp.FeatureId, exp.FeatureVersion)] = struct{}{}
			}
		}
		t.holdout = p.buildHoldoutTargets(environmentID, experiments)
		t.enrollment = buildEnrollmentTargets(iterationExperiments)
	case linkedTargetsAutoOpsRules:
		rules, err := p.listAutoOpsRules(ctx, environmentID)
		if err != nil {
			return nil, err
		}
		for _, rule := range rules {
			r := &aodomain.AutoOpsRule{AutoOpsRule: rule}
			if r.IsFinished() || r.IsStopped() {
				continue
			}
			clauses, err := r.ExtractOpsEventRateClauses()
			if err != nil {
				continue
			}
			for _, clause := range clauses {
				t.features[rule.FeatureId+":"+clause.VariationId] = struct{}{}
				t.goals[clause.GoalId] = struct{}{}
			}
		}
	}
	ttl := p.memoryCacheTTL
	if t.holdout != nil && t.holdout.groupsNotRead {
		ttl = min(ttl, linkedHoldoutUnreadMemoryCacheTTL)
	}
	t.expiresAt = p.now().Add(ttl)
	return t, nil
}

func (p *LinkedEventPublisher) listExperiments(
	ctx context.Context,
	environmentID string,
) ([]*experimentproto.Experiment, error) {
	if exps, err := p.experimentsRedisCache.Get(environmentID); err == nil {
		cacheCounter.WithLabelValues(callerGatewayService, typeExperiments, cacheLayerExternal, codeHit).Inc()
		return exps.Experiments, nil
	}
	cacheCounter.WithLabelValues(callerGatewayService, typeExperiments, cacheLayerExternal, codeMiss).Inc()
	// Captured before reading so a newer snapshot from the cache refresher wins
	generation := p.now().UnixNano()
	resp, err := p.experimentClient.ListExperiments(ctx, &experimentproto.ListExperimentsRequest{
		StopAt:        p.now().Add(-experimentdomain.StoppedExperimentEventWindow).Unix(),
		PageSize:      0,
		EnvironmentId: environmentID,
		Statuses: []experimentproto.Experiment_Status{
			experimentproto.Experiment_RUNNING,
			experimentproto.Experiment_STOPPED,
		},
		Archived: &wrapperspb.BoolValue{Value: false},
	})
	if err != nil {
		return nil, err
	}
	if err := experimentclient.FillIterations(ctx, p.experimentClient, resp.Experiments, environmentID); err != nil {
		return nil, err
	}
	exps := &experimentproto.Experiments{Experiments: resp.Experiments}
	if _, err := p.experimentsRedisCache.PutIfNewer(exps, environmentID, generation); err != nil {
		p.logger.Error("Failed to cache experiments",
			zap.Error(err),
			zap.String("environmentId", environmentID),
		)
	}
	return resp.Experiments, nil
}

func (p *LinkedEventPublisher) listAutoOpsRules(
	ctx context.Context,
	environmentID string,
) ([]*aoproto.AutoOpsRule, error) {
	if rules, err := p.autoOpsRulesRedisCache.Get(environmentID); err == nil {
		cacheCounter.WithLabelValues(callerGatewayService, typeAutoOpsRules, cacheLayerExternal, codeHit).Inc()
		return rules.AutoOpsRules, nil
	}
	cacheCounter.WithLabelValues(callerGatewayService, typeAutoOpsRules, cacheLayerExternal, codeMiss).Inc()
	generation := p.now().UnixNano()
	resp, err := p.autoOpsClient.ListAutoOpsRules(ctx, &aoproto.ListAutoOpsRulesRequest{
		PageSize:      0,
		EnvironmentId: environmentID,
	})
	if err != nil {
		return nil, err
	}
	rules := &aoproto.AutoOpsRules{AutoOpsRules: resp.AutoOpsRules}
	if _, err := p.autoOpsRulesRedisCache.PutIfNewer(rules, environmentID, generation); err != nil {
		p.logger.Error("Failed to cache auto ops rules",
			zap.Error(err),
			zap.String("environmentId", environmentID),
		)
	}
	return resp.AutoOpsRules, nil
}

// excludeFailed drops the events that failed on the dedicated topics, so a retry does not publish them twice
func excludeFailed[T any](messages []publisher.Message, failed map[string]T) []publisher.Message {
	result := make([]publisher.Message, 0, len(messages))
	for _, m := range messages {
		if _, ok := failed[m.GetId()]; !ok {
			result = append(result, m)
		}
	}
	return result
}
