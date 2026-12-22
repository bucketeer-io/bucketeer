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
	"slices"
	"strconv"
	"strings"

	"github.com/jinzhu/copier"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	v2acc "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/environment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	ftstorage "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	teamstorage "github.com/bucketeer-io/bucketeer/v2/pkg/team/storage"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	maxOrganizationNameLength = 50
	organizationUrlCodeRegex  = regexp.MustCompile("^[a-z0-9-]{1,50}$")

	targetEntitiesInEnvironment = []string{
		"subscription",
		"experiment_result",
		"push",
		"ops_count",
		"auto_ops_rule",
		"segment_user",
		"segment",
		"goal",
		"experiment_iteration",
		"experiment",
		"tag",
		"ops_progressive_rollout",
		"flag_trigger",
		"code_reference",
		"scheduled_feature_change",
		"holdout_group_feature",
		"holdout_group_segment_user",
		"holdout_group_coverage_dismissal",
		"holdout_group_scheduled_transition_failure",
		"holdout_group",
		"monthly_summary",
		"feature",
		"api_key",
	}
	targetEntitiesInOrganization = []string{
		"account_v2",
		"team",
	}
)

const auditLogTarget = "audit_log"

// environmentDeletionTargets adds the audit logs to the per-environment targets when the server allows it.
func (s *EnvironmentService) environmentDeletionTargets() []string {
	if !s.opts.isAuditLogDeletionEnabled {
		return targetEntitiesInEnvironment
	}
	return append(slices.Clone(targetEntitiesInEnvironment), auditLogTarget)
}

// organizationDeletionTargets adds the audit logs to the per-organization targets when the server allows it.
func (s *EnvironmentService) organizationDeletionTargets() []string {
	if !s.opts.isAuditLogDeletionEnabled {
		return targetEntitiesInOrganization
	}
	return append(slices.Clone(targetEntitiesInOrganization), auditLogTarget)
}

func (s *EnvironmentService) GetOrganization(
	ctx context.Context,
	req *environmentproto.GetOrganizationRequest,
) (*environmentproto.GetOrganizationResponse, error) {
	_, err := s.checkOrganizationRole(ctx, req.Id, accountproto.AccountV2_Role_Organization_MEMBER)
	if err != nil {
		return nil, err
	}
	if err := s.validateGetOrganizationRequest(req); err != nil {
		return nil, err
	}
	org, err := s.getOrganization(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	return &environmentproto.GetOrganizationResponse{
		Organization: org.Organization,
	}, nil
}

func (s *EnvironmentService) validateGetOrganizationRequest(
	req *environmentproto.GetOrganizationRequest,
) error {
	if req.Id == "" {
		return statusOrganizationIDRequired.Err()
	}
	return nil
}

func (s *EnvironmentService) getOrganization(
	ctx context.Context,
	id string,
) (*domain.Organization, error) {
	org, err := s.orgStorage.GetOrganization(ctx, id)
	if err != nil {
		s.logger.Error("failed to get organization",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("organizationId", id),
				zap.Error(err),
			)...)
		if errors.Is(err, v2es.ErrOrganizationNotFound) {
			return nil, statusOrganizationNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	return org, nil
}

func (s *EnvironmentService) ListOrganizations(
	ctx context.Context,
	req *environmentproto.ListOrganizationsRequest,
) (*environmentproto.ListOrganizationsResponse, error) {
	_, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := validateListPagination(req.PageSize, req.Cursor); err != nil {
		return nil, err
	}
	var disabled *bool
	if req.Disabled != nil {
		v := req.Disabled.Value
		disabled = &v
	}
	var archived *bool
	if req.Archived != nil {
		v := req.Archived.Value
		archived = &v
	}
	params := v2es.ListOrganizationsParams{
		Disabled:       disabled,
		Archived:       archived,
		SearchKeyword:  req.SearchKeyword,
		OrderBy:        req.OrderBy,
		OrderDirection: req.OrderDirection,
		PageSize:       int(req.PageSize),
		Cursor:         req.Cursor,
	}
	organizations, nextCursor, totalCount, err := s.orgStorage.ListOrganizations(ctx, params)
	if err != nil {
		if errors.Is(err, v2es.ErrInvalidOrderBy) {
			return nil, statusInvalidOrderBy.Err()
		}
		if errors.Is(err, v2es.ErrInvalidCursor) {
			return nil, statusInvalidCursor.Err()
		}
		s.logger.Error(
			"failed to list organizations",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.ListOrganizationsResponse{
		Organizations: organizations,
		Cursor:        strconv.Itoa(nextCursor),
		TotalCount:    totalCount,
	}, nil
}

func (s *EnvironmentService) CreateDemoOrganization(
	ctx context.Context,
	req *environmentproto.CreateDemoOrganizationRequest,
) (*environmentproto.CreateDemoOrganizationResponse, error) {
	if !s.opts.isDemoSiteEnabled {
		return nil, statusDemoSiteDisabled.Err()
	}
	demoToken, ok := rpc.GetDemoCreationToken(ctx)
	if !ok {
		s.logger.Error("failed to get access demoToken",
			log.FieldsFromIncomingContext(ctx)...,
		)
		return nil, statusUnauthenticated.Err()
	}
	editor := &eventproto.Editor{
		Email:   demoToken.Email,
		IsAdmin: false,
	}
	if err := validateCreateDemoOrganizationRequest(req, demoToken.Email); err != nil {
		s.logger.Error("failed to validate CreateDemoOrganizationRequest",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
		)
		return nil, err
	}

	organization, err := s.createOrganization(
		ctx,
		req.Name,
		req.UrlCode,
		demoToken.Email,
		req.Description,
		false,
		false,
	)
	if err != nil {
		return nil, err
	}
	// Publish the auditlog event
	event, err := domainevent.NewAdminEvent(
		editor,
		eventproto.Event_ORGANIZATION,
		organization.Id,
		eventproto.Event_DEMO_ORGANIZATION_CREATED,
		&eventproto.OrganizationCreatedEvent{
			Id:          organization.Id,
			Name:        organization.Name,
			UrlCode:     organization.UrlCode,
			OwnerEmail:  organization.OwnerEmail,
			Description: organization.Description,
			Disabled:    organization.Disabled,
			Archived:    organization.Archived,
			Trial:       organization.Trial,
			CreatedAt:   organization.CreatedAt,
			UpdatedAt:   organization.UpdatedAt,
		},
		organization.Id,
		organization,
		nil,
	)
	if err != nil {
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error("failed to publish event",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.CreateDemoOrganizationResponse{
		Organization: organization.Organization,
	}, nil
}

func validateCreateDemoOrganizationRequest(
	req *environmentproto.CreateDemoOrganizationRequest,
	ownerEmail string,
) error {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		return statusOrganizationNameRequired.Err()
	}
	if len(req.Name) > maxOrganizationNameLength {
		return statusInvalidOrganizationName.Err()
	}

	req.UrlCode = strings.TrimSpace(req.UrlCode)
	if !organizationUrlCodeRegex.MatchString(req.UrlCode) {
		return statusInvalidOrganizationUrlCode.Err()
	}
	return nil
}

func (s *EnvironmentService) CreateOrganization(
	ctx context.Context,
	req *environmentproto.CreateOrganizationRequest,
) (*environmentproto.CreateOrganizationResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.validateCreateOrganizationRequest(req); err != nil {
		return nil, err
	}
	// Create the organization
	name := strings.TrimSpace(req.Name)
	urlCode := strings.TrimSpace(req.UrlCode)
	organization, err := s.createOrganization(
		ctx,
		name,
		urlCode,
		req.OwnerEmail,
		req.Description,
		req.IsTrial,
		req.IsSystemAdmin,
	)
	if err != nil {
		return nil, err
	}
	// Publish the auditlog event
	event, err := domainevent.NewAdminEvent(
		editor,
		eventproto.Event_ORGANIZATION,
		organization.Id,
		eventproto.Event_ORGANIZATION_CREATED,
		&eventproto.OrganizationCreatedEvent{
			Id:          organization.Id,
			Name:        organization.Name,
			UrlCode:     organization.UrlCode,
			OwnerEmail:  organization.OwnerEmail,
			Description: organization.Description,
			Disabled:    organization.Disabled,
			Archived:    organization.Archived,
			Trial:       organization.Trial,
			CreatedAt:   organization.CreatedAt,
			UpdatedAt:   organization.UpdatedAt,
		},
		organization.Id,
		organization,
		nil,
	)
	if err != nil {
		return nil, statusInternal.Err()
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		return nil, statusInternal.Err()
	}
	return &environmentproto.CreateOrganizationResponse{
		Organization: organization.Organization,
	}, nil
}

func (s *EnvironmentService) validateCreateOrganizationRequest(
	req *environmentproto.CreateOrganizationRequest,
) error {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return statusOrganizationNameRequired.Err()
	}
	if len(name) > maxOrganizationNameLength {
		return statusInvalidOrganizationName.Err()
	}
	urlCode := strings.TrimSpace(req.UrlCode)
	if !organizationUrlCodeRegex.MatchString(urlCode) {
		return statusInvalidOrganizationUrlCode.Err()
	}
	if !emailRegex.MatchString(req.OwnerEmail) {
		return statusInvalidOrganizationCreatorEmail.Err()
	}
	return nil
}

func (s *EnvironmentService) createOrganization(
	ctx context.Context,
	name string,
	urlCode string,
	ownerEmail string,
	description string,
	isTrial bool,
	isSystemAdmin bool,
) (*domain.Organization, error) {
	organization, err := domain.NewOrganization(
		name,
		urlCode,
		ownerEmail,
		description,
		isTrial,
		isSystemAdmin,
	)
	if err != nil {
		s.logger.Error(
			"Failed to create a domain organization",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("name", name),
				zap.String("urlCode", urlCode),
				zap.String("ownerEmail", ownerEmail),
				zap.Bool("isTrial", isTrial),
				zap.Bool("isSystemAdmin", isSystemAdmin),
			)...)
		return nil, api.NewGRPCStatus(err).Err()
	}
	var envRoles []*accountproto.AccountV2_EnvironmentRole
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		// Check if there is already a system admin organization
		if organization.SystemAdmin {
			org, err := s.orgStorage.GetSystemAdminOrganization(contextWithTx)
			if err != nil {
				return err
			}
			if org != nil {
				return v2es.ErrOrganizationAlreadyExists
			}
		}
		if err := s.orgStorage.CreateOrganization(contextWithTx, organization); err != nil {
			return err
		}
		// Create a default project
		project, err := s.createDefaultProject(
			contextWithTx,
			organization.Id,
			organization.OwnerEmail,
		)
		if err != nil {
			s.logger.Error(
				"Failed to create the default project",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("name", name),
					zap.String("urlCode", urlCode),
					zap.String("ownerEmail", ownerEmail),
					zap.Bool("isTrial", isTrial),
					zap.Bool("isSystemAdmin", isSystemAdmin),
				)...,
			)
			return err
		}
		// Create default environments
		envRoles, err = s.createDefaultEnvironments(
			contextWithTx,
			organization.Id,
			project,
		)
		if err != nil {
			s.logger.Error(
				"Failed to create the default environments",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("name", name),
					zap.String("urlCode", urlCode),
					zap.String("ownerEmail", ownerEmail),
					zap.Bool("isTrial", isTrial),
					zap.Bool("isSystemAdmin", isSystemAdmin),
				)...,
			)
			return err
		}
		return nil
	})
	if err != nil {
		s.logger.Error(
			"Failed to create an organization",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("name", name),
				zap.String("urlCode", urlCode),
				zap.String("ownerEmail", ownerEmail),
				zap.Bool("isTrial", isTrial),
				zap.Bool("isSystemAdmin", isSystemAdmin),
			)...,
		)
		if errors.Is(err, v2es.ErrOrganizationAlreadyExists) {
			return nil, statusOrganizationAlreadyExists.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	// Create the admin account using the environment roles created in the last step
	// Because the account storage has a different implementation,
	// we can't create the account using the same transaction when creating the organization
	if err := s.createOwnerAccount(
		ctx,
		organization.Id,
		organization.OwnerEmail,
		envRoles,
	); err != nil {
		s.logger.Error(
			"Failed to create the owner account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, statusInternal.Err()
	}
	return organization, nil
}

// Create a default project.
// We must create a project when creating an Organization
// because we also need to create the organization owner in the account table.
// To create it we need the project, so we can also create the environment.
func (s *EnvironmentService) createDefaultProject(
	ctx context.Context,
	organizationID, email string,
) (*domain.Project, error) {
	project, err := domain.NewProject(
		"Default Project",
		"default",
		"",
		email,
		organizationID,
		true,
	)
	if err != nil {
		return nil, err
	}
	if err := s.projectStorage.CreateProject(ctx, project); err != nil {
		return nil, err
	}
	return project, nil
}

// Create Development and Production default environments.
// We must create the environment when creating an Organization
// because we also need to create the organization owner in the account table
// and to create it we need the organization and environment roles.
func (s *EnvironmentService) createDefaultEnvironments(
	ctx context.Context,
	organizationID string,
	project *domain.Project,
) ([]*accountproto.AccountV2_EnvironmentRole, error) {
	envRoles := make([]*accountproto.AccountV2_EnvironmentRole, 0, 2)
	envNames := []string{
		"Development",
		"Production",
	}
	for _, name := range envNames {
		env, err := domain.NewEnvironmentV2(
			name,
			strings.ToLower(name),
			"",
			project.Id,
			organizationID,
			false,
			s.logger,
		)
		if err != nil {
			return nil, err
		}
		if err := s.environmentStorage.CreateEnvironmentV2(ctx, env); err != nil {
			return nil, err
		}
		envRoles = append(envRoles, &accountproto.AccountV2_EnvironmentRole{
			EnvironmentId: env.Id,
			Role:          accountproto.AccountV2_Role_Environment_EDITOR,
		})
	}
	return envRoles, nil
}

func (s *EnvironmentService) createOwnerAccount(
	ctx context.Context,
	organizationID, ownerEmail string,
	envRoles []*accountproto.AccountV2_EnvironmentRole,
) error {
	account := accdomain.NewAccountV2(
		ownerEmail,
		strings.Split(ownerEmail, "@")[0],
		"",
		"",
		"",
		"",
		[]string{},
		[]string{},
		organizationID,
		accountproto.AccountV2_Role_Organization_OWNER,
		envRoles,
	)
	if err := s.accountStorage.CreateAccountV2(ctx, account); err != nil {
		return err
	}
	return nil
}

func (s *EnvironmentService) UpdateOrganization(
	ctx context.Context,
	req *environmentproto.UpdateOrganizationRequest,
) (*environmentproto.UpdateOrganizationResponse, error) {
	editor, err := s.checkOrganizationOwner(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	// Additional security validations for ownership transfer
	if req.OwnerEmail != nil {
		if err := s.validateOwnershipTransfer(ctx, req, editor); err != nil {
			return nil, err
		}
	}
	if err := s.validateUpdateOrganizationRequest(req); err != nil {
		return nil, err
	}
	var prevOwnerEmail string
	var newOwnerEmail string
	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		organization, err := s.orgStorage.GetOrganization(ctxWithTx, req.Id)
		if err != nil {
			return err
		}
		prevOwnerEmail = organization.OwnerEmail
		updated, err := organization.Update(
			req.Name,
			req.Description,
			req.OwnerEmail,
		)
		if err != nil {
			return err
		}
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ORGANIZATION,
			req.Id,
			eventproto.Event_ORGANIZATION_UPDATED,
			&eventproto.OrganizationUpdatedEvent{
				Id:          req.Id,
				Name:        req.Name,
				Description: req.Description,
				OwnerEmail:  req.OwnerEmail,
			},
			req.Id,
			updated,
			organization,
		)
		if err != nil {
			return err
		}
		// Set the new owner email if it changes
		if prevOwnerEmail != updated.OwnerEmail {
			newOwnerEmail = updated.OwnerEmail
		}
		return s.orgStorage.UpdateOrganization(ctxWithTx, updated)
	})
	if err != nil {
		return nil, s.reportUpdateOrganizationError(ctx, err)
	}

	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish the event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}

	// Update the organization role when the owner email changes
	if prevOwnerEmail != "" && newOwnerEmail != "" {
		if err := s.updateOwnerRole(ctx, req.Id, prevOwnerEmail, newOwnerEmail); err != nil {
			s.logger.Error("Failed to update the new owner's role",
				zap.Error(err),
				zap.String("organizationId", req.Id),
				zap.String("prevOwnerEmail", prevOwnerEmail),
				zap.String("newOwnerEmail", newOwnerEmail),
			)
			return nil, api.NewGRPCStatus(err).Err()
		}
	}

	return &environmentproto.UpdateOrganizationResponse{}, nil
}

// checkOrganizationOwner authorizes the organization owner, which is the account
// holding the OWNER role or the account referenced by the organization's owner
// email. The owner email account may have been demoted below OWNER before its
// role was protected, and since that role can no longer be changed through the
// account update, it must still be able to update the organization and transfer
// ownership.
func (s *EnvironmentService) checkOrganizationOwner(
	ctx context.Context,
	organizationID string,
) (*eventproto.Editor, error) {
	editor, err := s.checkOrganizationRole(ctx, organizationID, accountproto.AccountV2_Role_Organization_OWNER)
	if status.Code(err) != codes.PermissionDenied {
		return editor, err
	}
	token, ok := rpc.GetAccessToken(ctx)
	if !ok || token.IsServiceToken {
		return nil, err
	}
	organization, orgErr := s.orgStorage.GetOrganization(ctx, organizationID)
	if orgErr != nil {
		if errors.Is(orgErr, v2es.ErrOrganizationNotFound) {
			return nil, err
		}
		return nil, s.reportCheckOrganizationOwnerError(ctx, organizationID, orgErr)
	}
	caller, callerErr := s.getOrganizationOwnerAccount(ctx, organization, token.Email)
	if callerErr != nil {
		return nil, s.reportCheckOrganizationOwnerError(ctx, organizationID, callerErr)
	}
	if caller == nil || caller.Disabled {
		return nil, err
	}
	s.logger.Warn(
		"Authorized the organization owner email account without the OWNER role",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.String("organizationId", organizationID),
			zap.String("email", caller.Email),
			zap.String("organizationRole", caller.OrganizationRole.String()),
		)...,
	)
	return &eventproto.Editor{
		Email:            token.Email,
		Name:             caller.GetAccountFullName(),
		IsAdmin:          token.IsSystemAdmin,
		EnvironmentRoles: caller.EnvironmentRoles,
		OrganizationRole: caller.OrganizationRole,
	}, nil
}

// getOrganizationOwnerAccount returns the account of email when it is the account
// referenced by the organization's owner email, or nil otherwise.
// The owner email is stored as it was typed when ownership was set, and account
// lookups follow the database's matching rules (e.g. case-insensitive collation),
// so both emails are resolved to their accounts and the stored emails are compared.
func (s *EnvironmentService) getOrganizationOwnerAccount(
	ctx context.Context,
	organization *domain.Organization,
	email string,
) (*accdomain.AccountV2, error) {
	owner, err := s.accountStorage.GetAccountV2(ctx, organization.OwnerEmail, organization.Id)
	if err != nil {
		if errors.Is(err, v2acc.ErrAccountNotFound) {
			return nil, nil
		}
		return nil, err
	}
	account, err := s.accountStorage.GetAccountV2(ctx, email, organization.Id)
	if err != nil {
		if errors.Is(err, v2acc.ErrAccountNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if account.Email != owner.Email {
		return nil, nil
	}
	return account, nil
}

func (s *EnvironmentService) reportCheckOrganizationOwnerError(
	ctx context.Context,
	organizationID string,
	err error,
) error {
	s.logger.Error(
		"Failed to check the organization owner",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
			zap.String("organizationId", organizationID),
		)...,
	)
	return api.NewGRPCStatus(err).Err()
}

func (s *EnvironmentService) reportUpdateOrganizationError(
	ctx context.Context,
	err error,
) error {
	s.logger.Error(
		"Failed to update organization",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
		)...,
	)
	if errors.Is(err, domain.ErrCannotArchiveSystemAdmin) || errors.Is(err, domain.ErrCannotDisableSystemAdmin) {
		return statusCannotUpdateSystemAdmin.Err()
	}
	if errors.Is(err, v2es.ErrOrganizationNotFound) || errors.Is(err, v2es.ErrOrganizationUnexpectedAffectedRows) {
		return statusOrganizationNotFound.Err()
	}
	return api.NewGRPCStatus(err).Err()
}

func (s *EnvironmentService) validateUpdateOrganizationRequest(
	req *environmentproto.UpdateOrganizationRequest,
) error {
	if req.Id == "" {
		return statusOrganizationIDRequired.Err()
	}
	if req.Name != nil {
		name := strings.TrimSpace(req.Name.Value)
		if name == "" {
			return statusOrganizationNameRequired.Err()
		}
		if len(name) > maxOrganizationNameLength {
			return statusInvalidOrganizationName.Err()
		}
	}
	return nil
}

// validateOwnershipTransfer performs additional security validations for ownership transfer
func (s *EnvironmentService) validateOwnershipTransfer(
	ctx context.Context,
	req *environmentproto.UpdateOrganizationRequest,
	editor *eventproto.Editor,
) error {
	// Get current organization to validate against
	organization, err := s.orgStorage.GetOrganization(ctx, req.Id)
	if err != nil {
		return err
	}

	newOwnerEmail := req.OwnerEmail.Value

	// An unchanged owner email is not an ownership transfer, so it is accepted
	// alongside other changes and only rejected when nothing else changes.
	// It is dropped from the update so that it cannot write back an owner that a
	// concurrent ownership transfer has replaced.
	if newOwnerEmail == organization.OwnerEmail {
		if req.Name == nil && req.Description == nil {
			return statusNoCommand.Err()
		}
		req.OwnerEmail = nil
		return nil
	}

	// If not system admin, ensure current user is actually the current owner
	if !editor.IsAdmin && editor.Email != organization.OwnerEmail {
		owner, err := s.getOrganizationOwnerAccount(ctx, organization, editor.Email)
		if err != nil {
			return api.NewGRPCStatus(err).Err()
		}
		if owner == nil {
			return statusPermissionDenied.Err()
		}
	}

	// New owner must exist and be a member of the organization
	newOwnerAccount, err := s.accountStorage.GetAccountV2(ctx, newOwnerEmail, req.Id)
	if err != nil {
		if errors.Is(err, v2acc.ErrAccountNotFound) {
			return statusAccountNotFound.Err()
		}
		return err
	}

	// New owner account must be enabled
	if newOwnerAccount.Disabled {
		return statusPermissionDenied.Err()
	}

	return nil
}

func (s *EnvironmentService) updateOwnerRole(
	ctx context.Context,
	organizationID, prevOwnerEmail, newOwnerEmail string,
) error {
	// Update the old owner organization role
	prevOwnerAcc, err := s.accountStorage.GetAccountV2(ctx, prevOwnerEmail, organizationID)
	if err != nil {
		return err
	}
	if err := prevOwnerAcc.ChangeOrganizationRole(accountproto.AccountV2_Role_Organization_ADMIN); err != nil {
		return err
	}
	if err := s.accountStorage.UpdateAccountV2(ctx, prevOwnerAcc); err != nil {
		return err
	}
	// Update the new owner organization role
	newOwnerAcc, err := s.accountStorage.GetAccountV2(ctx, newOwnerEmail, organizationID)
	if err != nil {
		return err
	}
	if err := newOwnerAcc.ChangeOrganizationRole(accountproto.AccountV2_Role_Organization_OWNER); err != nil {
		return err
	}
	if err := s.accountStorage.UpdateAccountV2(ctx, newOwnerAcc); err != nil {
		return err
	}
	return nil
}

func (s *EnvironmentService) EnableOrganization(
	ctx context.Context,
	req *environmentproto.EnableOrganizationRequest,
) (*environmentproto.EnableOrganizationResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.validateEnableOrganizationRequest(req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		organization, err := s.orgStorage.GetOrganization(ctxWithTx, req.Id)
		if err != nil {
			return err
		}
		prev := &domain.Organization{}
		if err := copier.Copy(prev, organization); err != nil {
			return err
		}
		organization.Enable()
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ORGANIZATION,
			organization.Id,
			eventproto.Event_ORGANIZATION_ENABLED,
			&eventproto.OrganizationEnabledEvent{
				Id: organization.Id,
			},
			organization.Id,
			organization,
			prev,
		)
		if err != nil {
			return err
		}
		return s.orgStorage.UpdateOrganization(ctxWithTx, organization)
	})
	if err != nil {
		return nil, s.reportUpdateOrganizationError(ctx, err)
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish enable organization event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.Any("event", event),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.EnableOrganizationResponse{}, nil
}

func (s *EnvironmentService) validateEnableOrganizationRequest(
	req *environmentproto.EnableOrganizationRequest,
) error {
	if req.Id == "" {
		return statusOrganizationIDRequired.Err()
	}
	return nil
}

func (s *EnvironmentService) DisableOrganization(
	ctx context.Context,
	req *environmentproto.DisableOrganizationRequest,
) (*environmentproto.DisableOrganizationResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.validateDisableOrganizationRequest(req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		organization, err := s.orgStorage.GetOrganization(ctxWithTx, req.Id)
		if err != nil {
			return err
		}
		prev := &domain.Organization{}
		if err := copier.Copy(prev, organization); err != nil {
			return err
		}
		if err := organization.Disable(); err != nil {
			return err
		}
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ORGANIZATION,
			organization.Id,
			eventproto.Event_ORGANIZATION_DISABLED,
			&eventproto.OrganizationDisabledEvent{
				Id: organization.Id,
			},
			organization.Id,
			organization,
			prev,
		)
		if err != nil {
			return err
		}
		return s.orgStorage.UpdateOrganization(ctxWithTx, organization)
	})
	if err != nil {
		return nil, s.reportUpdateOrganizationError(ctx, err)
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish disable organization event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.Any("event", event),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.DisableOrganizationResponse{}, nil
}

func (s *EnvironmentService) validateDisableOrganizationRequest(
	req *environmentproto.DisableOrganizationRequest,
) error {
	if req.Id == "" {
		return statusOrganizationIDRequired.Err()
	}
	return nil
}

func (s *EnvironmentService) ArchiveOrganization(
	ctx context.Context,
	req *environmentproto.ArchiveOrganizationRequest,
) (*environmentproto.ArchiveOrganizationResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.validateArchiveOrganizationRequest(req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		organization, err := s.orgStorage.GetOrganization(ctxWithTx, req.Id)
		if err != nil {
			return err
		}
		prev := &domain.Organization{}
		if err := copier.Copy(prev, organization); err != nil {
			return err
		}
		if err := organization.Archive(); err != nil {
			return err
		}
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ORGANIZATION,
			organization.Id,
			eventproto.Event_ORGANIZATION_ARCHIVED,
			&eventproto.OrganizationArchivedEvent{
				Id: organization.Id,
			},
			organization.Id,
			organization,
			prev,
		)
		if err != nil {
			return err
		}
		return s.orgStorage.UpdateOrganization(ctxWithTx, organization)
	})
	if err != nil {
		return nil, s.reportUpdateOrganizationError(ctx, err)
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish archive organization event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.Any("event", event),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.ArchiveOrganizationResponse{}, nil
}

func (s *EnvironmentService) validateArchiveOrganizationRequest(
	req *environmentproto.ArchiveOrganizationRequest,
) error {
	if req.Id == "" {
		return statusOrganizationIDRequired.Err()
	}
	return nil
}

func (s *EnvironmentService) UnarchiveOrganization(
	ctx context.Context,
	req *environmentproto.UnarchiveOrganizationRequest,
) (*environmentproto.UnarchiveOrganizationResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.validateUnarchiveOrganizationRequest(req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		organization, err := s.orgStorage.GetOrganization(ctxWithTx, req.Id)
		if err != nil {
			return err
		}
		prev := &domain.Organization{}
		if err := copier.Copy(prev, organization); err != nil {
			return err
		}
		organization.Unarchive()
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ORGANIZATION,
			organization.Id,
			eventproto.Event_ORGANIZATION_UNARCHIVED,
			&eventproto.OrganizationUnarchivedEvent{
				Id: organization.Id,
			},
			organization.Id,
			organization,
			prev,
		)
		if err != nil {
			return err
		}
		return s.orgStorage.UpdateOrganization(ctxWithTx, organization)
	})
	if err != nil {
		return nil, s.reportUpdateOrganizationError(ctx, err)
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish unarchive organization event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.Any("event", event),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.UnarchiveOrganizationResponse{}, nil
}

func (s *EnvironmentService) validateUnarchiveOrganizationRequest(
	req *environmentproto.UnarchiveOrganizationRequest,
) error {
	if req.Id == "" {
		return statusOrganizationIDRequired.Err()
	}
	return nil
}

func (s *EnvironmentService) ConvertTrialOrganization(
	ctx context.Context,
	req *environmentproto.ConvertTrialOrganizationRequest,
) (*environmentproto.ConvertTrialOrganizationResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.validateConvertTrialOrganizationRequest(req); err != nil {
		return nil, err
	}

	var event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		organization, err := s.orgStorage.GetOrganization(ctxWithTx, req.Id)
		if err != nil {
			return err
		}
		prev := &domain.Organization{}
		if err := copier.Copy(prev, organization); err != nil {
			return err
		}
		organization.ConvertTrial()
		event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ORGANIZATION,
			organization.Id,
			eventproto.Event_ORGANIZATION_TRIAL_CONVERTED,
			&eventproto.OrganizationTrialConvertedEvent{
				Id: organization.Id,
			},
			organization.Id,
			organization,
			prev,
		)
		if err != nil {
			return err
		}
		return s.orgStorage.UpdateOrganization(ctxWithTx, organization)
	})
	if err != nil {
		return nil, s.reportUpdateOrganizationError(ctx, err)
	}
	if err = s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish convert trial organization event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.Any("event", event),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &environmentproto.ConvertTrialOrganizationResponse{}, nil
}

func (s *EnvironmentService) validateConvertTrialOrganizationRequest(
	req *environmentproto.ConvertTrialOrganizationRequest,
) error {
	if req.Id == "" {
		return statusOrganizationIDRequired.Err()
	}
	return nil
}

func (s *EnvironmentService) DeleteOrganizationData(
	ctx context.Context,
	req *environmentproto.DeleteOrganizationDataRequest,
) (*environmentproto.DeleteOrganizationDataResponse, error) {
	editor, err := s.checkSystemAdminRole(ctx)
	if err != nil {
		return nil, err
	}
	if !s.opts.isDataDeletionEnabled {
		return nil, statusDataDeletionDisabled.Err()
	}
	organizationIDs, ok := uniqueNonEmptyIDs(req.OrganizationIds)
	if !ok {
		return nil, statusOrganizationIDRequired.Err()
	}
	// The stored ID replaces the requested one, which the lookup matches regardless of case.
	// The organization is kept for the audit log and is gone once its row is deleted.
	storedIDs := make([]string, 0, len(organizationIDs))
	organizations := make(map[string]*environmentproto.Organization, len(organizationIDs))
	for _, organizationID := range organizationIDs {
		organization, err := s.orgStorage.GetOrganization(ctx, organizationID)
		if err != nil {
			if errors.Is(err, v2es.ErrOrganizationNotFound) {
				return nil, statusOrganizationNotFound.Err()
			}
			return nil, api.NewGRPCStatus(err).Err()
		}
		if organization.SystemAdmin {
			return nil, statusCannotDeleteSystemAdminOrganization.Err()
		}
		if _, ok := organizations[organization.Id]; ok {
			continue
		}
		organizations[organization.Id] = organization.Organization
		storedIDs = append(storedIDs, organization.Id)
	}
	organizationIDs = storedIDs

	// 1. Get all environments for the organization IDs
	environmentIDs := make([]string, 0)
	for _, organizationID := range organizationIDs {
		environments, _, _, err := s.environmentStorage.ListEnvironmentsV2(ctx, v2es.ListEnvironmentsV2Params{
			OrganizationID: organizationID,
		})
		if err != nil {
			s.logger.Error("Could not list environments", zap.Error(err))
			return nil, api.NewGRPCStatus(err).Err()
		}
		for _, environment := range environments {
			environmentIDs = append(environmentIDs, environment.Id)
		}
	}

	var cacheEntries []cacheEntries
	if !req.DryRun {
		cacheEntries, err = s.collectCacheEntries(ctx, environmentIDs)
		if err != nil {
			return nil, api.NewGRPCStatus(err).Err()
		}
	}

	deletionSummary := make([]*environmentproto.OrganizationDeletionSummary, 0, len(organizationIDs))
	err = s.dbClient.RunInTransactionV2(ctx, func(ctxWithTx context.Context) error {
		// 2. Count all target entities in the organizations
		for _, orgID := range organizationIDs {
			targetInOrg, err := s.countTargetDeletionEntitiesInOrganizations(ctxWithTx, orgID)
			if err != nil {
				s.logger.Error("Could not count target entities in organization",
					zap.Error(err),
					zap.String("organizationID", orgID),
				)
				return err
			}
			deletionSummary = append(deletionSummary, targetInOrg)
		}
		if req.DryRun {
			return nil
		}

		// 3. safety checks if features receiving request
		if !req.Force {
			isRunning, err := s.checkRunningFeaturesInEnvironments(ctxWithTx, environmentIDs)
			if err != nil {
				s.logger.Error("Could not check running features in environments",
					zap.Error(err),
					zap.Strings("organizationIDs", organizationIDs),
					zap.Strings("environmentIDs", environmentIDs),
				)
				return err
			}
			if isRunning {
				return statusCannotDeleteOrganization.Err()
			}
		}

		// 4. Delete all target entities from the environments
		for _, environmentID := range environmentIDs {
			for _, target := range s.environmentDeletionTargets() {
				err := s.environmentStorage.DeleteTargetFromEnvironmentV2(ctxWithTx, environmentID, target)
				if err != nil {
					s.logger.Error("Could not delete target from environment",
						zap.Error(err),
						zap.String("environmentID", environmentID),
						zap.String("target", target),
						zap.Strings("organizationIDs", organizationIDs),
					)
					return err
				}
			}
		}

		// 5. Delete all environments from organizations
		err = s.environmentStorage.DeleteEnvironmentsV2(ctxWithTx, environmentIDs)
		if err != nil {
			s.logger.Error("Could not delete environment",
				zap.Error(err),
				zap.Strings("organizationIDs", organizationIDs),
			)
			return err
		}

		// 6. Delete all projects from organizations
		err = s.projectStorage.DeleteProjects(ctxWithTx, organizationIDs)
		if err != nil {
			s.logger.Error("Could not delete projects",
				zap.Error(err),
				zap.Strings("organizationIDs", organizationIDs),
			)
			return err
		}

		// 7. Delete all organizations with its data
		err = s.deleteOrganizations(ctxWithTx, organizationIDs)
		if err != nil {
			s.logger.Error("Failed to delete organizations",
				zap.Error(err),
				zap.Strings("organizationIDs", organizationIDs),
			)
			return err
		}
		return nil
	})
	if err != nil {
		s.logger.Error("Failed to delete organizations",
			zap.Error(err),
			zap.Strings("organizationIDs", organizationIDs),
		)
		if errors.Is(err, v2es.ErrOrganizationNotFound) {
			return nil, statusOrganizationNotFound.Err()
		}
		return nil, api.NewGRPCStatus(err).Err()
	}
	if !req.DryRun {
		s.evictCaches(cacheEntries)
		// 8. send audit log event for organization deletion
		for _, summary := range deletionSummary {
			event, err := domainevent.NewAdminEvent(
				editor,
				eventproto.Event_ORGANIZATION,
				summary.OrganizationId,
				eventproto.Event_ORGANIZATION_DELETED,
				&eventproto.OrganizationDeletedEvent{
					Summary: summary,
					Force:   req.Force,
				},
				summary.OrganizationId,
				nil,
				organizations[summary.OrganizationId],
			)
			if err != nil {
				s.logger.Error("Failed to create organization event",
					zap.Error(err),
					zap.Any("summary", summary),
					zap.Bool("dryRun", req.DryRun),
					zap.Bool("forced", req.Force),
				)
				return nil, api.NewGRPCStatus(err).Err()
			}
			if err = s.publisher.Publish(ctx, event); err != nil {
				s.logger.Error("failed to publish event",
					zap.Error(err),
					zap.Any("event", event),
					zap.Bool("dryRun", req.DryRun),
					zap.Bool("forced", req.Force),
				)
				return nil, api.NewGRPCStatus(err).Err()
			}
		}
	}
	return &environmentproto.DeleteOrganizationDataResponse{
		Summaries: deletionSummary,
	}, nil
}

func (s *EnvironmentService) checkRunningFeaturesInEnvironments(
	ctx context.Context,
	environmentIDs []string,
) (bool, error) {
	if len(environmentIDs) == 0 {
		return false, nil
	}
	deleted := false
	for _, environmentID := range environmentIDs {
		features, _, _, err := s.featureStorage.ListFeatures(ctx, ftstorage.ListFeaturesParams{
			PageSize:      1,
			EnvironmentID: environmentID,
			Status:        featureproto.FeatureLastUsedInfo_ACTIVE,
			Deleted:       &deleted,
		})
		if err != nil {
			s.logger.Error("Could not list active features",
				zap.Error(err),
				zap.String("environmentID", environmentID),
			)
			return false, err
		}
		if len(features) > 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *EnvironmentService) countTargetDeletionEntitiesInOrganizations(
	ctx context.Context,
	organizationID string,
) (*environmentproto.OrganizationDeletionSummary, error) {
	_, _, environmentsCount, err := s.environmentStorage.ListEnvironmentsV2(ctx, v2es.ListEnvironmentsV2Params{
		OrganizationID: organizationID,
		PageSize:       1,
	})
	if err != nil {
		s.logger.Error("Failed to count environments in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}
	_, _, projectsCount, err := s.projectStorage.ListProjects(ctx, v2es.ListProjectsParams{
		OrganizationID: organizationID,
		PageSize:       1,
	})
	if err != nil {
		s.logger.Error("Failed to count projects in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}
	_, _, accountsCount, err := s.accountStorage.ListAccountsV2(ctx, v2acc.ListAccountsV2Params{
		OrganizationID: organizationID,
		PageSize:       1,
	})
	if err != nil {
		s.logger.Error("Failed to count account_v2 entities in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	_, _, teamsCount, err := s.teamStorage.ListTeams(ctx, teamstorage.ListTeamsParams{
		OrganizationID: organizationID,
		PageSize:       1,
	})
	if err != nil {
		s.logger.Error("Failed to count teams in environment",
			zap.Error(err),
			zap.String("organization_id", organizationID),
		)
		return nil, err
	}

	featuresCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "feature")
	if err != nil {
		s.logger.Error("Failed to count feature entities in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	experimentsCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "experiment")
	if err != nil {
		s.logger.Error("Failed to count experiment entities in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	subscriptionsCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "subscription")
	if err != nil {
		s.logger.Error("Failed to count subscriptions in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	pushesCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "push")
	if err != nil {
		s.logger.Error("Failed to count pushes in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	tagsCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "tag")
	if err != nil {
		s.logger.Error("Failed to count tags in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	segmentsCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "segment")
	if err != nil {
		s.logger.Error("Failed to count segments in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	flagTriggersCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "flag_trigger")
	if err != nil {
		s.logger.Error("Failed to count flag triggers in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	apiKeysCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "api_key")
	if err != nil {
		s.logger.Error("Failed to count api keys in organization",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	operationsCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "auto_ops_rule")
	if err != nil {
		s.logger.Error("Failed to count operations in environment",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	goalsCount, err := s.orgStorage.CountEnvTargetEntitiesInOrganization(ctx, organizationID, "goal")
	if err != nil {
		s.logger.Error("Failed to count goals in environment",
			zap.Error(err),
			zap.String("organizationID", organizationID),
		)
		return nil, err
	}

	return &environmentproto.OrganizationDeletionSummary{
		OrganizationId:       organizationID,
		EnvironmentsDeleted:  environmentsCount,
		ProjectsDeleted:      projectsCount,
		FeaturesDeleted:      featuresCount,
		AccountsDeleted:      accountsCount,
		ExperimentsDeleted:   experimentsCount,
		SubscriptionsDeleted: subscriptionsCount,
		PushesDeleted:        pushesCount,
		TagsDeleted:          tagsCount,
		TeamsDeleted:         teamsCount,
		SegmentsDeleted:      segmentsCount,
		FlagTriggersDeleted:  flagTriggersCount,
		ApiKeysDeleted:       apiKeysCount,
		OperationsDeleted:    operationsCount,
		GoalsDeleted:         goalsCount,
	}, nil
}

// deleteOrganizations deletes organizations and their related data from various target entities.
func (s *EnvironmentService) deleteOrganizations(ctx context.Context, organizationIDs []string) error {
	for _, target := range s.organizationDeletionTargets() {
		err := s.orgStorage.DeleteOrganizationData(ctx, target, organizationIDs)
		if err != nil {
			s.logger.Error("Failed to delete data from organization",
				zap.Error(err),
				zap.Strings("organizationIDs", organizationIDs),
			)
			return err
		}
	}
	err := s.orgStorage.DeleteOrganizations(ctx, organizationIDs)
	if err != nil {
		s.logger.Error("Failed to delete organizations",
			zap.Error(err),
			zap.Strings("organizationIDs", organizationIDs),
		)
		return err
	}
	return nil
}
