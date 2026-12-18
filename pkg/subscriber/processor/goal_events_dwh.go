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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
	"google.golang.org/protobuf/types/known/wrapperspb"

	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	ecdwh "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	ec "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	ft "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	holdoutdomain "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	dwhstorage "github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/storage/dwhstorage"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	epproto "github.com/bucketeer-io/bucketeer/v2/proto/eventpersisterdwh"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	defaultRetryGoalEventInterval = 5 * time.Minute
	minLockTTL                    = 15 * time.Second
)

type goalEvtWriter struct {
	writer                  dwhstorage.GoalEventWriter
	eventStorage            ecdwh.EventStorage
	experimentClient        ec.Client
	featureClient           ft.Client
	redisClient             redisv3.Client
	locker                  *GoalEventLocker
	cache                   cachev3.ExperimentsCache
	holdoutGroupsReader     *measuredHoldoutGroupsReader
	servingHoldoutCache     cachev3.HoldoutGroupCache
	holdoutStorage          v2hs.HoldoutStorage
	segmentUserStorage      v2fs.SegmentUserStorage
	flightgroup             singleflight.Group
	location                *time.Location
	logger                  *zap.Logger
	maxRetryGoalEventPeriod time.Duration
	retryGoalEventInterval  time.Duration
	subscriberType          string
}

// NewGoalEventWriter wraps an already-initialized data-warehouse goal-event writer and
// event storage (both built in the server) with experiment linking and goal retry logic.
//
// The holdout arguments tell the linker which users a holdout group held
// out: holdoutStorage and measuredGroupsCache give the groups whose internal
// experiments are in the experiments list, servingHoldoutCache gives the
// group that is serving, and segmentUserStorage and holdoutStorage give the
// members of a SEGMENT group.
func NewGoalEventWriter(
	ctx context.Context,
	logger *zap.Logger,
	exClient ec.Client,
	ftClient ft.Client,
	cache cachev3.ExperimentsCache,
	holdoutStorage v2hs.HoldoutStorage,
	measuredGroupsCache cachev3.HoldoutMeasuredGroupsCache,
	servingHoldoutCache cachev3.HoldoutGroupCache,
	segmentUserStorage v2fs.SegmentUserStorage,
	location *time.Location,
	redisClient redisv3.Client,
	maxRetryGoalEventPeriod time.Duration,
	retryGoalEventInterval time.Duration,
	goalWriter dwhstorage.GoalEventWriter,
	eventStorage ecdwh.EventStorage,
	subscriberType string,
) Writer {
	if retryGoalEventInterval == 0 {
		retryGoalEventInterval = defaultRetryGoalEventInterval
	}
	// Calculate lock TTL as 80% of retry interval
	lockTTL := time.Duration(float64(retryGoalEventInterval) * 0.8)

	// Ensure lock TTL is at least 15 seconds to allow time for:
	// - listExperiments() network call
	// - linkGoalEventByExperiment() query
	// - writer.AppendRows() write
	// Increased to 15s to handle server load and retry processing
	originalLockTTL := lockTTL
	if lockTTL < minLockTTL {
		lockTTL = minLockTTL
		logger.Info("Adjusted lock TTL to minimum",
			zap.Duration("original", originalLockTTL),
			zap.Duration("adjusted", lockTTL),
		)
	}

	w := &goalEvtWriter{
		writer:                  goalWriter,
		eventStorage:            eventStorage,
		experimentClient:        exClient,
		featureClient:           ftClient,
		redisClient:             redisClient,
		locker:                  NewGoalEventLocker(redisClient, lockTTL),
		cache:                   cache,
		holdoutGroupsReader:     newMeasuredHoldoutGroupsReader(holdoutStorage, measuredGroupsCache, logger),
		servingHoldoutCache:     servingHoldoutCache,
		holdoutStorage:          holdoutStorage,
		segmentUserStorage:      segmentUserStorage,
		location:                location,
		logger:                  logger,
		maxRetryGoalEventPeriod: maxRetryGoalEventPeriod,
		retryGoalEventInterval:  retryGoalEventInterval,
		subscriberType:          subscriberType,
	}
	w.StartRetryProcessor(ctx)
	return w
}

func (w *goalEvtWriter) Write(
	ctx context.Context,
	envEvents environmentEventDWHMap,
) map[string]bool {
	var goalEvents []*epproto.GoalEvent
	// rowEvents gives the ID of the goal event of a row whose ID is not the
	// ID of its event, which is every row written for a holdout group.
	rowEvents := make(map[string]string)
	fails := make(map[string]bool, len(envEvents))
	for environmentId, events := range envEvents {
		experiments, err := w.listExperiments(ctx, environmentId)
		if err != nil {
			w.logger.Error("failed to list experiments",
				zap.Error(err),
				zap.String("environmentId", environmentId),
			)
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToListExperiments).Inc()
			// Make sure to retry all the events in the next pulling
			for id := range events {
				fails[id] = true
			}
			continue
		}
		if len(experiments) == 0 {
			continue
		}
		holdouts := w.newGoalHoldoutGroups(environmentId, experiments)
		iterationExperiments := experimentdomain.FlattenIterationsAsExperiments(experiments, time.Now())
		for id, event := range events {
			switch evt := event.(type) {
			case *eventproto.GoalEvent:
				rows, acked, err := w.linkAndConvert(ctx, evt, id, environmentId, iterationExperiments, holdouts)
				if err != nil {
					if errors.Is(err, ErrExperimentNotFound) {
						// If there is nothing to link, we don't report it as an error
						subscriberHandledCounter.WithLabelValues(w.subscriberType, codeExperimentNotFound).Inc()
						continue
					}
					fails[id] = !acked
					continue
				}
				linkedToFlag := false
				for _, row := range rows {
					if row.Id == id {
						linkedToFlag = true
						continue
					}
					rowEvents[row.Id] = id
				}
				if linkedToFlag {
					subscriberHandledCounter.WithLabelValues(w.subscriberType, codeLinked).Inc()
				}
				goalEvents = append(goalEvents, rows...)
			default:
				w.logger.Error(
					"The event is an unexpected message type",
					zap.String("id", id),
					zap.String("environmentId", environmentId),
					zap.Any("goalEvent", evt),
				)
				fails[id] = false
			}
		}
	}
	// eventID returns the ID of the goal event that a row belongs to.
	eventID := func(rowID string) string {
		if id, ok := rowEvents[rowID]; ok {
			return id
		}
		return rowID
	}
	fs, err := w.writer.AppendRows(ctx, goalEvents)
	if err != nil {
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToAppendGoalEvents).Inc()
		w.logger.Error("Failed to append rows to goal_event table",
			zap.Error(err),
		)
		if len(fs) == 0 {
			for _, ge := range goalEvents {
				fails[eventID(ge.Id)] = true
			}
			return fails
		}
	}
	failedToAppendMap := make(map[string]*epproto.GoalEvent)
	for id, f := range fs {
		// To log which event has failed to append in the BigQuery, we need to find the event
		for _, ge := range goalEvents {
			if id == ge.Id {
				failedToAppendMap[id] = ge
			}
		}
		// An event is retried when one of its rows can be retried.
		fails[eventID(id)] = fails[eventID(id)] || f
	}
	w.countWrittenHoldoutRows(goalEvents, fs, func(row *epproto.GoalEvent) bool {
		_, ok := rowEvents[row.Id]
		return ok
	})
	if len(failedToAppendMap) > 0 {
		w.logger.Error("Failed to append goal events",
			zap.Any("goalEvents", failedToAppendMap),
		)
	}
	return fails
}

// countWrittenHoldoutRows counts the rows of one AppendRows call that were
// written for a holdout group: the rows isHoldoutRow names that are not in
// notWritten, the rows AppendRows reported.
func (w *goalEvtWriter) countWrittenHoldoutRows(
	rows []*epproto.GoalEvent,
	notWritten map[string]bool,
	isHoldoutRow func(row *epproto.GoalEvent) bool,
) {
	for _, row := range rows {
		if !isHoldoutRow(row) {
			continue
		}
		if _, ok := notWritten[row.Id]; ok {
			continue
		}
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeHoldoutGoalLinked).Inc()
	}
}

// linkAndConvert links a goal event that was just received and returns the
// rows to write for it. The links that have no evaluation yet are stored in
// a retry message, so the retry processor links them later; the rows of the
// other links are written now.
//
// On an error, acked tells whether the message is acknowledged: it is when
// the retry processor has the event or the event can never be written, and
// it is not when the event must be delivered again. Nothing is written for
// an event that is delivered again, so the next delivery starts from the
// same state.
func (w *goalEvtWriter) linkAndConvert(
	ctx context.Context,
	e *eventproto.GoalEvent,
	id, environmentID string,
	experiments []*exproto.Experiment,
	holdouts *goalHoldoutGroups,
) (rows []*epproto.GoalEvent, acked bool, err error) {
	result, err := w.linkGoalEventByExperiment(ctx, e, environmentID, experiments, holdouts, nil)
	if err != nil {
		return nil, false, err
	}
	rows, err = w.convToGoalEvents(e, result.linked, id, environmentID)
	if err != nil {
		w.logger.Error(
			"Failed to convert to goal event",
			zap.Error(err),
			zap.String("id", id),
			zap.String("environmentId", environmentID),
			zap.Any("goalEvent", e),
		)
		return nil, true, err
	}
	if len(result.pending) == 0 {
		return rows, true, nil
	}
	if err := w.storeRetryMessage(&retryMessage{
		GoalEvent:     e,
		EnvironmentID: environmentID,
		RetryCount:    0,
		ID:            id,
		PendingLinks:  result.pending,
	}); err != nil {
		subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToStoreRetryMessage).Inc()
		w.logger.Error("Failed to store retry message",
			zap.Error(err),
			zap.String("environmentId", environmentID),
			zap.Any("goalEvent", e),
		)
		return nil, false, err
	}
	if len(rows) == 0 {
		return nil, true, errGoalEventEvaluationNotFound
	}
	return rows, true, nil
}

// convToGoalEvents returns the goal_event rows of one goal event, one for
// each evaluation it was linked with.
func (w *goalEvtWriter) convToGoalEvents(
	e *eventproto.GoalEvent,
	linked []*linkedGoalEvaluation,
	id, environmentID string,
) ([]*epproto.GoalEvent, error) {
	events := make([]*epproto.GoalEvent, 0, len(linked))
	for _, l := range linked {
		event, err := w.convToGoalEvent(e, l, id, environmentID)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, nil
}

func (w *goalEvtWriter) convToGoalEvent(
	e *eventproto.GoalEvent,
	linked *linkedGoalEvaluation,
	id, environmentID string,
) (*epproto.GoalEvent, error) {
	var ud []byte
	if e.User != nil {
		var err error
		userData := make(map[string]string)
		if e.User.Data != nil {
			userData = e.User.Data
		}
		ud, err = json.Marshal(userData)
		if err != nil {
			return nil, err
		}
	}
	userID := getUserID(e.UserId, e.User)
	tag := e.Tag
	if tag == "" {
		// Tag is optional, so we insert none when is empty.
		tag = "none"
	}
	return &epproto.GoalEvent{
		Id:             linked.link.rowID(id),
		GoalId:         e.GoalId,
		Value:          float32(e.Value),
		UserData:       string(ud),
		UserId:         userID,
		Tag:            tag,
		SourceId:       e.SourceId.String(),
		EnvironmentId:  environmentID,
		Timestamp:      time.Unix(e.Timestamp, 0).UnixMicro(),
		FeatureId:      linked.evaluation.FeatureID,
		FeatureVersion: linked.evaluation.FeatureVersion,
		VariationId:    linked.evaluation.VariationID,
		Reason:         linked.evaluation.Reason,
	}, nil
}

// goalLink is one thing a goal event is linked to: the experiment of a flag,
// or the internal experiments of one holdout group.
//
// The internal experiments of a group have the same feature ID and version.
// They read the same goal_event rows and are told apart by their windows, so
// a goal event is linked to the group once and written once for it, however
// many of its internal experiments contain the event.
type goalLink struct {
	// key names the link in a retry message: the ID of the experiment of a
	// flag, or the ID of the holdout group.
	key string
	// holdout tells that the link is to a holdout group.
	holdout        bool
	featureID      string
	featureVersion int32
	// startAt and stopAt bound the lookup of the evaluation of the user. For
	// a holdout group they span the windows of the internal experiments
	// that contain the goal event.
	startAt int64
	stopAt  int64
	// experiment is the experiment of the flag. It is nil for a holdout
	// group.
	experiment *exproto.Experiment
}

// rowID returns the ID of the goal_event row of the link for a goal event.
func (l *goalLink) rowID(eventID string) string {
	if l.holdout {
		return holdoutGoalRowID(eventID, l.featureID)
	}
	return eventID
}

// linkedGoalEvaluation is the evaluation a goal event was linked with.
type linkedGoalEvaluation struct {
	link       *goalLink
	evaluation *ecdwh.UserEvaluation
}

// goalLinkResult is what linking one goal event gave.
type goalLinkResult struct {
	// linked are the evaluations to write the goal event with.
	linked []*linkedGoalEvaluation
	// pending are the keys of the links that have no evaluation yet and are
	// to be tried again. A link that is in neither list can never be made.
	pending []string
}

// goalLinks returns what the goal event is linked to: every experiment that
// has the goal and whose window contains the event. When pendingLinks is not
// empty, only the links it names are returned.
func (w *goalEvtWriter) goalLinks(
	event *eventproto.GoalEvent,
	experiments []*exproto.Experiment,
	pendingLinks []string,
) []*goalLink {
	// TODO: we must change the console UI not to allow creating
	// multiple experiments running at the same time,
	// using the same feature flag id and goal id
	var links []*goalLink
	groupLinks := make(map[string]*goalLink)
	linked := make(map[string]struct{})
	for _, exp := range experiments {
		if !w.findGoalID(event.GoalId, exp.GoalIds) {
			continue
		}
		key := exp.Id
		if exp.Kind == exproto.Experiment_HOLDOUT {
			key = exp.FeatureId
		}
		if len(pendingLinks) > 0 && !slices.Contains(pendingLinks, key) {
			continue
		}
		// If the goal event was issued before the experiment started running,
		// we ignore those events to avoid issues in the conversion rate
		if exp.StartAt > event.Timestamp {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeEventOlderThanExperiment).Inc()
			continue
		}
		// If the goal event was issued after the experiment ended,
		// we ignore those events to avoid issues in the conversion rate.
		// The experiment of a flag includes its stop_at. An internal
		// experiment does not: its group does not serve at stop_at, and no
		// row is derived for an evaluation at that time.
		ended := exp.StopAt < event.Timestamp
		if exp.Kind == exproto.Experiment_HOLDOUT {
			ended = exp.StopAt <= event.Timestamp
		}
		if ended {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeGoalEventIssuedAfterExperimentEnded).Inc()
			continue
		}
		if exp.Kind != exproto.Experiment_HOLDOUT {
			// Iterations of one experiment share its key: the newest one wins.
			if _, ok := linked[key]; ok {
				continue
			}
			linked[key] = struct{}{}
			links = append(links, &goalLink{
				key:            key,
				featureID:      exp.FeatureId,
				featureVersion: exp.FeatureVersion,
				startAt:        exp.StartAt,
				stopAt:         exp.StopAt,
				experiment:     exp,
			})
			continue
		}
		link, ok := groupLinks[key]
		if !ok {
			link = &goalLink{
				key:            key,
				holdout:        true,
				featureID:      exp.FeatureId,
				featureVersion: holdoutdomain.InternalExperimentFeatureVersion,
				startAt:        exp.StartAt,
				stopAt:         exp.StopAt,
			}
			groupLinks[key] = link
			links = append(links, link)
			continue
		}
		link.startAt = min(link.startAt, exp.StartAt)
		link.stopAt = max(link.stopAt, exp.StopAt)
	}
	return links
}

// linkGoalEventByExperiment links a goal event to every experiment that has
// its goal, each on its own: what happens to one link does not change
// another. It returns ErrExperimentNotFound when there is nothing to link
// to, and any other error when an evaluation could not be read, in which
// case nothing of the event is to be written.
//
// The experiment of a flag is linked through the latest evaluation of the
// user for the flag version inside the window of the experiment. When there
// is none, the link is pending, unless a holdout group held the user out of
// the flag from the start of the experiment up to the goal event: the
// evaluation events of such a user are not written for the experiment, so
// the link can never be made.
//
// An experiment that is bound to one strategy of its flag has rows for the
// users that strategy enrolled only, so a goal event is linked to it only for
// an enrolled user. A user outside the audience of the bound strategy can
// never be enrolled, and is left out before the lookup: the answer needs only
// the user ID and the experiment, and it does not change. Without it, at an
// audience of 10 percent, about 90 percent of the goal events of the goal
// would be stored and looked up again until the retry period ends. A user
// inside the audience without a row is pending like any other: the bound
// strategy may not have served the user, or the evaluation may not have
// arrived yet, and the goal event cannot tell which.
//
// A holdout group is linked through the latest row derived for the user
// under the ID of the group, inside the windows of its internal experiments.
// A user who can have no such row is left out of the group; any other user
// without a row is pending, because the row is written when the user
// evaluates a target flag.
//
// pendingLinks is empty for an event that was just received. The retry
// processor passes the links its retry message names, so that a link that
// was made, or can never be made, is not looked up again.
func (w *goalEvtWriter) linkGoalEventByExperiment(
	ctx context.Context,
	event *eventproto.GoalEvent,
	environmentID string,
	experiments []*exproto.Experiment,
	holdouts *goalHoldoutGroups,
	pendingLinks []string,
) (*goalLinkResult, error) {
	links := w.goalLinks(event, experiments, pendingLinks)
	if len(links) == 0 {
		return nil, ErrExperimentNotFound
	}
	userID := getUserID(event.UserId, event.User)
	result := &goalLinkResult{}
	for _, link := range links {
		if link.holdout && holdouts.isNeverMeasured(ctx, link.featureID, userID) {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeGoalEventNotMeasuredByHoldout).Inc()
			continue
		}
		if !link.holdout && !experimentdomain.IsInEnrollmentAudience(link.experiment, userID) {
			w.logger.Debug("Goal event of a user outside the audience of the experiment, not linking it",
				zap.String("environmentId", environmentID),
				zap.String("experimentId", link.key),
				zap.String("featureId", link.featureID),
				zap.Any("goalEvent", event),
			)
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeGoalEventOutOfAudience).Inc()
			continue
		}
		// Get the user evaluation using the experiment info
		eval, err := w.getUserEvaluation(
			ctx,
			environmentID,
			userID,
			link.featureID,
			link.featureVersion,
			link.startAt,
			link.stopAt,
		)
		if err != nil {
			if !ecdwh.IsNoResultsFound(err) {
				if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					w.logger.Error("failed to get user evaluation",
						zap.Error(err),
						zap.String("environmentId", environmentID),
						zap.Any("goalEvent", event),
					)
				}
				subscriberHandledCounter.WithLabelValues(w.subscriberType, codeFailedToGetUserEvaluation).Inc()
				return nil, err
			}
			if !link.holdout &&
				holdouts.isHeldOutOfFlag(ctx, link.featureID, userID, link.startAt, event.Timestamp) {
				w.logger.Debug("Goal event of a user held out of the flag, not linking it to the experiment",
					zap.String("environmentId", environmentID),
					zap.String("featureId", link.featureID),
					zap.Any("goalEvent", event),
				)
				subscriberHandledCounter.WithLabelValues(w.subscriberType, codeGoalEventHeldOut).Inc()
				continue
			}
			w.logger.Debug("Evaluation not found",
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("featureId", link.featureID),
				zap.Any("goalEvent", event),
			)
			code := codeUserEvaluationNotFound
			if link.holdout {
				code = codeHoldoutExposureNotFound
			}
			subscriberHandledCounter.WithLabelValues(w.subscriberType, code).Inc()
			result.pending = append(result.pending, link.key)
			continue
		}
		w.logger.Debug("Evaluation found",
			zap.String("environmentId", environmentID),
			zap.Any("goalEvent", event),
			zap.Any("evaluation", eval),
		)
		// Skip goal events older than the evaluation timestamp.
		// Because the client SDK sets the timestamps when the events are generated,
		// a goal event older than the user's latest evaluation means the client
		// sent the goal event before evaluating the user (incorrect implementation),
		// so it must be discarded instead of retried.
		if event.Timestamp < eval.Timestamp {
			subscriberHandledCounter.WithLabelValues(w.subscriberType, codeGoalEventIssuedBeforeEvaluation).Inc()
			w.logger.Debug("Goal event is older than the user's latest evaluation, discarding it",
				zap.String("environmentId", environmentID),
				zap.Any("goalEvent", event),
				zap.Any("evaluation", eval),
			)
			continue
		}
		result.linked = append(result.linked, &linkedGoalEvaluation{link: link, evaluation: eval})
	}
	return result, nil
}

func (w *goalEvtWriter) findGoalID(id string, goalIDs []string) bool {
	for _, goalID := range goalIDs {
		if id == goalID {
			return true
		}
	}
	return false
}

func (w *goalEvtWriter) listExperiments(
	ctx context.Context,
	environmentId string,
) ([]*exproto.Experiment, error) {
	experiments, err, _ := w.flightgroup.Do(
		fmt.Sprintf("%s:%s", environmentId, "listExperiments"),
		func() (interface{}, error) {
			// Get the experiment cache
			expList, err := w.cache.Get(environmentId)
			if err == nil {
				return expList.Experiments, nil
			}
			// Get the experiments from the DB
			resp, err := w.experimentClient.ListExperiments(ctx, &exproto.ListExperimentsRequest{
				// Because the evaluation and goal events may be sent with a delay
				// for many reasons from the client side, we still calculate
				// the results for two days after it stopped.
				StopAt:        time.Now().In(w.location).Add(-experimentdomain.StoppedExperimentEventWindow).Unix(),
				PageSize:      0,
				EnvironmentId: environmentId,
				Statuses: []exproto.Experiment_Status{
					exproto.Experiment_RUNNING,
					exproto.Experiment_STOPPED,
				},
				Archived: wrapperspb.Bool(false),
			})
			if err != nil {
				return nil, err
			}
			if err := ec.FillIterations(ctx, w.experimentClient, resp.Experiments, environmentId); err != nil {
				return nil, err
			}
			return resp.Experiments, nil
		},
	)
	if err != nil {
		return nil, err
	}
	return experiments.([]*exproto.Experiment), nil
}

func (w *goalEvtWriter) getUserEvaluation(
	ctx context.Context,
	environmentID, userID, featureID string,
	featureVersion int32,
	experimentStartAt, experimentEndAt int64,
) (*ecdwh.UserEvaluation, error) {
	eval, err := w.eventStorage.QueryUserEvaluation(
		ctx,
		environmentID,
		userID,
		featureID,
		featureVersion,
		time.Unix(experimentStartAt, 0),
		time.Unix(experimentEndAt, 0),
	)
	if err != nil {
		return nil, err
	}
	return eval, nil
}
