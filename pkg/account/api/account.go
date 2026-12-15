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
	"strconv"
	"strings"

	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/account/command"
	"github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	domainauditlog "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/domain"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage"
	tagdomain "github.com/bucketeer-io/bucketeer/v2/pkg/tag/domain"
	teamdomain "github.com/bucketeer-io/bucketeer/v2/pkg/team/domain"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	"github.com/bucketeer-io/bucketeer/v2/proto/common"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	tagproto "github.com/bucketeer-io/bucketeer/v2/proto/tag"
)

func (s *AccountService) CreateAccountV2(
	ctx context.Context,
	req *accountproto.CreateAccountV2Request,
) (*accountproto.CreateAccountV2Response, error) {
	editor, err := s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.OrganizationId,
	)
	if err != nil {
		return nil, err
	}
	err = validateCreateAccountV2Request(req)
	if err != nil {
		s.logger.Error(
			"Failed to create account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
			)...,
		)
		return nil, err
	}
	if err := s.checkOrganizationRoleWithinEditorAuthority(
		ctx,
		editor,
		req.OrganizationId,
		req.Email,
		req.OrganizationRole,
	); err != nil {
		return nil, err
	}
	if err := s.checkEnvironmentRolesInOrganization(ctx, req.OrganizationId, req.EnvironmentRoles); err != nil {
		return nil, err
	}
	account := domain.NewAccountV2(
		req.Email,
		req.Name,
		req.FirstName,
		req.LastName,
		req.Language,
		req.AvatarImageUrl,
		req.Tags,
		req.Teams,
		req.OrganizationId,
		req.OrganizationRole,
		req.EnvironmentRoles,
	)
	var createAccountEvent *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		createAccountEvent, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ACCOUNT,
			account.Email,
			eventproto.Event_ACCOUNT_V2_CREATED,
			&eventproto.AccountV2CreatedEvent{
				Email:            account.Email,
				FirstName:        account.FirstName,
				LastName:         account.LastName,
				Language:         account.Language,
				AvatarImageUrl:   account.AvatarImageUrl,
				OrganizationId:   account.OrganizationId,
				OrganizationRole: account.OrganizationRole,
				EnvironmentRoles: account.EnvironmentRoles,
				Disabled:         account.Disabled,
				CreatedAt:        account.CreatedAt,
				UpdatedAt:        account.UpdatedAt,
			},
			account.OrganizationId,
			domain.SnapshotWithoutAvatarImage(account.AccountV2),
			nil,
		)
		if err != nil {
			return err
		}
		err = s.accountStorage.CreateAccountV2(contextWithTx, account)
		if err != nil {
			return err
		}
		return s.auditLogStorage.CreateAuditLog(
			contextWithTx,
			domainauditlog.NewAuditLog(createAccountEvent, storage.AdminEnvironmentID),
		)
	})
	if err != nil {
		if errors.Is(err, v2as.ErrAccountAlreadyExists) {
			return nil, statusAccountAlreadyExists.Err()
		}
		s.logger.Error(
			"Failed to create account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}

	if err = s.publisher.Publish(ctx, createAccountEvent); err != nil {
		s.logger.Error(
			"Failed to publish create account event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, err
	}
	// Upsert tags -- deprecated
	for _, envRole := range req.EnvironmentRoles {
		if err := s.upsertTags(ctx, req.Tags, envRole.EnvironmentId); err != nil {
			s.logger.Error(
				"Failed to upsert account tags",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("organizationId", req.OrganizationId),
					zap.String("environmentId", envRole.EnvironmentId),
					zap.String("email", req.Email),
					zap.Any("tags", req.Tags),
				)...,
			)
			return nil, api.NewGRPCStatus(err).Err()
		}
	}

	if err := s.upsertTeams(ctx, req.Teams, req.OrganizationId); err != nil {
		s.logger.Error(
			"Failed to upsert account teams",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationId", req.OrganizationId),
				zap.String("email", req.Email),
				zap.Any("teams", req.Teams),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &accountproto.CreateAccountV2Response{Account: account.AccountV2}, nil
}

func (s *AccountService) upsertTags(
	ctx context.Context,
	tags []string,
	environmentID string,
) error {
	for _, tag := range tags {
		trimed := strings.TrimSpace(tag)
		if trimed == "" {
			continue
		}
		t, err := tagdomain.NewTag(trimed, environmentID, tagproto.Tag_ACCOUNT)
		if err != nil {
			s.logger.Error(
				"Failed to create domain tag",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentId", environmentID),
					zap.String("tagId", tag),
				)...,
			)
			return err
		}
		if err := s.tagStorage.UpsertTag(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

func (s *AccountService) upsertTeams(
	ctx context.Context,
	teams []string,
	organizationID string,
) error {
	for _, team := range teams {
		trimed := strings.TrimSpace(team)
		if trimed == "" {
			continue
		}
		t, err := teamdomain.NewTeam(trimed, trimed, organizationID)
		if err != nil {
			s.logger.Error(
				"Failed to create domain team",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("organizationId", organizationID),
					zap.String("teamId", team),
				)...,
			)
			return err
		}
		if err := s.teamStorage.UpsertTeam(ctx, t); err != nil {
			return err
		}
	}
	return nil
}

func (s *AccountService) UpdateAccountV2(
	ctx context.Context,
	req *accountproto.UpdateAccountV2Request,
) (*accountproto.UpdateAccountV2Response, error) {
	editor, err := s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.OrganizationId,
	)
	// selfServiceUpdate is true when the caller is not an organization admin and is
	// only permitted to edit their own account. Such callers may change profile
	// fields but must never change privilege fields (organization role, environment
	// roles, disabled state); otherwise any member could promote themselves to
	// owner.
	selfServiceUpdate := false
	if err != nil {
		// If not admin, check if user is updating their own account
		editor, err = s.checkOrganizationRole(
			ctx,
			accountproto.AccountV2_Role_Organization_MEMBER,
			req.OrganizationId,
		)
		if err != nil {
			return nil, err
		}
		if editor.Email != req.Email {
			return nil, statusPermissionDenied.Err()
		}
		selfServiceUpdate = true
	}

	err = validateUpdateAccountV2Request(req)
	if err != nil {
		return nil, err
	}

	existing, err := s.getAccountV2(ctx, req.Email, req.OrganizationId)
	if err != nil {
		return nil, err
	}
	organizationRole := req.OrganizationRole
	environmentRoles := req.EnvironmentRoles
	disabled := req.Disabled
	if selfServiceUpdate {
		if selfServicePrivilegeChangeAttempted(existing, req) {
			s.logger.Warn(
				"Rejected self-service account update attempting to change privilege fields",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.String("organizationID", req.OrganizationId),
					zap.String("email", req.Email),
				)...,
			)
			return nil, statusPermissionDenied.Err()
		}
		organizationRole = nil
		environmentRoles = nil
		disabled = nil
	} else {
		// Admins may only manage accounts up to their own organization role, both
		// the account's current role and the role being assigned. Disabling the
		// organization owner's account or changing its organization role is
		// rejected regardless of the caller.
		if err := s.checkOrganizationRoleWithinEditorAuthority(
			ctx,
			editor,
			req.OrganizationId,
			req.Email,
			existing.OrganizationRole,
		); err != nil {
			return nil, err
		}
		if req.OrganizationRole != nil {
			if err := s.checkOrganizationRoleWithinEditorAuthority(
				ctx,
				editor,
				req.OrganizationId,
				req.Email,
				req.OrganizationRole.Role,
			); err != nil {
				return nil, err
			}
		}
		disabling := req.Disabled != nil && req.Disabled.Value
		changingRole := req.OrganizationRole != nil && req.OrganizationRole.Role != existing.OrganizationRole
		if disabling || changingRole {
			if err := s.checkNotOrganizationOwner(ctx, req.OrganizationId, existing); err != nil {
				return nil, err
			}
		}
		if err := s.checkEnvironmentRolesInOrganization(ctx, req.OrganizationId, environmentRoles); err != nil {
			return nil, err
		}
	}
	updatedAccountPb, err := s.updateAccountV2NoCommandMysql(
		ctx,
		editor,
		req.Email,
		req.OrganizationId,
		req.Name,
		req.FirstName,
		req.LastName,
		req.Language,
		req.AvatarImageUrl,
		req.Avatar,
		req.Tags,
		req.TeamChanges,
		organizationRole,
		environmentRoles,
		disabled,
	)
	if err != nil {
		if errors.Is(err, v2as.ErrAccountNotFound) || errors.Is(err, v2as.ErrAccountUnexpectedAffectedRows) {
			return nil, statusAccountNotFound.Err()
		}
		s.logger.Error(
			"Failed to update account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	// Upsert tags
	if req.Tags != nil {
		for _, envRole := range updatedAccountPb.EnvironmentRoles {
			if req.Tags == nil {
				continue
			}
			if err := s.upsertTags(ctx, req.Tags.Values, envRole.EnvironmentId); err != nil {
				s.logger.Error(
					"Failed to upsert account tags",
					log.FieldsFromIncomingContext(ctx).AddFields(
						zap.Error(err),
						zap.String("organizationId", req.OrganizationId),
						zap.String("environmentId", envRole.EnvironmentId),
						zap.String("email", req.Email),
						zap.Any("tags", req.Tags),
					)...,
				)
				return nil, api.NewGRPCStatus(err).Err()
			}
		}
	}
	if updatedAccountPb.Teams != nil {
		if err := s.upsertTeams(ctx, updatedAccountPb.Teams, req.OrganizationId); err != nil {
			s.logger.Error(
				"Failed to upsert account teams",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("organizationId", req.OrganizationId),
					zap.String("email", req.Email),
					zap.Any("teams", updatedAccountPb.Teams),
				)...,
			)
			return nil, api.NewGRPCStatus(err).Err()
		}
	}
	return &accountproto.UpdateAccountV2Response{
		Account: updatedAccountPb,
	}, nil
}

func (s *AccountService) EnableAccountV2(
	ctx context.Context,
	req *accountproto.EnableAccountV2Request,
) (*accountproto.EnableAccountV2Response, error) {
	editor, err := s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.OrganizationId,
	)
	if err != nil {
		return nil, err
	}
	if err := validateEnableAccountV2Request(req); err != nil {
		s.logger.Error(
			"Failed to enable account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, err
	}
	accountV2Pb, err := s.updateAccountV2NoCommandMysql(
		ctx,
		editor,
		req.Email,
		req.OrganizationId,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		wrapperspb.Bool(false),
	)
	if err != nil {
		if errors.Is(err, v2as.ErrAccountNotFound) || errors.Is(err, v2as.ErrAccountUnexpectedAffectedRows) {
			return nil, statusAccountNotFound.Err()
		}
		s.logger.Error(
			"Failed to enable account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &accountproto.EnableAccountV2Response{
		Account: accountV2Pb,
	}, nil
}

func (s *AccountService) DisableAccountV2(
	ctx context.Context,
	req *accountproto.DisableAccountV2Request,
) (*accountproto.DisableAccountV2Response, error) {
	editor, err := s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.OrganizationId,
	)
	if err != nil {
		return nil, err
	}
	if err := validateDisableAccountV2Request(req); err != nil {
		s.logger.Error(
			"Failed to disable account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, err
	}
	target, err := s.getAccountV2(ctx, req.Email, req.OrganizationId)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrganizationRoleWithinEditorAuthority(
		ctx,
		editor,
		req.OrganizationId,
		req.Email,
		target.OrganizationRole,
	); err != nil {
		return nil, err
	}
	if err := s.checkNotOrganizationOwner(ctx, req.OrganizationId, target); err != nil {
		return nil, err
	}
	accountV2Pb, err := s.updateAccountV2NoCommandMysql(
		ctx,
		editor,
		req.Email,
		req.OrganizationId,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		wrapperspb.Bool(true),
	)
	if err != nil {
		if errors.Is(err, v2as.ErrAccountNotFound) || errors.Is(err, v2as.ErrAccountUnexpectedAffectedRows) {
			return nil, statusAccountNotFound.Err()
		}
		s.logger.Error(
			"Failed to disable account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &accountproto.DisableAccountV2Response{
		Account: accountV2Pb,
	}, nil
}

// updateAccountV2MySQL applies commands to the editor's own account. The account
// is loaded through the environment the editor was authorized against, so the
// write stays in the organization that owns that environment instead of an
// organization named by the request.
func (s *AccountService) updateAccountV2MySQL(
	ctx context.Context,
	editor *eventproto.Editor,
	commands []command.Command,
	environmentID string,
) (*accountproto.AccountV2, error) {
	var updatedAccountPb *accountproto.AccountV2
	err := s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		account, err := s.getEditorAccountV2(contextWithTx, editor.Email, environmentID)
		if err != nil {
			return err
		}
		handler, err := command.NewAccountV2CommandHandler(editor, account, s.publisher, account.OrganizationId)
		if err != nil {
			return err
		}
		for _, c := range commands {
			if err := handler.Handle(ctx, c); err != nil {
				return err
			}
		}
		updatedAccountPb = account.AccountV2
		return s.accountStorage.UpdateAccountV2(contextWithTx, account)
	})
	return updatedAccountPb, err
}

// getEditorAccountV2 returns the editor's account for the given environment.
// System admin accounts belong to the system admin organization and have no
// row in the organizations they view, so they are loaded from there first.
// Any other account is loaded through the environment, which resolves to the
// editor's account in the organization that owns it.
func (s *AccountService) getEditorAccountV2(
	ctx context.Context,
	email, environmentID string,
) (*domain.AccountV2, error) {
	account, err := s.accountStorage.GetSystemAdminAccountV2(ctx, email)
	if err == nil {
		return account, nil
	}
	if !errors.Is(err, v2as.ErrSystemAdminAccountNotFound) {
		return nil, err
	}
	return s.accountStorage.GetAccountV2ByEnvironmentID(ctx, email, environmentID)
}

// updateAccountV2NoCommandMysql updates account properties, if the value is nil, it will not be updated.
func (s *AccountService) updateAccountV2NoCommandMysql(
	ctx context.Context,
	editor *eventproto.Editor,
	email, organizationID string,
	name, firstName, lastName, language, avatarImageURL *wrapperspb.StringValue,
	avatar *accountproto.UpdateAccountV2Request_AccountV2Avatar,
	tags *common.StringListValue,
	teamChanges []*accountproto.TeamChange,
	organizationRole *accountproto.UpdateAccountV2Request_OrganizationRoleValue,
	environmentRoles []*accountproto.AccountV2_EnvironmentRole,
	isDisabled *wrapperspb.BoolValue,
) (*accountproto.AccountV2, error) {
	var updatedAccountPb *accountproto.AccountV2
	var updateAccountV2Event *eventproto.Event
	err := s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		account, err := s.accountStorage.GetAccountV2(contextWithTx, email, organizationID)
		if err != nil {
			return err
		}
		updated, err := account.Update(
			name,
			firstName,
			lastName,
			language,
			avatarImageURL,
			avatar,
			tags,
			teamChanges,
			organizationRole,
			environmentRoles,
			isDisabled,
		)
		if err != nil {
			return err
		}
		updateAccountV2Event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ACCOUNT,
			account.Email,
			eventproto.Event_ACCOUNT_V2_UPDATED,
			&eventproto.AccountV2UpdatedEvent{
				Email:          updated.Email,
				OrganizationId: updated.OrganizationId,
			},
			updated.OrganizationId,
			domain.SnapshotWithoutAvatarImage(updated.AccountV2),
			domain.SnapshotWithoutAvatarImage(account.AccountV2),
		)
		if err != nil {
			return err
		}
		updatedAccountPb = updated.AccountV2
		err = s.accountStorage.UpdateAccountV2(contextWithTx, updated)
		if err != nil {
			return err
		}
		return s.auditLogStorage.CreateAuditLog(
			contextWithTx,
			domainauditlog.NewAuditLog(updateAccountV2Event, storage.AdminEnvironmentID),
		)
	})
	if err != nil {
		return nil, err
	}
	if err = s.publisher.Publish(ctx, updateAccountV2Event); err != nil {
		s.logger.Error(
			"Failed to publish update account event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", organizationID),
				zap.String("email", email),
			)...,
		)
		return nil, err
	}
	return updatedAccountPb, err
}

func (s *AccountService) DeleteAccountV2(
	ctx context.Context,
	req *accountproto.DeleteAccountV2Request,
) (*accountproto.DeleteAccountV2Response, error) {
	editor, err := s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_ADMIN,
		req.OrganizationId,
	)
	if err != nil {
		return nil, err
	}
	if err := validateDeleteAccountV2Request(req); err != nil {
		s.logger.Error(
			"Failed to delete account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, err
	}
	target, err := s.getAccountV2(ctx, req.Email, req.OrganizationId)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrganizationRoleWithinEditorAuthority(
		ctx,
		editor,
		req.OrganizationId,
		req.Email,
		target.OrganizationRole,
	); err != nil {
		return nil, err
	}
	if err := s.checkNotOrganizationOwner(ctx, req.OrganizationId, target); err != nil {
		return nil, err
	}
	var deleteAccountV2Event *eventproto.Event
	err = s.dbClient.RunInTransactionV2(ctx, func(contextWithTx context.Context) error {
		account, err := s.accountStorage.GetAccountV2(contextWithTx, req.Email, req.OrganizationId)
		if err != nil {
			return err
		}
		deleteAccountV2Event, err = domainevent.NewAdminEvent(
			editor,
			eventproto.Event_ACCOUNT,
			account.Email,
			eventproto.Event_ACCOUNT_V2_DELETED,
			&eventproto.AccountV2UpdatedEvent{
				Email:          account.Email,
				OrganizationId: account.OrganizationId,
			},
			account.OrganizationId,
			nil, // Current state: entity no longer exists
			domain.SnapshotWithoutAvatarImage(account.AccountV2), // Previous state: what was deleted
		)
		if err != nil {
			return err
		}
		return s.accountStorage.DeleteAccountV2(contextWithTx, account)
	})
	if err != nil {
		if errors.Is(err, v2as.ErrAccountNotFound) || errors.Is(err, v2as.ErrAccountUnexpectedAffectedRows) {
			return nil, statusAccountNotFound.Err()
		}
		s.logger.Error(
			"Failed to delete account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	if err = s.publisher.Publish(ctx, deleteAccountV2Event); err != nil {
		s.logger.Error(
			"Failed to publish delete account event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, statusInternal.Err()
	}
	return &accountproto.DeleteAccountV2Response{}, nil
}

func (s *AccountService) GetAccountV2(
	ctx context.Context,
	req *accountproto.GetAccountV2Request,
) (*accountproto.GetAccountV2Response, error) {
	editor, err := s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_MEMBER,
		req.OrganizationId,
	)
	if err != nil {
		return nil, err
	}
	if err := validateGetAccountV2Request(req); err != nil {
		s.logger.Error(
			"Failed to get account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, err
	}
	account, err := s.getAccountV2(ctx, req.Email, req.OrganizationId)
	if err != nil {
		return nil, err
	}
	if !canReadAccount(editor, account.AccountV2) &&
		!s.isOwnAccount(ctx, account.AccountV2, func() (*domain.AccountV2, error) {
			return s.accountStorage.GetAccountV2(ctx, editor.Email, req.OrganizationId)
		}) {
		return nil, s.accountNotVisible(ctx, editor, req.OrganizationId, req.Email)
	}
	return &accountproto.GetAccountV2Response{Account: account.AccountV2}, nil
}

func (s *AccountService) getAccountV2(
	ctx context.Context,
	email, organizationID string,
) (*domain.AccountV2, error) {
	account, err := s.accountStorage.GetAccountV2(ctx, email, organizationID)
	if err != nil {
		if errors.Is(err, v2as.ErrAccountNotFound) {
			return nil, statusAccountNotFound.Err()
		}
		s.logger.Error(
			"Failed to get account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", organizationID),
				zap.String("email", email),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return account, nil
}

func (s *AccountService) GetAccountV2ByEnvironmentID(
	ctx context.Context,
	req *accountproto.GetAccountV2ByEnvironmentIDRequest,
) (*accountproto.GetAccountV2ByEnvironmentIDResponse, error) {
	editor, err := s.checkOrganizationRoleByEnvironmentID(
		ctx,
		accountproto.AccountV2_Role_Organization_MEMBER,
		req.EnvironmentId,
	)
	if err != nil {
		return nil, err
	}
	if err := validateGetAccountV2ByEnvironmentIDRequest(req); err != nil {
		s.logger.Error(
			"Failed to get account by environment id",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("EnvironmentId", req.EnvironmentId),
				zap.String("email", req.Email),
			)...,
		)
		return nil, err
	}
	// A member may only look accounts up through an environment they have
	// access to.
	if !canReadAccountsInEnvironment(editor, req.EnvironmentId) {
		return nil, s.accountNotVisible(ctx, editor, req.EnvironmentId, req.Email)
	}
	account, err := s.getAccountV2ByEnvironmentID(ctx, req.Email, req.EnvironmentId)
	if err != nil {
		return nil, err
	}
	if !canReadAccount(editor, account.AccountV2) &&
		!s.isOwnAccount(ctx, account.AccountV2, func() (*domain.AccountV2, error) {
			return s.accountStorage.GetAccountV2ByEnvironmentID(ctx, editor.Email, req.EnvironmentId)
		}) {
		return nil, s.accountNotVisible(ctx, editor, req.EnvironmentId, req.Email)
	}
	return &accountproto.GetAccountV2ByEnvironmentIDResponse{Account: account.AccountV2}, nil
}

// isOwnAccount reports whether the account is the caller's own. The caller's
// stored account is resolved with the given lookup and the stored emails are
// compared exactly: the token's spelling does not matter on a case-insensitive
// store, and two accounts differing only by case stay apart on a
// case-sensitive one.
func (s *AccountService) isOwnAccount(
	ctx context.Context,
	account *accountproto.AccountV2,
	lookupSelf func() (*domain.AccountV2, error),
) bool {
	self, err := lookupSelf()
	if err != nil {
		if !errors.Is(err, v2as.ErrAccountNotFound) {
			s.logger.Error(
				"Failed to get the caller's account",
				log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
			)
		}
		return false
	}
	return self.Email == account.Email
}

// accountNotVisible logs a read of an account the editor may not see and
// returns the not-found error used for unknown accounts, so the read does not
// reveal whether the account exists.
func (s *AccountService) accountNotVisible(
	ctx context.Context,
	editor *eventproto.Editor,
	scope, email string,
) error {
	s.logger.Warn(
		"Rejected a read of an account outside the member's environments",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.String("editor", editor.Email),
			zap.String("scope", scope),
			zap.String("email", email),
		)...,
	)
	return statusAccountNotFound.Err()
}

// canReadAllAccounts reports whether the editor reads the organization's
// accounts without restriction: system admins, organization admins and owners.
func canReadAllAccounts(editor *eventproto.Editor) bool {
	return editor.IsAdmin || editor.OrganizationRole >= accountproto.AccountV2_Role_Organization_ADMIN
}

// hasEnvironmentAccess reports whether the editor holds a role granting
// access to the environment. An UNASSIGNED entry grants none.
func hasEnvironmentAccess(editor *eventproto.Editor, environmentID string) bool {
	for _, role := range editor.EnvironmentRoles {
		if role.EnvironmentId == environmentID &&
			role.Role != accountproto.AccountV2_Role_Environment_UNASSIGNED {
			return true
		}
	}
	return false
}

// canReadAccountsInEnvironment reports whether the editor may read accounts
// through the given environment. Members need access to it.
func canReadAccountsInEnvironment(editor *eventproto.Editor, environmentID string) bool {
	return canReadAllAccounts(editor) || hasEnvironmentAccess(editor, environmentID)
}

// canReadAccount reports whether the editor may read a single account other
// than their own, which isOwnAccount covers. This is the read policy for
// organization members: they may read the organization's admins and owners,
// and any account holding a role in an environment they have access to,
// whatever that role is. Admins, owners and system admins may read every
// account.
func canReadAccount(editor *eventproto.Editor, account *accountproto.AccountV2) bool {
	if canReadAllAccounts(editor) {
		return true
	}
	if account.OrganizationRole >= accountproto.AccountV2_Role_Organization_ADMIN {
		return true
	}
	for _, accountRole := range account.EnvironmentRoles {
		// The account must hold access to the shared environment as well; an
		// UNASSIGNED entry on it grants none.
		if accountRole.Role == accountproto.AccountV2_Role_Environment_UNASSIGNED {
			continue
		}
		if hasEnvironmentAccess(editor, accountRole.EnvironmentId) {
			return true
		}
	}
	return false
}

func (s *AccountService) getAccountV2ByEnvironmentID(
	ctx context.Context,
	email, environmentID string,
) (*domain.AccountV2, error) {
	account, err := s.accountStorage.GetAccountV2ByEnvironmentID(ctx, email, environmentID)
	if err != nil {
		if errors.Is(err, v2as.ErrAccountNotFound) {
			return nil, statusAccountNotFound.Err()
		}
		s.logger.Error(
			"Failed to get account by environment id",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentID", environmentID),
				zap.String("email", email),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return account, nil
}

func (s *AccountService) ListAccountsV2(
	ctx context.Context,
	req *accountproto.ListAccountsV2Request,
) (*accountproto.ListAccountsV2Response, error) {
	editor, err := s.checkOrganizationRole(
		ctx,
		accountproto.AccountV2_Role_Organization_MEMBER,
		req.OrganizationId,
	)
	if err != nil {
		return nil, err
	}

	// Users with member role can only view accounts in the environments they have access to
	requestEnvironmentRoles := make([]*accountproto.AccountV2_EnvironmentRole, 0)
	if editor.OrganizationRole == accountproto.AccountV2_Role_Organization_MEMBER {
		requestEnvironmentRoles, err = s.constructEnvironmentRoles(req, editor)
		if err != nil {
			return nil, err
		}
	}

	if err := validateListPagination(req.PageSize, req.Cursor); err != nil {
		return nil, err
	}
	limit := int(req.PageSize)
	cursor := req.Cursor
	if cursor == "" {
		cursor = "0"
	}
	if editor.OrganizationRole == accountproto.AccountV2_Role_Organization_MEMBER &&
		len(requestEnvironmentRoles) == 0 {
		// The member has no role matching the requested environment, so there
		// is nothing to list. The storage treats an empty environment role
		// filter as the unrestricted admin filter, which would return every
		// account in the organization.
		// The storage is not queried, so apply the order validation it would
		// have performed to keep rejecting invalid requests.
		if _, ok := accountproto.ListAccountsV2Request_OrderBy_name[int32(req.OrderBy)]; !ok {
			return nil, statusInvalidOrderBy.Err()
		}
		return &accountproto.ListAccountsV2Response{Accounts: []*accountproto.AccountV2{}, Cursor: cursor}, nil
	}

	params := v2as.ListAccountsV2Params{
		OrganizationID:   req.OrganizationId,
		SearchKeyword:    req.SearchKeyword,
		OrderBy:          req.OrderBy,
		OrderDirection:   req.OrderDirection,
		PageSize:         limit,
		Cursor:           cursor,
		EnvironmentRoles: requestEnvironmentRoles,
	}
	if req.Disabled != nil {
		disabled := req.Disabled.Value
		params.Disabled = &disabled
	}
	if len(req.Tags) > 0 {
		params.Tags = req.Tags
	}
	if len(req.Teams) > 0 {
		params.Teams = req.Teams
	}
	if req.OrganizationRole != nil {
		orgRole := req.OrganizationRole.Value
		params.OrganizationRole = &orgRole
	}
	// Only set EnvironmentID/EnvironmentRole when user is not a member with restricted roles
	if len(requestEnvironmentRoles) == 0 {
		if req.EnvironmentId != nil {
			params.EnvironmentID = &req.EnvironmentId.Value
		}
		if req.EnvironmentRole != nil {
			params.EnvironmentRole = &req.EnvironmentRole.Value
		}
	}

	accounts, nextCursor, totalCount, err := s.accountStorage.ListAccountsV2(ctx, params)
	if err != nil {
		if errors.Is(err, v2as.ErrInvalidOrderBy) {
			return nil, statusInvalidOrderBy.Err()
		}
		s.logger.Error(
			"Failed to list accounts",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", req.OrganizationId),
			)...,
		)
		return nil, api.NewGRPCStatus(err).Err()
	}
	return &accountproto.ListAccountsV2Response{
		Accounts:   accounts,
		Cursor:     strconv.Itoa(nextCursor),
		TotalCount: totalCount,
	}, nil
}

// constructEnvironmentRoles returns the environment filter a member's list is
// scoped to: one entry per environment the member has a role in, narrowed to
// the requested environment when one is given. The entry's role is the
// requested role filter, or UNASSIGNED to match any role, so a member sees
// every account of their environments and not only the ones holding the
// member's own role. An empty result means the member has nothing to list.
func (s *AccountService) constructEnvironmentRoles(
	req *accountproto.ListAccountsV2Request,
	editor *eventproto.Editor,
) ([]*accountproto.AccountV2_EnvironmentRole, error) {
	requestEnvironmentRoles := make([]*accountproto.AccountV2_EnvironmentRole, 0)
	// No allowed roles means the user has no access to any environment in the organization
	if len(editor.EnvironmentRoles) == 0 {
		return nil, nil
	}
	roleFilter := accountproto.AccountV2_Role_Environment_UNASSIGNED
	if req.EnvironmentRole != nil {
		roleFilter = accountproto.AccountV2_Role_Environment(req.EnvironmentRole.Value)
	}
	for _, role := range editor.EnvironmentRoles {
		// An UNASSIGNED entry grants no access to its environment.
		if role.Role == accountproto.AccountV2_Role_Environment_UNASSIGNED {
			continue
		}
		if req.EnvironmentId != nil && role.EnvironmentId != req.EnvironmentId.Value {
			continue
		}
		requestEnvironmentRoles = append(requestEnvironmentRoles, &accountproto.AccountV2_EnvironmentRole{
			EnvironmentId: role.EnvironmentId,
			Role:          roleFilter,
		})
	}
	return requestEnvironmentRoles, nil
}

// canManageOrganizationRole reports whether the editor may assign the given
// organization role or act on an account that holds it. Organization roles are
// ordered MEMBER < ADMIN < OWNER and an editor may only manage roles up to
// their own, so an admin cannot create, promote, disable or delete an owner.
// System admins are not bound by the hierarchy.
// A public API key acts as its maintainer but does not inherit the
// maintainer's ownership: the owner role can neither be granted nor acted on
// with an API key, whatever the maintainer's role is.
func canManageOrganizationRole(
	editor *eventproto.Editor,
	role accountproto.AccountV2_Role_Organization,
) bool {
	if editor.PublicApiEditor != nil && role == accountproto.AccountV2_Role_Organization_OWNER {
		return false
	}
	if editor.IsAdmin {
		return true
	}
	return role <= editor.OrganizationRole
}

// checkOrganizationRoleWithinEditorAuthority rejects a request that assigns, or
// acts on an account holding, an organization role above the editor's own.
func (s *AccountService) checkOrganizationRoleWithinEditorAuthority(
	ctx context.Context,
	editor *eventproto.Editor,
	organizationID, email string,
	role accountproto.AccountV2_Role_Organization,
) error {
	if canManageOrganizationRole(editor, role) {
		return nil
	}
	s.logger.Warn(
		"Rejected account change involving an organization role above the editor's",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.String("organizationID", organizationID),
			zap.String("email", email),
			zap.String("role", role.String()),
			zap.String("editorRole", editor.OrganizationRole.String()),
		)...,
	)
	return statusPermissionDenied.Err()
}

// checkNotOrganizationOwner rejects disabling, deleting or changing the
// organization role of the account referenced by the organization's owner email.
// Ownership has to be transferred through the organization update first so the
// organization always keeps an active owner with the OWNER role.
// The owner email is stored as it was typed when ownership was set, and account
// lookups follow the database's matching rules (e.g. case-insensitive collation),
// so instead of comparing raw strings the owner email is resolved to its account
// and the stored emails of the two accounts are compared.
func (s *AccountService) checkNotOrganizationOwner(
	ctx context.Context,
	organizationID string,
	target *domain.AccountV2,
) error {
	organization, err := s.getOrganization(ctx, organizationID)
	if err != nil {
		s.logger.Error(
			"Failed to get organization",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", organizationID),
				zap.String("email", target.Email),
			)...,
		)
		return api.NewGRPCStatus(err).Err()
	}
	owner, err := s.accountStorage.GetAccountV2(ctx, organization.OwnerEmail, organizationID)
	if err != nil {
		if errors.Is(err, v2as.ErrAccountNotFound) {
			// The owner email does not reference an account in this organization,
			// so there is no owner account to protect.
			return nil
		}
		s.logger.Error(
			"Failed to get organization owner account",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", organizationID),
				zap.String("email", target.Email),
			)...,
		)
		return api.NewGRPCStatus(err).Err()
	}
	if owner.Email != target.Email {
		return nil
	}
	s.logger.Warn(
		"Rejected disabling, deleting or changing the role of the organization owner account",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.String("organizationID", organizationID),
			zap.String("email", target.Email),
		)...,
	)
	return statusPermissionDenied.Err()
}

func selfServicePrivilegeChangeAttempted(
	existing *domain.AccountV2,
	req *accountproto.UpdateAccountV2Request,
) bool {
	if req.OrganizationRole != nil &&
		req.OrganizationRole.Role != existing.OrganizationRole {
		return true
	}
	if req.Disabled != nil && req.Disabled.Value != existing.Disabled {
		return true
	}
	if len(req.EnvironmentRoles) > 0 &&
		!environmentRolesEqual(req.EnvironmentRoles, existing.EnvironmentRoles) {
		return true
	}
	return false
}

func environmentRolesEqual(
	requested, existing []*accountproto.AccountV2_EnvironmentRole,
) bool {
	if len(requested) != len(existing) {
		return false
	}
	existingByEnv := make(map[string]accountproto.AccountV2_Role_Environment, len(existing))
	for _, r := range existing {
		existingByEnv[r.EnvironmentId] = r.Role
	}
	for _, r := range requested {
		role, ok := existingByEnv[r.EnvironmentId]
		if !ok || role != r.Role {
			return false
		}
	}
	return true
}

// checkEnvironmentRolesInOrganization rejects environment roles that refer to
// environments outside the organization. Such a role never grants access,
// because environment access is resolved through the environment's own
// organization, but it would be stored and shown as if it did. Archived
// environments are accepted so existing roles can be kept on update.
func (s *AccountService) checkEnvironmentRolesInOrganization(
	ctx context.Context,
	organizationID string,
	environmentRoles []*accountproto.AccountV2_EnvironmentRole,
) error {
	if len(environmentRoles) == 0 {
		return nil
	}
	environments, err := s.listEnvironmentsByOrganizationIDWithArchived(ctx, organizationID, nil)
	if err != nil {
		s.logger.Error(
			"Failed to list the organization's environments",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationID", organizationID),
			)...,
		)
		return api.NewGRPCStatus(err).Err()
	}
	environmentIDs := make(map[string]struct{}, len(environments))
	for _, environment := range environments {
		environmentIDs[environment.Id] = struct{}{}
	}
	for _, environmentRole := range environmentRoles {
		if _, ok := environmentIDs[environmentRole.EnvironmentId]; ok {
			continue
		}
		s.logger.Warn(
			"Rejected an environment role for an environment outside the organization",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.String("organizationID", organizationID),
				zap.String("environmentID", environmentRole.EnvironmentId),
			)...,
		)
		return statusEnvRoleOutsideOrganization.Err()
	}
	return nil
}
