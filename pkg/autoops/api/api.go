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
	"sort"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountclient "github.com/bucketeer-io/bucketeer/v2/pkg/account/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	authclient "github.com/bucketeer-io/bucketeer/v2/pkg/auth/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/autoops/domain"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experiment/stopper"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	v2os "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	"github.com/bucketeer-io/bucketeer/v2/pkg/role"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

type options struct {
	logger *zap.Logger
}

type Option func(*options)

func WithLogger(l *zap.Logger) Option {
	return func(opts *options) {
		opts.logger = l
	}
}

type AutoOpsService struct {
	dbClient        database.Client
	opsCountStorage v2os.OpsCountStorage
	autoOpsStorage  v2as.AutoOpsRuleStorage
	prStorage       v2as.ProgressiveRolloutStorage
	featureStorage  v2fs.FeatureStorage
	// experimentStorage is read in the transactions that write a schedule,
	// to check the schedule against the experiments of its flag.
	experimentStorage v2es.ExperimentStorage
	featureClient     featureclient.Client
	experimentClient  experimentclient.Client
	accountClient     accountclient.Client
	authClient        authclient.Client
	publisher         publisher.Publisher
	opts              *options
	logger            *zap.Logger
}

func NewAutoOpsService(
	dbClient database.Client,
	autoOpsStorage v2as.AutoOpsRuleStorage,
	prStorage v2as.ProgressiveRolloutStorage,
	opsCountStorage v2os.OpsCountStorage,
	featureStorage v2fs.FeatureStorage,
	experimentStorage v2es.ExperimentStorage,
	featureClient featureclient.Client,
	experimentClient experimentclient.Client,
	accountClient accountclient.Client,
	authClient authclient.Client,
	publisher publisher.Publisher,
	opts ...Option,
) *AutoOpsService {
	dopts := &options{
		logger: zap.NewNop(),
	}
	for _, opt := range opts {
		opt(dopts)
	}
	return &AutoOpsService{
		dbClient:          dbClient,
		opsCountStorage:   opsCountStorage,
		featureStorage:    featureStorage,
		experimentStorage: experimentStorage,
		autoOpsStorage:    autoOpsStorage,
		prStorage:         prStorage,
		featureClient:     featureClient,
		experimentClient:  experimentClient,
		accountClient:     accountClient,
		authClient:        authClient,
		publisher:         publisher,
		opts:              dopts,
		logger:            dopts.logger.Named("api"),
	}
}

func (s *AutoOpsService) Register(server *grpc.Server) {
	autoopsproto.RegisterAutoOpsServiceServer(server, s)
}

func (s *AutoOpsService) CreateAutoOpsRule(
	ctx context.Context,
	req *autoopsproto.CreateAutoOpsRuleRequest,
) (*autoopsproto.CreateAutoOpsRuleResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}

	if err := s.validateCreateAutoOpsRuleRequest(ctx, req); err != nil {
		return nil, err
	}
	autoOpsRule, err := domain.NewAutoOpsRule(
		req.FeatureId,
		req.OpsType,
		req.OpsEventRateClauses,
		req.DatetimeClauses,
	)
	if err != nil {
		s.logger.Error(
			"Failed to create a new autoOpsRule",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	opsEventRateClauses, err := autoOpsRule.ExtractOpsEventRateClauses()
	if err != nil {
		s.logger.Error(
			"Failed to extract opsEventRateClauses",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	for _, c := range opsEventRateClauses {
		exist, err := s.existGoal(ctx, req.EnvironmentId, c.GoalId)
		if err != nil {
			return nil, api.NewGRPCStatus(err).Err()
		}
		if !exist {
			s.logger.Error(
				"Goal does not exist",
				log.FieldsFromIncomingContext(ctx).AddFields(zap.String("environmentId", req.EnvironmentId))...,
			)
			return nil, statusOpsEventRateClauseGoalNotFound.Err()
		}
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		if err := s.checkScheduleAgainstExperiments(contextWithTx, autoOpsRule, req.EnvironmentId); err != nil {
			return err
		}
		var err error
		event, err = domainevent.NewEvent(
			editor,
			eventproto.Event_AUTOOPS_RULE,
			autoOpsRule.Id,
			eventproto.Event_AUTOOPS_RULE_CREATED,
			&eventproto.AutoOpsRuleCreatedEvent{
				FeatureId: autoOpsRule.FeatureId,
				OpsType:   autoOpsRule.OpsType,
				Clauses:   autoOpsRule.Clauses,
				CreatedAt: autoOpsRule.CreatedAt,
				UpdatedAt: autoOpsRule.UpdatedAt,
				OpsStatus: autoOpsRule.AutoOpsStatus,
			},
			req.EnvironmentId,
			autoOpsRule.AutoOpsRule,
			nil,
		)
		if err != nil {
			return err
		}
		return s.autoOpsStorage.CreateAutoOpsRule(contextWithTx, autoOpsRule, req.EnvironmentId)
	})
	if err != nil {
		if errors.Is(err, v2as.ErrAutoOpsRuleAlreadyExists) {
			return nil, statusAlreadyExists.Err()
		}
		if errors.Is(err, statusScheduleBeforeExperimentStop.Err()) {
			return nil, statusScheduleBeforeExperimentStop.Err()
		}
		s.logger.Error(
			"Failed to create autoOps",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &autoopsproto.CreateAutoOpsRuleResponse{
		AutoOpsRule: autoOpsRule.AutoOpsRule,
	}, nil
}

func (s *AutoOpsService) validateCreateAutoOpsRuleRequest(
	ctx context.Context,
	req *autoopsproto.CreateAutoOpsRuleRequest,
) error {
	if req.FeatureId == "" {
		return statusFeatureIDRequired.Err()
	}
	if len(req.OpsEventRateClauses) == 0 &&
		len(req.DatetimeClauses) == 0 {
		return statusClauseRequired.Err()
	}
	if req.OpsType == autoopsproto.OpsType_TYPE_UNKNOWN {
		return statusIncompatibleOpsType.Err()
	}
	if req.OpsType == autoopsproto.OpsType_EVENT_RATE {
		if len(req.OpsEventRateClauses) == 0 {
			return statusClauseRequiredForEventRate.Err()
		}
		if len(req.DatetimeClauses) > 0 {
			return statusIncompatibleOpsType.Err()
		}
	}
	if req.OpsType == autoopsproto.OpsType_SCHEDULE {
		if len(req.DatetimeClauses) == 0 {
			return statusClauseRequiredForDateTime.Err()
		}
		if len(req.OpsEventRateClauses) > 0 {
			return statusIncompatibleOpsType.Err()
		}
	}
	if err := s.validateOpsEventRateClauses(req.OpsEventRateClauses); err != nil {
		return err
	}
	if err := s.validateDatetimeClauses(req.DatetimeClauses); err != nil {
		return err
	}
	return nil
}

func (s *AutoOpsService) validateOpsEventRateClauses(
	clauses []*autoopsproto.OpsEventRateClause,
) error {
	for _, c := range clauses {
		if err := s.validateOpsEventRateClause(c); err != nil {
			return err
		}
	}
	return nil
}

func (s *AutoOpsService) validateOpsEventRateClause(
	clause *autoopsproto.OpsEventRateClause,
) error {
	if clause.VariationId == "" {
		return statusOpsEventRateClauseVariationIDRequired.Err()
	}
	if clause.GoalId == "" {
		return statusOpsEventRateClauseGoalIDRequired.Err()
	}
	if clause.MinCount <= 0 {
		return statusOpsEventRateClauseMinCountRequired.Err()
	}
	if clause.ThreadsholdRate > 1 || clause.ThreadsholdRate <= 0 {
		return statusOpsEventRateClauseInvalidThredshold.Err()
	}
	if clause.ActionType == autoopsproto.ActionType_UNKNOWN || clause.ActionType == autoopsproto.ActionType_ENABLE {
		return statusIncompatibleOpsType.Err()
	}
	return nil
}

// normalizedDaysOfWeekKey returns a canonical string for DaysOfWeek
// by sorting and deduplicating so that [5,1] and [1,5] produce the same key.
func normalizedDaysOfWeekKey(days []int32) string {
	if len(days) == 0 {
		return ""
	}
	sorted := make([]int, len(days))
	for i, d := range days {
		sorted[i] = int(d)
	}
	sort.Ints(sorted)
	// Deduplicate consecutive equal days
	deduped := sorted[:1]
	for _, d := range sorted[1:] {
		if d != deduped[len(deduped)-1] {
			deduped = append(deduped, d)
		}
	}
	strs := make([]string, len(deduped))
	for i, d := range deduped {
		strs[i] = strconv.Itoa(d)
	}
	return strings.Join(strs, ",")
}

func checkScheduleTypeHomogeneity(clauses []*autoopsproto.DatetimeClause) error {
	var hasRecurring, hasOneTime bool
	for _, c := range clauses {
		if domain.IsRecurring(c) {
			hasRecurring = true
		} else {
			hasOneTime = true
		}
	}
	if hasRecurring && hasOneTime {
		return statusCannotMixRecurringAndOneTime.Err()
	}
	return nil
}

func (s *AutoOpsService) validateDatetimeClauses(
	clauses []*autoopsproto.DatetimeClause,
) error {
	for _, c := range clauses {
		if c == nil {
			return statusDatetimeClauseRequired.Err()
		}
	}
	if err := checkScheduleTypeHomogeneity(clauses); err != nil {
		return err
	}

	type clauseKey struct {
		time      int64
		frequency autoopsproto.RecurrenceRule_Frequency
		daysKey   string
	}

	seen := make(map[clauseKey]struct{})

	for _, clause := range clauses {
		if err := s.validateDatetimeClause(clause); err != nil {
			return err
		}

		var key clauseKey
		if domain.IsRecurring(clause) {
			var recurrenceKey string
			switch clause.Recurrence.Frequency {
			case autoopsproto.RecurrenceRule_WEEKLY:
				recurrenceKey = normalizedDaysOfWeekKey(clause.Recurrence.DaysOfWeek)
			case autoopsproto.RecurrenceRule_MONTHLY:
				recurrenceKey = strconv.Itoa(int(clause.Recurrence.DayOfMonth))
			}
			key = clauseKey{
				time:      clause.Time,
				frequency: clause.Recurrence.Frequency,
				daysKey:   recurrenceKey,
			}
		} else {
			key = clauseKey{time: clause.Time}
		}

		if _, ok := seen[key]; ok {
			return statusDatetimeClauseDuplicateTime.Err()
		}
		seen[key] = struct{}{}
	}
	return nil
}

func (s *AutoOpsService) validateDatetimeClause(
	clause *autoopsproto.DatetimeClause,
) error {
	if domain.IsRecurring(clause) {
		if err := s.validateRecurrenceRule(clause.Recurrence); err != nil {
			return err
		}
		if clause.Time < 0 || clause.Time >= domain.SecondsPerDay {
			return statusDatetimeClauseInvalidTimeOfDay.Err()
		}
	} else {
		if clause.Time <= time.Now().Unix() {
			return statusDatetimeClauseInvalidTime.Err()
		}
	}
	if clause.ActionType == autoopsproto.ActionType_UNKNOWN {
		return statusIncompatibleOpsType.Err()
	}
	return nil
}

func (s *AutoOpsService) validateRecurrenceRule(
	recurrence *autoopsproto.RecurrenceRule,
) error {
	if recurrence == nil {
		return nil
	}

	if recurrence.Frequency == autoopsproto.RecurrenceRule_FREQUENCY_UNSPECIFIED {
		return statusInvalidRecurrenceFrequency.Err()
	}

	if recurrence.Frequency == autoopsproto.RecurrenceRule_ONCE {
		return nil
	}

	if recurrence.Timezone == "" {
		return statusRecurrenceTimezoneRequired.Err()
	}
	if _, err := time.LoadLocation(recurrence.Timezone); err != nil {
		return statusInvalidRecurrenceTimezone.Err()
	}

	if recurrence.StartDate == 0 {
		return statusRecurrenceStartDateRequired.Err()
	}

	if recurrence.EndDate > 0 && recurrence.EndDate <= recurrence.StartDate {
		return statusRecurrenceEndDateMustBeAfterStart.Err()
	}

	if recurrence.MaxOccurrences < 0 {
		return statusRecurrenceMaxOccurrencesInvalid.Err()
	}

	switch recurrence.Frequency {
	case autoopsproto.RecurrenceRule_WEEKLY:
		if len(recurrence.DaysOfWeek) == 0 {
			return statusRecurrenceDaysOfWeekRequired.Err()
		}
		for _, day := range recurrence.DaysOfWeek {
			if day < domain.MinDayOfWeek || day > domain.MaxDayOfWeek {
				return statusRecurrenceDaysOfWeekInvalid.Err()
			}
		}
	case autoopsproto.RecurrenceRule_MONTHLY:
		if recurrence.DayOfMonth < domain.MinDayOfMonth || recurrence.DayOfMonth > domain.MaxDayOfMonth {
			return statusRecurrenceDayOfMonthInvalid.Err()
		}
	case autoopsproto.RecurrenceRule_DAILY:
		// No additional fields to validate for daily.
	default:
		return statusInvalidRecurrenceFrequency.Err()
	}

	return nil
}

func (s *AutoOpsService) StopAutoOpsRule(
	ctx context.Context,
	req *autoopsproto.StopAutoOpsRuleRequest,
) (*autoopsproto.StopAutoOpsRuleResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}

	if err := validateStopAutoOpsRuleRequest(req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		autoOpsRule, err := s.autoOpsStorage.GetAutoOpsRule(contextWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		if autoOpsRule.IsFinished() {
			return statusAutoOpsRuleFinished.Err()
		}
		stopStatus := autoopsproto.AutoOpsStatus_STOPPED
		updated, err := autoOpsRule.Update(&stopStatus, nil, nil)
		if err != nil {
			return err
		}
		event, err = domainevent.NewEvent(
			editor,
			eventproto.Event_AUTOOPS_RULE,
			autoOpsRule.Id,
			eventproto.Event_AUTOOPS_RULE_OPS_STATUS_CHANGED,
			&eventproto.AutoOpsRuleOpsStatusChangedEvent{
				OpsStatus: stopStatus,
			},
			req.EnvironmentId,
			autoOpsRule,
			autoOpsRule,
		)
		if err != nil {
			return err
		}
		return s.autoOpsStorage.UpdateAutoOpsRule(contextWithTx, updated, req.EnvironmentId)
	})

	if err != nil {
		return nil, err
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &autoopsproto.StopAutoOpsRuleResponse{}, nil
}

func validateStopAutoOpsRuleRequest(req *autoopsproto.StopAutoOpsRuleRequest) error {
	if req.Id == "" {
		return statusAutoOpsRuleIDRequired.Err()
	}
	return nil
}

func (s *AutoOpsService) DeleteAutoOpsRule(
	ctx context.Context,
	req *autoopsproto.DeleteAutoOpsRuleRequest,
) (*autoopsproto.DeleteAutoOpsRuleResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := validateDeleteAutoOpsRuleRequest(req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		autoOpsRule, err := s.autoOpsStorage.GetAutoOpsRule(contextWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		autoOpsRule.SetDeleted()
		event, err = domainevent.NewEvent(
			editor,
			eventproto.Event_AUTOOPS_RULE,
			autoOpsRule.Id,
			eventproto.Event_AUTOOPS_RULE_DELETED,
			&eventproto.AutoOpsRuleDeletedEvent{},
			req.EnvironmentId,
			nil,                     // Current state: entity no longer exists
			autoOpsRule.AutoOpsRule, // Previous state: what was deleted
		)
		if err != nil {
			return err
		}
		return s.autoOpsStorage.UpdateAutoOpsRule(contextWithTx, autoOpsRule, req.EnvironmentId)
	})
	if err != nil {
		if errors.Is(err, v2as.ErrAutoOpsRuleNotFound) || errors.Is(err, v2as.ErrAutoOpsRuleUnexpectedAffectedRows) {
			return nil, statusAutoOpsRuleNotFound.Err()
		}
		s.logger.Error(
			"Failed to delete autoOpsRule",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &autoopsproto.DeleteAutoOpsRuleResponse{}, nil
}

func validateDeleteAutoOpsRuleRequest(req *autoopsproto.DeleteAutoOpsRuleRequest) error {
	if req.Id == "" {
		return statusAutoOpsRuleIDRequired.Err()
	}
	return nil
}

func (s *AutoOpsService) UpdateAutoOpsRule(
	ctx context.Context,
	req *autoopsproto.UpdateAutoOpsRuleRequest,
) (*autoopsproto.UpdateAutoOpsRuleResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}

	if err := s.validateUpdateAutoOpsRuleRequest(req); err != nil {
		return nil, err
	}
	for _, c := range req.OpsEventRateClauseChanges {
		if c.ChangeType == autoopsproto.ChangeType_DELETE {
			continue
		}
		goal, err := s.getGoal(ctx, req.EnvironmentId, c.Clause.GoalId)
		if err != nil {
			return nil, err
		}
		if goal == nil || goal.ConnectionType != experimentproto.Goal_OPERATION {
			s.logger.Error(
				"Goal does not exist",
				log.FieldsFromIncomingContext(ctx).AddFields(zap.String("environmentId", req.EnvironmentId))...,
			)
			return nil, statusOpsEventRateClauseGoalNotFound.Err()
		}
	}
	flagID, lockFlag, err := s.flagOfScheduleUpdate(ctx, req)
	if err != nil {
		return nil, err
	}
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		var experiments []*experimentproto.Experiment
		if lockFlag {
			var err error
			experiments, err = s.lockFlagAndListExperiments(contextWithTx, flagID, req.EnvironmentId)
			if err != nil {
				return err
			}
		}
		autoOpsRule, err := s.autoOpsStorage.GetAutoOpsRule(contextWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}

		if autoOpsRule.IsFinished() || autoOpsRule.IsStopped() {
			return statusAutoOpsRuleCompleted.Err()
		}
		if autoOpsRule.OpsType == autoopsproto.OpsType_SCHEDULE {
			if len(req.OpsEventRateClauseChanges) > 0 {
				return statusIncompatibleOpsType.Err()
			}
			extractDateTimeClauses, _ := autoOpsRule.ExtractDatetimeClauses()
			for _, deleteClause := range req.DatetimeClauseChanges {
				if deleteClause.ChangeType == autoopsproto.ChangeType_DELETE {
					delete(extractDateTimeClauses, deleteClause.Id)
				}
			}

			type updateClauseKey struct {
				time    int64
				daysKey string
			}
			buildKey := func(c *autoopsproto.DatetimeClause) updateClauseKey {
				k := updateClauseKey{
					time: c.Time,
				}
				if domain.IsRecurring(c) {
					var recurrenceKey string
					switch c.Recurrence.Frequency {
					case autoopsproto.RecurrenceRule_WEEKLY:
						recurrenceKey = normalizedDaysOfWeekKey(c.Recurrence.DaysOfWeek)
					case autoopsproto.RecurrenceRule_MONTHLY:
						recurrenceKey = strconv.Itoa(int(c.Recurrence.DayOfMonth))
					}
					k.daysKey = fmt.Sprintf("%d-%s", c.Recurrence.Frequency, recurrenceKey)
				}
				return k
			}

			existingKeys := make(map[updateClauseKey]string)
			for id, c := range extractDateTimeClauses {
				existingKeys[buildKey(c)] = id
			}

			for _, c := range req.DatetimeClauseChanges {
				if c.Clause != nil && c.ChangeType != autoopsproto.ChangeType_DELETE {
					k := buildKey(c.Clause)
					if existingID, ok := existingKeys[k]; ok {
						if c.ChangeType == autoopsproto.ChangeType_UPDATE && existingID == c.Id {
							continue
						}
						return statusDatetimeClauseDuplicateTime.Err()
					}
				}
			}

			// Collect the resulting clause set and check for mixed types.
			// Start with existing clauses (deletes already removed),
			// replace updated ones, then append creates.
			updatedIDs := make(map[string]*autoopsproto.DatetimeClause)
			var createdClauses []*autoopsproto.DatetimeClause
			for _, c := range req.DatetimeClauseChanges {
				if c.Clause == nil {
					continue
				}
				switch c.ChangeType {
				case autoopsproto.ChangeType_UPDATE:
					updatedIDs[c.Id] = c.Clause
				case autoopsproto.ChangeType_CREATE:
					createdClauses = append(createdClauses, c.Clause)
				}
			}
			var allResultClauses []*autoopsproto.DatetimeClause
			for id, c := range extractDateTimeClauses {
				if updated, ok := updatedIDs[id]; ok {
					allResultClauses = append(allResultClauses, updated)
				} else {
					allResultClauses = append(allResultClauses, c)
				}
			}
			allResultClauses = append(allResultClauses, createdClauses...)
			if err := checkScheduleTypeHomogeneity(allResultClauses); err != nil {
				return err
			}
		}

		if autoOpsRule.OpsType == autoopsproto.OpsType_EVENT_RATE {
			if len(req.DatetimeClauseChanges) > 0 {
				return statusIncompatibleOpsType.Err()
			}
		}

		updated, err := autoOpsRule.Update(nil, req.OpsEventRateClauseChanges, req.DatetimeClauseChanges)
		if err != nil {
			return err
		}
		if err := s.checkUpdatedScheduleAgainstExperiments(
			ctx, req, updated, req.EnvironmentId, experiments,
		); err != nil {
			return err
		}

		event, err = domainevent.NewEvent(
			editor,
			eventproto.Event_AUTOOPS_RULE,
			updated.Id,
			eventproto.Event_AUTOOPS_RULE_CREATED,
			&eventproto.AutoOpsRuleUpdatedEvent{
				Id:                        req.Id,
				OpsEventRateClauseChanges: req.OpsEventRateClauseChanges,
				DatetimeClauseChanges:     req.DatetimeClauseChanges,
			},
			req.EnvironmentId,
			updated,
			autoOpsRule,
		)
		if err != nil {
			return err
		}
		return s.autoOpsStorage.UpdateAutoOpsRule(contextWithTx, updated, req.EnvironmentId)
	})
	if err != nil {
		return nil, s.returnUpdateAutoOpsRuleError(ctx, req, err)
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &autoopsproto.UpdateAutoOpsRuleResponse{}, nil
}

func (s *AutoOpsService) returnUpdateAutoOpsRuleError(
	ctx context.Context,
	req *autoopsproto.UpdateAutoOpsRuleRequest,
	err error,
) error {
	if errors.Is(err, v2as.ErrAutoOpsRuleNotFound) || errors.Is(err, v2as.ErrAutoOpsRuleUnexpectedAffectedRows) {
		return statusAutoOpsRuleNotFound.Err()
	}
	if code := status.Code(err); code == codes.InvalidArgument || code == codes.FailedPrecondition {
		return err
	}
	s.logger.Error(
		"Failed to update autoOpsRule",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
			zap.String("environmentId", req.EnvironmentId),
		)...,
	)
	return api.NewGRPCStatus(err).Err()
}

func (s *AutoOpsService) validateUpdateAutoOpsRuleRequest(
	req *autoopsproto.UpdateAutoOpsRuleRequest,
) error {
	if req.Id == "" {
		return statusAutoOpsRuleIDRequired.Err()
	}
	for _, c := range req.OpsEventRateClauseChanges {
		if c.Id == "" && c.ChangeType == autoopsproto.ChangeType_DELETE {
			return statusClauseIDRequired.Err()
		}
		if c.ChangeType != autoopsproto.ChangeType_DELETE && c.Clause == nil {
			return statusOpsEventRateClauseRequired.Err()
		}
		if err := s.validateOpsEventRateClause(c.Clause); err != nil {
			return err
		}
	}

	var checkDatetimeClauses []*autoopsproto.DatetimeClause
	for _, c := range req.DatetimeClauseChanges {
		if c.Id == "" && c.ChangeType == autoopsproto.ChangeType_DELETE {
			return statusClauseIDRequired.Err()
		}
		if c.ChangeType != autoopsproto.ChangeType_DELETE && c.Clause == nil {
			return statusDatetimeClauseRequired.Err()
		}
		if c.ChangeType != autoopsproto.ChangeType_DELETE {
			checkDatetimeClauses = append(checkDatetimeClauses, c.Clause)
		}
	}
	if err := s.validateDatetimeClauses(checkDatetimeClauses); err != nil {
		return err
	}

	return nil
}

func (s *AutoOpsService) GetAutoOpsRule(
	ctx context.Context,
	req *autoopsproto.GetAutoOpsRuleRequest,
) (*autoopsproto.GetAutoOpsRuleResponse, error) {
	_, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := s.validateGetAutoOpsRuleRequest(req); err != nil {
		return nil, err
	}
	autoOpsRule, err := s.autoOpsStorage.GetAutoOpsRule(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		if errors.Is(err, v2as.ErrAutoOpsRuleNotFound) {
			return nil, statusAutoOpsRuleNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	if autoOpsRule.Deleted {
		return nil, statusAutoOpsRuleAlreadyDeleted.Err()
	}
	return &autoopsproto.GetAutoOpsRuleResponse{
		AutoOpsRule: autoOpsRule.AutoOpsRule,
	}, nil
}

// validateListPagination checks the page_size and cursor of a list request.
// Both become the LIMIT and OFFSET of the list query, which the database
// rejects when negative, so a negative page size or a cursor that is not a
// non-negative integer is reported as an invalid argument.
func validateListPagination(pageSize int64, cursor string) error {
	if pageSize < 0 {
		return statusInvalidPageSize.Err()
	}
	if cursor == "" {
		return nil
	}
	if offset, err := strconv.Atoi(cursor); err != nil || offset < 0 {
		return statusInvalidCursor.Err()
	}
	return nil
}

func (s *AutoOpsService) validateGetAutoOpsRuleRequest(
	req *autoopsproto.GetAutoOpsRuleRequest,
) error {
	if req.Id == "" {
		return statusAutoOpsRuleIDRequired.Err()
	}
	return nil
}

func (s *AutoOpsService) ListAutoOpsRules(
	ctx context.Context,
	req *autoopsproto.ListAutoOpsRulesRequest,
) (*autoopsproto.ListAutoOpsRulesResponse, error) {
	_, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	autoOpsRules, cursor, err := s.listAutoOpsRules(
		ctx,
		req.PageSize,
		req.Cursor,
		req.FeatureIds,
		req.EnvironmentId,
	)
	if err != nil {
		return nil, err
	}
	return &autoopsproto.ListAutoOpsRulesResponse{
		AutoOpsRules: autoOpsRules,
		Cursor:       cursor,
	}, nil
}

func (s *AutoOpsService) listAutoOpsRules(
	ctx context.Context,
	pageSize int64,
	cursor string,
	featureIds []string,
	environmentId string,
) ([]*autoopsproto.AutoOpsRule, string, error) {
	autoOpsRules, nextCursor, err := s.autoOpsStorage.ListAutoOpsRules(
		ctx,
		v2as.ListAutoOpsRulesParams{
			EnvironmentID: environmentId,
			FeatureIDs:    featureIds,
			PageSize:      int(pageSize),
			Cursor:        cursor,
		},
	)
	if err != nil {
		if errors.Is(err, v2as.ErrInvalidCursor) {
			return nil, "", statusInvalidCursor.Err()
		}
		s.logger.Error(
			"Failed to list autoOpsRules",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
			)...,
		)
		return nil, "", api.NewGRPCStatus(err).Err()
	}
	return autoOpsRules, strconv.Itoa(nextCursor), nil
}

func (s *AutoOpsService) ExecuteAutoOps(
	ctx context.Context,
	req *autoopsproto.ExecuteAutoOpsRequest,
) (*autoopsproto.ExecuteAutoOpsResponse, error) {
	editor, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_EDITOR,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}

	if err := s.validateExecuteAutoOpsRequest(req); err != nil {
		return nil, err
	}
	// The rule is read here, before the transaction, for the ID of its flag,
	// which never changes: the transaction locks the flag before it reads
	// the rule.
	flagID, triggered, err := s.checkIfHasAlreadyTriggered(ctx, req.Id, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if triggered {
		return &autoopsproto.ExecuteAutoOpsResponse{AlreadyTriggered: true}, nil
	}

	// featureEvent is nil when the flag was already in the requested state.
	// event is nil when the rule row was not updated (no rows affected).
	var event, featureEvent *eventproto.Event
	// endedMeanwhile is set when the rule was finished, stopped or deleted
	// after it was read above.
	var endedMeanwhile bool
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		// The lock of the flag is the first read of the transaction, and the
		// rule is read under it.
		//
		// The execution writes the whole flag row and all the clauses of the
		// rule. A locking read returns the latest committed flag, so the save
		// of the flag cannot drop a variation that a concurrent request added
		// and enrolled in a holdout. An update of a schedule holds the same
		// lock, so the rule read here has the clauses of every update that
		// was committed, and the save of the rule cannot write back a clause
		// that an update moved out of the way of an experiment. A rule read
		// before the lock could be older than such an update.
		feature, err := s.featureStorage.GetFeatureForUpdate(contextWithTx, flagID, req.EnvironmentId)
		if err != nil {
			return err
		}
		autoOpsRule, err := s.autoOpsStorage.GetAutoOpsRule(contextWithTx, req.Id, req.EnvironmentId)
		if err != nil {
			return err
		}
		// A rule that ended in the meantime is not executed. Executing it
		// would change the flag, and put the rule back to running, after an
		// experiment was accepted because the rule had ended.
		if hasEnded(autoOpsRule) {
			endedMeanwhile = true
			return nil
		}

		var executeClause *autoopsproto.Clause
		for _, c := range autoOpsRule.Clauses {
			if c.Id == req.ClauseId {
				executeClause = c
				break
			}
		}
		// Check if the clause exists
		if executeClause == nil {
			return statusClauseNotFound.Err()
		}
		// Check if the clause is already executed
		if executeClause.ExecutedAt != 0 {
			return statusClauseAlreadyExecuted.Err()
		}
		// Stop the running progressive rollout if the operation type is disable
		if executeClause.ActionType == autoopsproto.ActionType_DISABLE {
			if err := s.stopProgressiveRollout(
				contextWithTx,
				req.EnvironmentId,
				autoOpsRule,
			); err != nil {
				return err
			}
		}
		featureEvent, err = executeAutoOpsRuleOperation(
			contextWithTx,
			s.featureStorage,
			req.EnvironmentId,
			executeClause.ActionType,
			feature,
			editor,
		)
		if err != nil {
			s.logger.Error(
				"Failed to execute auto ops rule operation",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentId", req.EnvironmentId),
					zap.String("autoOpsRuleId", autoOpsRule.Id),
					zap.String("featureId", autoOpsRule.FeatureId),
				)...,
			)
			return err
		}
		now := time.Now()
		if executeClause.IsRecurring {
			if err := autoOpsRule.AdvanceRecurringClause(req.ClauseId, now); err != nil {
				return err
			}
		} else {
			executeClause.ExecutedAt = now.Unix()
		}

		opsStatus := autoopsproto.AutoOpsStatus_RUNNING
		if autoOpsRule.AllClausesFinished() {
			opsStatus = autoopsproto.AutoOpsStatus_FINISHED
		}

		updated, err := autoOpsRule.Update(&opsStatus, nil, nil)
		if err != nil {
			return err
		}
		if err = s.autoOpsStorage.UpdateAutoOpsRule(contextWithTx, updated, req.EnvironmentId); err != nil {
			if errors.Is(err, v2as.ErrAutoOpsRuleUnexpectedAffectedRows) {
				s.logger.Warn(
					"No rows were affected",
					log.FieldsFromIncomingContext(ctx).AddFields(
						zap.Error(err),
						zap.String("id", req.Id),
						zap.String("environmentId", req.EnvironmentId),
					)...,
				)
				return nil
			}
			return err
		}
		event, err = domainevent.NewEvent(
			editor,
			eventproto.Event_AUTOOPS_RULE,
			autoOpsRule.Id,
			eventproto.Event_AUTOOPS_RULE_OPS_STATUS_CHANGED,
			&eventproto.AutoOpsRuleOpsStatusChangedEvent{
				OpsStatus: opsStatus,
			},
			req.EnvironmentId,
			autoOpsRule,
			autoOpsRule,
		)
		return err
	})
	if err != nil {
		if errors.Is(err, v2as.ErrAutoOpsRuleNotFound) {
			s.logger.Warn(
				"Auto Ops Rule not found",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("id", req.Id),
					zap.String("environmentId", req.EnvironmentId),
				)...,
			)
			return nil, statusAutoOpsRuleNotFound.Err()
		}
		s.logger.Error(
			"Failed to execute autoOpsRule",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if endedMeanwhile {
		s.logger.Warn(
			"Auto Ops Rule ended before it was executed",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("ruleID", req.Id),
				zap.String("environmentId", req.EnvironmentId),
			)...,
		)
		return &autoopsproto.ExecuteAutoOpsResponse{AlreadyTriggered: true}, nil
	}
	publishErr := s.publishDomainEvents(ctx, featureEvent, event)
	// The experiments are stopped only when the operation changed the flag,
	// and only now that the change is committed. The stop comes after the
	// events so that it cannot delay them, and it runs whether or not they
	// were published.
	if featureEvent != nil {
		s.stopExperimentsAfterFlagChange(ctx, req.EnvironmentId, featureEvent, stopper.CauseAutoOperation)
	}
	if publishErr != nil {
		return nil, publishErr
	}
	return &autoopsproto.ExecuteAutoOpsResponse{AlreadyTriggered: false}, nil
}

// publishDomainEvents publishes the given events in order after the
// transaction has committed, skipping nil entries (events that were not
// produced because nothing changed).
// Every event is attempted even if an earlier one fails, because all of them
// describe changes that are already committed. The errors of all failed
// publishes are joined and returned together.
func (s *AutoOpsService) publishDomainEvents(
	ctx context.Context,
	events ...*eventproto.Event,
) error {
	var errs []error
	for _, event := range events {
		if event == nil {
			continue
		}
		if err := s.publishDomainEvent(ctx, event); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// publishDomainEvent publishes a domain event after the transaction that
// produced it has committed. Publishing inside the transaction would emit the
// event even when the transaction is rolled back afterwards.
// On failure it logs the publisher error and returns statusInternal, so the
// caller does not receive a success response for a committed change whose
// event was never published, and the publisher's error text does not leak
// into the response.
func (s *AutoOpsService) publishDomainEvent(
	ctx context.Context,
	event *eventproto.Event,
) error {
	if err := s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish domain event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", event.EnvironmentId),
			)...,
		)
		return statusInternal.Err()
	}
	return nil
}

func (s *AutoOpsService) stopProgressiveRollout(
	ctx context.Context,
	environmentId string,
	autoOpsRule *domain.AutoOpsRule,
) error {
	// Check what operation is being executed
	// and the set progressive rollout `stoppedBy`
	var stoppedBy autoopsproto.ProgressiveRollout_StoppedBy
	hasScheduleOps, err := autoOpsRule.HasScheduleOps()
	if err != nil {
		s.logger.Error(
			"Failed to check operation type",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.String("autoOpsRuleId", autoOpsRule.Id),
				zap.String("featureId", autoOpsRule.FeatureId),
			)...,
		)
		return api.NewGRPCStatus(err).Err()
	}
	if hasScheduleOps {
		stoppedBy = autoopsproto.ProgressiveRollout_OPS_SCHEDULE
	} else {
		stoppedBy = autoopsproto.ProgressiveRollout_OPS_KILL_SWITCH
	}
	if err := executeStopProgressiveRolloutOperation(
		ctx,
		s.prStorage,
		[]string{autoOpsRule.FeatureId},
		environmentId,
		stoppedBy,
	); err != nil {
		s.logger.Error(
			"Failed to stop progressive rollout",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.String("autoOpsRuleId", autoOpsRule.Id),
				zap.String("featureId", autoOpsRule.FeatureId),
			)...,
		)
		return api.NewGRPCStatus(err).Err()
	}
	return nil
}

func (s *AutoOpsService) validateExecuteAutoOpsRequest(
	req *autoopsproto.ExecuteAutoOpsRequest,
) error {
	if req.Id == "" {
		return statusAutoOpsRuleIDRequired.Err()
	}
	if req.ClauseId == "" {
		return statusClauseIDRequired.Err()
	}
	return nil
}

// checkIfHasAlreadyTriggered tells whether the rule has ended and so has
// nothing left to execute. It also returns the ID of the flag of the rule.
func (s *AutoOpsService) checkIfHasAlreadyTriggered(
	ctx context.Context,
	ruleID,
	environmentId string,
) (featureID string, triggered bool, err error) {
	autoOpsRule, err := s.autoOpsStorage.GetAutoOpsRule(ctx, ruleID, environmentId)
	if err != nil {
		if errors.Is(err, v2as.ErrAutoOpsRuleNotFound) {
			s.logger.Warn(
				"Auto Ops Rule not found",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("ruleID", ruleID),
					zap.String("environmentId", environmentId),
				)...,
			)
			return "", false, statusAutoOpsRuleNotFound.Err()
		}
		s.logger.Error(
			"Failed to get auto ops rule",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
			)...,
		)
		return "", false, api.NewGRPCStatus(err).Err()
	}
	if hasEnded(autoOpsRule) {
		s.logger.Warn(
			"Auto Ops Rule already triggered",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("ruleID", ruleID),
				zap.String("environmentId", environmentId),
			)...,
		)
		return autoOpsRule.FeatureId, true, nil
	}
	return autoOpsRule.FeatureId, false, nil
}

// hasEnded tells whether the rule is finished, stopped or deleted.
func hasEnded(rule *domain.AutoOpsRule) bool {
	return rule.IsFinished() || rule.IsStopped() || rule.Deleted
}

func (s *AutoOpsService) ListOpsCounts(
	ctx context.Context,
	req *autoopsproto.ListOpsCountsRequest,
) (*autoopsproto.ListOpsCountsResponse, error) {
	_, err := s.checkEnvironmentRole(
		ctx, accountproto.AccountV2_Role_Environment_VIEWER,
		req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if err := validateListPagination(req.PageSize, req.Cursor); err != nil {
		return nil, err
	}
	opsCounts, cursor, err := s.listOpsCounts(
		ctx,
		req.PageSize,
		req.Cursor,
		req.EnvironmentId,
		req.FeatureIds,
		req.AutoOpsRuleIds,
	)
	if err != nil {
		return nil, err
	}
	return &autoopsproto.ListOpsCountsResponse{
		Cursor:    cursor,
		OpsCounts: opsCounts,
	}, nil
}

func (s *AutoOpsService) listOpsCounts(
	ctx context.Context,
	pageSize int64,
	cursor string,
	environmentId string,
	featureIDs []string,
	autoOpsRuleIDs []string,
) ([]*autoopsproto.OpsCount, string, error) {
	opsCounts, nextCursor, err := s.opsCountStorage.ListOpsCounts(
		ctx,
		v2os.ListOpsCountsParams{
			EnvironmentID:  environmentId,
			FeatureIDs:     featureIDs,
			AutoOpsRuleIDs: autoOpsRuleIDs,
			PageSize:       int(pageSize),
			Cursor:         cursor,
		},
	)
	if err != nil {
		if errors.Is(err, v2os.ErrInvalidCursor) {
			return nil, "", statusInvalidCursor.Err()
		}
		s.logger.Error(
			"Failed to list opsCounts",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
			)...,
		)
		return nil, "", api.NewGRPCStatus(err).Err()
	}
	return opsCounts, strconv.Itoa(nextCursor), nil
}

func (s *AutoOpsService) existGoal(ctx context.Context, environmentId string, goalID string) (bool, error) {
	_, err := s.getGoal(ctx, environmentId, goalID)
	if err != nil {
		if errors.Is(err, storage.ErrKeyNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (s *AutoOpsService) getGoal(
	ctx context.Context,
	environmentId, goalID string,
) (*experimentproto.Goal, error) {
	resp, err := s.experimentClient.GetGoal(ctx, &experimentproto.GetGoalRequest{
		Id:            goalID,
		EnvironmentId: environmentId,
	})
	if err != nil {
		s.logger.Error(
			"Failed to get goal",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.String("goalId", goalID),
			)...,
		)
		return nil, err
	}
	return resp.Goal, nil
}

func (s *AutoOpsService) checkEnvironmentRole(
	ctx context.Context,
	requiredRole accountproto.AccountV2_Role_Environment,
	environmentId string,
) (*eventproto.Editor, error) {
	return role.CheckEnvironmentRoleWithLog(
		ctx,
		requiredRole,
		environmentId,
		func(email string) (*accountproto.AccountV2, error) {
			resp, err := s.accountClient.GetAccountV2ByEnvironmentID(ctx, &accountproto.GetAccountV2ByEnvironmentIDRequest{
				Email:         email,
				EnvironmentId: environmentId,
			})
			if err != nil {
				return nil, err
			}
			return resp.Account, nil
		},
		s.logger,
		statusUnauthenticated.Err(),
		statusPermissionDenied.Err(),
		func(err error) error { return api.NewGRPCStatus(err).Err() },
	)
}
