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
	"regexp"
	"strconv"
	"strings"

	"github.com/jinzhu/copier"
	"go.uber.org/zap"
	"google.golang.org/genproto/googleapis/rpc/errdetails"

	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	v2acc "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/environment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/locale"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

var (
	maxEnvironmentNameLength = 50
	environmentUrlCodeRegex  = regexp.MustCompile("^[a-z0-9-]{1,50}$")
)

func (s *EnvironmentService) GetEnvironmentV2(
	ctx context.Context,
	req *environmentproto.GetEnvironmentV2Request,
) (*environmentproto.GetEnvironmentV2Response, error) {
	_, err := s.checkOrganizationRoleByEnvironmentID(
		ctx,
		accountproto.AccountV2_Role_Organization_MEMBER,
		req.Id,
	)
	if err != nil {
		return nil, err
	}
	if err := validateGetEnvironmentV2Request(req); err != nil {
		return nil, err
	}
	environment, err := s.environmentStorage.GetEnvironmentV2(ctx, req.Id)
	if err != nil {
		if err == v2es.ErrEnvironmentNotFound {
			return nil, statusEnvironmentNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.GetEnvironmentV2Response{
		Environment: environment.EnvironmentV2,
	}, nil
}

func validateGetEnvironmentV2Request(
	req *environmentproto.GetEnvironmentV2Request,
) error {
	// Essentially, the id field is required, but no validation is performed because some older services do not have ID.
	return nil
}

func (s *EnvironmentService) ListEnvironmentsV2(
	ctx context.Context,
	req *environmentproto.ListEnvironmentsV2Request,
) (*environmentproto.ListEnvironmentsV2Response, error) {
	_, err := s.checkOrganizationRole(
		ctx,
		req.OrganizationId,
		accountproto.AccountV2_Role_Organization_MEMBER,
	)
	if err != nil {
		return nil, err
	}
	if err := validateListPagination(req.PageSize, req.Cursor); err != nil {
		return nil, err
	}
	var archived *bool
	if req.Archived != nil {
		v := req.Archived.Value
		archived = &v
	}
	params := v2es.ListEnvironmentsV2Params{
		ProjectID:      req.ProjectId,
		OrganizationID: req.OrganizationId,
		Archived:       archived,
		SearchKeyword:  req.SearchKeyword,
		OrderBy:        req.OrderBy,
		OrderDirection: req.OrderDirection,
		PageSize:       int(req.PageSize),
		Cursor:         req.Cursor,
	}
	environments, nextCursor, totalCount, err := s.environmentStorage.ListEnvironmentsV2(
		ctx,
		params,
	)
	if err != nil {
		if errors.Is(err, v2es.ErrInvalidOrderBy) {
			return nil, statusInvalidOrderBy.Err()
		}
		if errors.Is(err, v2es.ErrInvalidCursor) {
			return nil, statusInvalidCursor.Err()
		}
		s.logger.Error(
			"Failed to list environments",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.ListEnvironmentsV2Response{
		Environments: environments,
		Cursor:       strconv.Itoa(nextCursor),
		TotalCount:   totalCount,
	}, nil
}

func (s *EnvironmentService) CreateEnvironmentV2(
	ctx context.Context,
	req *environmentproto.CreateEnvironmentV2Request,
) (*environmentproto.CreateEnvironmentV2Response, error) {
	if err := validateCreateEnvironmentV2Request(req); err != nil {
		return nil, err
	}

	// Validate the project and get the actual organization ID
	orgID, err := s.getOrganizationID(ctx, req.ProjectId)
	if err != nil {
		return nil, err
	}

	// Check if the user has admin role for the validated organization
	editor, err := s.checkOrganizationRole(
		ctx,
		orgID,
		accountproto.AccountV2_Role_Organization_ADMIN,
	)
	if err != nil {
		return nil, err
	}

	name := strings.TrimSpace(req.Name)
	newEnvironment, err := domain.NewEnvironmentV2(
		name,
		req.UrlCode,
		req.Description,
		req.ProjectId,
		orgID,
		req.RequireComment,
		s.logger,
	)
	if err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		var err error
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ENVIRONMENT,
			newEnvironment.Id,
			eventproto.Event_ENVIRONMENT_V2_CREATED,
			&eventproto.EnvironmentV2CreatedEvent{
				Id:             newEnvironment.Id,
				Name:           newEnvironment.Name,
				UrlCode:        newEnvironment.UrlCode,
				Description:    newEnvironment.Description,
				ProjectId:      newEnvironment.ProjectId,
				Archived:       newEnvironment.Archived,
				RequireComment: newEnvironment.RequireComment,
				CreatedAt:      newEnvironment.CreatedAt,
				UpdatedAt:      newEnvironment.UpdatedAt,
			},
			newEnvironment.OrganizationId,
			newEnvironment.EnvironmentV2,
			nil,
		)
		if err != nil {
			return err
		}
		return s.environmentStorage.CreateEnvironmentV2(ctxWithTx, newEnvironment)
	})
	if err != nil {
		if errors.Is(err, v2es.ErrEnvironmentAlreadyExists) {
			return nil, statusEnvironmentAlreadyExists.Err()
		}
		s.logger.Error(
			"Failed to create environment",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &environmentproto.CreateEnvironmentV2Response{
		Environment: newEnvironment.EnvironmentV2,
	}, nil
}

func validateCreateEnvironmentV2Request(
	req *environmentproto.CreateEnvironmentV2Request,
) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return statusEnvironmentNameRequired.Err()
	}
	if len(name) > maxEnvironmentNameLength {
		return statusInvalidEnvironmentName.Err()
	}
	if !environmentUrlCodeRegex.MatchString(req.UrlCode) {
		return statusInvalidEnvironmentUrlCode.Err()
	}
	if req.ProjectId == "" {
		return statusProjectIDRequired.Err()
	}
	return nil
}

func (s *EnvironmentService) getOrganizationID(
	ctx context.Context,
	projectID string,
) (string, error) {
	// enabled project must exist
	existingProject, err := s.getProject(ctx, projectID)
	if err != nil {
		return "", err
	}
	if existingProject.Disabled {
		return "", statusProjectDisabled.Err()
	}
	return existingProject.OrganizationId, nil
}

func (s *EnvironmentService) UpdateEnvironmentV2(
	ctx context.Context,
	req *environmentproto.UpdateEnvironmentV2Request,
) (*environmentproto.UpdateEnvironmentV2Response, error) {
	editor, err := s.checkOrganizationRoleByEnvironmentID(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.Id,
	)
	if err != nil {
		return nil, err
	}
	localizer := locale.NewLocalizer(ctx)
	if err := validateUpdateEnvironmentV2Request(ctx, req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		environment, err := s.environmentStorage.GetEnvironmentV2(ctxWithTx, req.Id)
		if err != nil {
			return err
		}
		updated, err := environment.Update(
			req.Name,
			req.Description,
			req.RequireComment,
			req.Archived,
			req.AutoArchiveEnabled,
			req.AutoArchiveUnusedDays,
			req.AutoArchiveCheckCodeRefs,
		)
		if err != nil {
			return err
		}
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ENVIRONMENT,
			environment.Id,
			eventproto.Event_ENVIRONMENT_V2_UPDATED,
			&eventproto.EnvironmentV2UpdatedEvent{
				Id:             updated.Id,
				Name:           req.Name,
				Description:    req.Description,
				RequireComment: req.RequireComment,
			},
			environment.OrganizationId,
			updated,
			environment,
		)
		if err != nil {
			return err
		}
		return s.environmentStorage.UpdateEnvironmentV2(ctxWithTx, updated)
	})
	if err != nil {
		if errors.Is(err, v2es.ErrEnvironmentNotFound) || errors.Is(err, v2es.ErrEnvironmentUnexpectedAffectedRows) {
			return nil, statusEnvironmentNotFound.Err()
		}
		if errors.Is(err, domain.ErrAutoArchiveUnusedDaysRequired) {
			dt, err := statusInvalidAutoArchiveUnusedDays.WithDetails(&errdetails.LocalizedMessage{
				Locale:  localizer.GetLocale(),
				Message: localizer.MustLocalizeWithTemplate(locale.InvalidArgumentError, "auto_archive_unused_days"),
			})
			if err != nil {
				return nil, statusInternal.Err()
			}
			return nil, dt.Err()
		}
		if errors.Is(err, domain.ErrAutoArchiveNotEnabled) {
			dt, err := statusAutoArchiveNotEnabled.WithDetails(&errdetails.LocalizedMessage{
				Locale:  localizer.GetLocale(),
				Message: localizer.MustLocalizeWithTemplate(locale.InvalidArgumentError, "auto_archive_settings"),
			})
			if err != nil {
				return nil, statusInternal.Err()
			}
			return nil, dt.Err()
		}
		s.logger.Error(
			"Failed to update environment",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err := s.publishDomainEvent(ctx, event); err != nil {
		return nil, err
	}
	return &environmentproto.UpdateEnvironmentV2Response{}, nil
}

func validateUpdateEnvironmentV2Request(
	ctx context.Context,
	req *environmentproto.UpdateEnvironmentV2Request,
) error {
	localizer := locale.NewLocalizer(ctx)
	if req.Name != nil {
		newName := strings.TrimSpace(req.Name.Value)
		if newName == "" {
			return statusEnvironmentNameRequired.Err()
		}
		if len(newName) > maxEnvironmentNameLength {
			return statusInvalidEnvironmentName.Err()
		}
	}
	// Auto-archive validation
	if req.AutoArchiveEnabled != nil && req.AutoArchiveEnabled.Value {
		if req.AutoArchiveUnusedDays == nil || req.AutoArchiveUnusedDays.Value <= 0 {
			dt, err := statusInvalidAutoArchiveUnusedDays.WithDetails(&errdetails.LocalizedMessage{
				Locale:  localizer.GetLocale(),
				Message: localizer.MustLocalizeWithTemplate(locale.InvalidArgumentError, "auto_archive_unused_days"),
			})
			if err != nil {
				return statusInternal.Err()
			}
			return dt.Err()
		}
	}
	return nil
}

func (s *EnvironmentService) ArchiveEnvironmentV2(
	ctx context.Context,
	req *environmentproto.ArchiveEnvironmentV2Request,
) (*environmentproto.ArchiveEnvironmentV2Response, error) {
	editor, err := s.checkOrganizationRoleByEnvironmentID(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.Id,
	)
	if err != nil {
		s.logger.Error("Failed to check organization role",
			zap.Error(err),
			zap.String("id", req.Id),
		)
		return nil, err
	}

	event := &eventproto.Event{}
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		environment, err := s.environmentStorage.GetEnvironmentV2(contextWithTx, req.Id)
		if err != nil {
			return err
		}
		prev := &domain.EnvironmentV2{}
		if err := copier.Copy(prev, environment); err != nil {
			return err
		}
		environment.SetArchived()
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ENVIRONMENT,
			environment.Id,
			eventproto.Event_ENVIRONMENT_V2_ARCHIVED,
			&eventproto.EnvironmentV2ArchivedEvent{
				Id:        environment.Id,
				Name:      environment.Name,
				ProjectId: environment.ProjectId,
			},
			environment.OrganizationId,
			environment,
			prev,
		)
		if err != nil {
			return err
		}
		return s.environmentStorage.UpdateEnvironmentV2(contextWithTx, environment)
	})
	if err != nil {
		if err == v2es.ErrEnvironmentNotFound || err == v2es.ErrEnvironmentUnexpectedAffectedRows {
			return nil, statusEnvironmentNotFound.Err()
		}
		s.logger.Error(
			"Failed to archive environment",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish archive environment event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.Any("event", event),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.ArchiveEnvironmentV2Response{}, nil
}

func (s *EnvironmentService) DeleteEnvironmentData(
	ctx context.Context,
	req *environmentproto.DeleteEnvironmentDataRequest,
) (*environmentproto.DeleteEnvironmentDataResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	environmentIDs, ok := uniqueNonEmptyIDs(req.EnvironmentIds)
	if !ok {
		return nil, statusEnvironmentIDRequired.Err()
	}

	// The environment is kept for the audit log and is gone once its row is deleted.
	// The stored ID replaces the requested one, which the lookup matches regardless of case.
	environments := make(map[string]*environmentproto.EnvironmentV2, len(environmentIDs))
	storedIDs := make([]string, 0, len(environmentIDs))
	for _, environmentID := range environmentIDs {
		environment, err := s.environmentStorage.GetEnvironmentV2(ctx, environmentID)
		if err != nil {
			if errors.Is(err, v2es.ErrEnvironmentNotFound) {
				return nil, statusEnvironmentNotFound.Err()
			}
			return nil, api.NewGRPCStatus(err).Err()
		}
		if _, ok := environments[environment.Id]; ok {
			continue
		}
		organization, err := s.orgStorage.GetOrganization(ctx, environment.OrganizationId)
		if err != nil {
			return nil, api.NewGRPCStatus(err).Err()
		}
		if organization.SystemAdmin {
			return nil, statusCannotDeleteSystemAdminEnvironment.Err()
		}
		environments[environment.Id] = environment.EnvironmentV2
		storedIDs = append(storedIDs, environment.Id)
	}
	environmentIDs = storedIDs

	var cacheEntries []sdkCacheEntries
	if !req.DryRun {
		cacheEntries, err = s.collectSDKCacheEntries(ctx, environmentIDs)
		if err != nil {
			return nil, api.NewGRPCStatus(err).Err()
		}
	}

	deletionSummaries := make([]*environmentproto.EnvironmentDeletionSummary, 0, len(environmentIDs))
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		// 1. Count all target entities in the environments
		for _, environmentID := range environmentIDs {
			targetInEnv, err := s.countTargetDeletionEntitiesInEnvironment(ctxWithTx, environmentID)
			if err != nil {
				s.logger.Error("Failed to count target entities in environment",
					zap.Error(err),
					zap.String("environmentID", environmentID),
				)
				return err
			}
			deletionSummaries = append(deletionSummaries, targetInEnv)
		}
		if req.DryRun {
			return nil
		}

		// 2. safety checks if features receiving request
		if !req.Force {
			isRunning, err := s.checkRunningFeaturesInEnvironments(ctxWithTx, environmentIDs)
			if err != nil {
				s.logger.Error("Could not check running features in environments",
					zap.Error(err),
					zap.Strings("environmentIDs", environmentIDs),
				)
				return err
			}
			if isRunning {
				return statusCannotDeleteEnvironment.Err()
			}
		}

		// 3. Delete all target entities in the environments and the environments
		for _, environmentID := range environmentIDs {
			for _, target := range targetEntitiesInEnvironment {
				err := s.environmentStorage.DeleteTargetFromEnvironmentV2(ctxWithTx, environmentID, target)
				if err != nil {
					return err
				}
			}
		}
		if err := s.environmentStorage.DeleteEnvironmentsV2(ctxWithTx, environmentIDs); err != nil {
			return err
		}
		// 4. Remove the roles of the deleted environments from the accounts of their organizations
		for _, environmentID := range environmentIDs {
			organizationID := environments[environmentID].OrganizationId
			if err := s.removeEnvironmentRoles(ctxWithTx, organizationID, environmentID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		s.logger.Error("Failed to delete data from environment",
			zap.Error(err),
			zap.Strings("environmentId", environmentIDs),
		)
		if errors.Is(err, v2es.ErrEnvironmentNotFound) {
			return nil, statusEnvironmentNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	if !req.DryRun {
		s.evictSDKCaches(cacheEntries)
		for _, summary := range deletionSummaries {
			event, err := domainevent.NewAdminEvent(
				editor,
				eventproto.Event_ENVIRONMENT,
				summary.EnvironmentId,
				eventproto.Event_ENVIRONMENT_V2_DELETED,
				&eventproto.EnvironmentV2DeletedEvent{
					Summary: summary,
					Force:   req.Force,
				},
				environments[summary.EnvironmentId].OrganizationId,
				nil,
				environments[summary.EnvironmentId],
			)
			if err != nil {
				s.logger.Error("Failed to create environment deletion event",
					zap.Error(err),
					zap.String("environmentID", summary.EnvironmentId),
					zap.Any("summary", summary),
					zap.Bool("dryRun", req.DryRun),
					zap.Bool("forced", req.Force),
				)
				return nil, err
			}
			if err := s.publisher.Publish(ctx, event); err != nil {
				s.logger.Error("Failed to publish environment deletion event",
					zap.Error(err),
					zap.String("environmentID", summary.EnvironmentId),
					zap.Any("event", event),
					zap.Bool("dryRun", req.DryRun),
					zap.Bool("forced", req.Force),
				)
				return nil, err
			}
		}
	}
	return &environmentproto.DeleteEnvironmentDataResponse{
		Summaries: deletionSummaries,
	}, nil
}

// uniqueNonEmptyIDs drops duplicates and reports false when any ID is empty,
// because an empty ID would match rows of every environment or organization.
func uniqueNonEmptyIDs(ids []string) ([]string, bool) {
	if len(ids) == 0 {
		return nil, false
	}
	seen := make(map[string]struct{}, len(ids))
	unique := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" {
			return nil, false
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	return unique, true
}

// removeEnvironmentRoles drops the roles of a deleted environment from the accounts of its organization.
func (s *EnvironmentService) removeEnvironmentRoles(ctx context.Context, organizationID, environmentID string) error {
	accounts, _, _, err := s.accountStorage.ListAccountsV2(ctx, v2acc.ListAccountsV2Params{
		OrganizationID: organizationID,
		EnvironmentID:  &environmentID,
	})
	if err != nil {
		s.logger.Error("Failed to list accounts with a role in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return err
	}
	for _, account := range accounts {
		roles := make([]*accountproto.AccountV2_EnvironmentRole, 0, len(account.EnvironmentRoles))
		for _, role := range account.EnvironmentRoles {
			if role.EnvironmentId != environmentID {
				roles = append(roles, role)
			}
		}
		acc := &accdomain.AccountV2{AccountV2: account}
		if err := acc.ChangeEnvironmentRole(roles); err != nil {
			return err
		}
		if err := s.accountStorage.UpdateAccountV2(ctx, acc); err != nil {
			s.logger.Error("Failed to remove environment role from account",
				zap.Error(err),
				zap.String("environmentID", environmentID),
				zap.String("email", account.Email),
			)
			return err
		}
	}
	return nil
}

func (s *EnvironmentService) countTargetDeletionEntitiesInEnvironment(
	ctx context.Context,
	environmentID string,
) (*environmentproto.EnvironmentDeletionSummary, error) {
	featuresCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "feature")
	if err != nil {
		s.logger.Error("Failed to count target entities in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	experimentsCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "experiment")
	if err != nil {
		s.logger.Error("Failed to count target entities in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	subscriptionsCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "subscription")
	if err != nil {
		s.logger.Error("Failed to count subscriptions in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	pushesCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "push")
	if err != nil {
		s.logger.Error("Failed to count pushes in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	tagsCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "tag")
	if err != nil {
		s.logger.Error("Failed to count tags in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	segmentsCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "segment")
	if err != nil {
		s.logger.Error("Failed to count segments in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	flagTriggersCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "flag_trigger")
	if err != nil {
		s.logger.Error("Failed to count flag triggers in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	apiKeysCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "api_key")
	if err != nil {
		s.logger.Error("Failed to count api keys in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	operationsCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "auto_ops_rule")
	if err != nil {
		s.logger.Error("Failed to count operations in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	featureLastUsedInfosCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(
		ctx, environmentID, "feature_last_used_info",
	)
	if err != nil {
		s.logger.Error("Failed to count feature last used infos in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	goalsCount, err := s.environmentStorage.CountTargetEntitiesInEnvironmentV2(ctx, environmentID, "goal")
	if err != nil {
		s.logger.Error("Failed to count goals in environment",
			zap.Error(err),
			zap.String("environmentID", environmentID),
		)
		return nil, err
	}

	return &environmentproto.EnvironmentDeletionSummary{
		EnvironmentId:               environmentID,
		FeaturesDeleted:             featuresCount,
		ExperimentsDeleted:          experimentsCount,
		SubscriptionsDeleted:        subscriptionsCount,
		PushesDeleted:               pushesCount,
		TagsDeleted:                 tagsCount,
		SegmentsDeleted:             segmentsCount,
		FlagTriggersDeleted:         flagTriggersCount,
		ApiKeysDeleted:              apiKeysCount,
		OperationsDeleted:           operationsCount,
		FeatureLastUsedInfosDeleted: featureLastUsedInfosCount,
		GoalsDeleted:                goalsCount,
	}, nil
}

func (s *EnvironmentService) UnarchiveEnvironmentV2(
	ctx context.Context,
	req *environmentproto.UnarchiveEnvironmentV2Request,
) (*environmentproto.UnarchiveEnvironmentV2Response, error) {
	editor, err := s.checkOrganizationRoleByEnvironmentID(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.Id,
	)
	if err != nil {
		s.logger.Error("Failed to check organization role",
			zap.Error(err),
			zap.String("id", req.Id),
		)
		return nil, err
	}

	event := &eventproto.Event{}
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		environment, err := s.environmentStorage.GetEnvironmentV2(contextWithTx, req.Id)
		if err != nil {
			return err
		}
		prev := &domain.EnvironmentV2{}
		if err := copier.Copy(prev, environment); err != nil {
			return err
		}
		environment.SetUnarchived()
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ENVIRONMENT,
			environment.Id,
			eventproto.Event_ENVIRONMENT_V2_UNARCHIVED,
			&eventproto.EnvironmentV2UnarchivedEvent{
				Id:        environment.Id,
				Name:      environment.Name,
				ProjectId: environment.ProjectId,
			},
			environment.OrganizationId,
			environment,
			prev,
		)
		if err != nil {
			return err
		}
		return s.environmentStorage.UpdateEnvironmentV2(contextWithTx, environment)
	})
	if err != nil {
		if err == v2es.ErrEnvironmentNotFound || err == v2es.ErrEnvironmentUnexpectedAffectedRows {
			return nil, statusEnvironmentNotFound.Err()
		}
		s.logger.Error(
			"Failed to unarchive environment",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish unarchive environment event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.Any("event", event),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.UnarchiveEnvironmentV2Response{}, nil
}
