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

package authz

import (
	"context"
	"errors"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

type accountStorageLoader struct {
	accountStorage v2as.AccountStorage
}

// NewAccountLoader loads accounts from the account storage.
func NewAccountLoader(accountStorage v2as.AccountStorage) AccountLoader {
	return &accountStorageLoader{accountStorage: accountStorage}
}

func (l *accountStorageLoader) Account(
	ctx context.Context,
	email string,
	scope ScopeID,
) (*accountproto.AccountV2, error) {
	switch scope.Kind {
	case OrganizationScope:
		account, err := l.accountStorage.GetAccountV2(ctx, email, scope.ID)
		if err != nil {
			return nil, notFoundStatus(err, v2as.ErrAccountNotFound)
		}
		return account.AccountV2, nil
	case EnvironmentScope, OrganizationOfEnvironmentScope:
		account, err := l.accountStorage.GetAccountV2ByEnvironmentID(ctx, email, scope.ID)
		if err != nil {
			return nil, notFoundStatus(err, v2as.ErrAccountNotFound)
		}
		return account.AccountV2, nil
	default:
		return nil, status.Errorf(codes.Internal, "authz: no account lookup for the %s scope", scope.Kind)
	}
}

// SystemAdmin loads the caller's enabled account in a system admin organization.
func (l *accountStorageLoader) SystemAdmin(ctx context.Context, email string) (*accountproto.AccountV2, error) {
	accountsWithOrg, err := l.accountStorage.GetAccountsWithOrganization(ctx, email)
	if err != nil {
		return nil, err
	}
	var account *accountproto.AccountV2
	for _, accWithOrg := range accountsWithOrg {
		org := accWithOrg.Organization
		if !org.SystemAdmin || org.Disabled || org.Archived || accWithOrg.AccountV2.Disabled {
			continue
		}
		if account == nil || org.Id < account.OrganizationId {
			account = accWithOrg.AccountV2
		}
	}
	if account == nil {
		return nil, status.Error(codes.NotFound, "authz: no system admin account")
	}
	return account, nil
}

type storageLookups struct {
	projectStorage     v2es.ProjectStorage
	environmentStorage v2es.EnvironmentStorage
}

// NewLookups finds scopes in the environment storage.
func NewLookups(projectStorage v2es.ProjectStorage, environmentStorage v2es.EnvironmentStorage) Lookups {
	return &storageLookups{projectStorage: projectStorage, environmentStorage: environmentStorage}
}

func (l *storageLookups) OrganizationOfProject(ctx context.Context, projectID string) (string, error) {
	project, err := l.projectStorage.GetProject(ctx, projectID)
	if err != nil {
		return "", notFoundStatus(err, v2es.ErrProjectNotFound)
	}
	return project.OrganizationId, nil
}

const environmentPageSize = 500

func (l *storageLookups) EnvironmentsOfOrganization(ctx context.Context, organizationID string) ([]string, error) {
	var ids []string
	cursor := ""
	for {
		environments, nextOffset, _, err := l.environmentStorage.ListEnvironmentsV2(ctx, v2es.ListEnvironmentsV2Params{
			OrganizationID: organizationID,
			PageSize:       environmentPageSize,
			Cursor:         cursor,
		})
		if err != nil {
			return nil, err
		}
		for _, environment := range environments {
			ids = append(ids, environment.Id)
		}
		if len(environments) < environmentPageSize {
			return ids, nil
		}
		cursor = strconv.Itoa(nextOffset)
	}
}

// notFoundStatus maps the storage's not-found error to a NotFound status and keeps any other error.
func notFoundStatus(err, notFound error) error {
	if errors.Is(err, notFound) {
		return status.Error(codes.NotFound, err.Error())
	}
	return err
}
