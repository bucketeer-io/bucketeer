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
	"regexp"
	"strconv"
	"strings"

	"github.com/bucketeer-io/bucketeer/v2/pkg/account/command"
	"github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
)

var (
	// nolint:lll
	emailRegex           = regexp.MustCompile("^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$")
	maxAccountNameLength = 250
)

func verifyEmailFormat(email string) bool {
	return emailRegex.MatchString(email)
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

func validateCreateAPIKeyRequest(req *accountproto.CreateAPIKeyRequest) error {
	if req.Name == "" {
		return statusMissingAPIKeyName.Err()
	}
	if req.Maintainer != "" && !verifyEmailFormat(req.Maintainer) {
		return statusInvalidEmail.Err()
	}
	return nil
}

func validateCreateAccountV2Request(
	req *accountproto.CreateAccountV2Request,
) error {
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if !verifyEmailFormat(req.Email) {
		return statusInvalidEmail.Err()
	}
	if req.OrganizationRole == accountproto.AccountV2_Role_Organization_UNASSIGNED {
		return statusInvalidOrganizationRole.Err()
	}
	if req.OrganizationRole == accountproto.AccountV2_Role_Organization_MEMBER {
		if len(req.EnvironmentRoles) == 0 {
			return statusInvalidEnvironmentRole.Err()
		}
	}
	// An UNASSIGNED role grants nothing and is rejected on update already.
	for _, r := range req.EnvironmentRoles {
		if r.Role == accountproto.AccountV2_Role_Environment_UNASSIGNED {
			return statusInvalidEnvironmentRole.Err()
		}
	}
	return nil
}

func validateUpdateAccountV2Request(
	req *accountproto.UpdateAccountV2Request,
) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if !verifyEmailFormat(req.Email) {
		return statusInvalidEmail.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	if req.FirstName != nil {
		newFirstName := strings.TrimSpace(req.FirstName.Value)
		if newFirstName == "" {
			return statusFirstNameIsEmpty.Err()
		}
		if len(newFirstName) > maxAccountNameLength {
			return statusInvalidFirstName.Err()
		}
	}
	if req.LastName != nil {
		newLastName := strings.TrimSpace(req.LastName.Value)
		if newLastName == "" {
			return statusLastNameIsEmpty.Err()
		}
		if len(newLastName) > maxAccountNameLength {
			return statusInvalidLastName.Err()
		}
	}
	if req.Language != nil {
		if req.Language.Value == "" {
			return statusLanguageIsEmpty.Err()
		}
	}
	if req.Avatar != nil && len(req.Avatar.AvatarImage) > domain.MaxAvatarImageBytes {
		return statusAvatarImageTooLarge.Err()
	}
	if req.OrganizationRole != nil && req.OrganizationRole.Role == accountproto.AccountV2_Role_Organization_UNASSIGNED {
		return statusInvalidOrganizationRole.Err()
	}
	for _, r := range req.EnvironmentRoles {
		if r.Role == accountproto.AccountV2_Role_Environment_UNASSIGNED {
			return statusInvalidEnvironmentRole.Err()
		}
	}
	return nil
}

func validateEnableAccountV2Request(req *accountproto.EnableAccountV2Request) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if !verifyEmailFormat(req.Email) {
		return statusInvalidEmail.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	return nil
}

func validateDisableAccountV2Request(req *accountproto.DisableAccountV2Request) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if !verifyEmailFormat(req.Email) {
		return statusInvalidEmail.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	return nil
}

func validateDeleteAccountV2Request(req *accountproto.DeleteAccountV2Request) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if !verifyEmailFormat(req.Email) {
		return statusInvalidEmail.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	return nil
}

func validateGetAccountV2Request(req *accountproto.GetAccountV2Request) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if !verifyEmailFormat(req.Email) {
		return statusInvalidEmail.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	return nil
}

func validateGetAccountV2ByEnvironmentIDRequest(
	req *accountproto.GetAccountV2ByEnvironmentIDRequest,
) error {
	// We don't check the environmentID because there is environment with empty ID.
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if !verifyEmailFormat(req.Email) {
		return statusInvalidEmail.Err()
	}
	return nil
}

func validateCreateSearchFilterRequest(
	req *accountproto.CreateSearchFilterRequest,
) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	if req.Command == nil {
		return statusNoCommand.Err()
	}
	if req.Command.Name == "" {
		return statusSearchFilterNameIsEmpty.Err()
	}
	if req.Command.Query == "" {
		return statusSearchFilterQueryIsEmpty.Err()
	}
	if req.Command.FilterTargetType == accountproto.FilterTargetType_UNKNOWN {
		return statusSearchFilterTargetTypeIsRequired.Err()
	}
	return nil
}

func validateUpdateSearchFilterRequest(
	req *accountproto.UpdateSearchFilterRequest,
	commands []command.Command,
) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}

	if len(commands) == 0 {
		return statusNoCommand.Err()
	}
	for _, cmd := range commands {
		switch cmd := cmd.(type) {
		case *accountproto.ChangeSearchFilterNameCommand:
			if err := validateChangeSearchFilterId(cmd.Id); err != nil {
				return err
			}
			if cmd.Name == "" {
				return statusSearchFilterNameIsEmpty.Err()
			}
		case *accountproto.ChangeSearchFilterQueryCommand:
			if err := validateChangeSearchFilterId(cmd.Id); err != nil {
				return err
			}
			if cmd.Query == "" {
				return statusSearchFilterQueryIsEmpty.Err()
			}
		case *accountproto.ChangeDefaultSearchFilterCommand:
			if err := validateChangeSearchFilterId(cmd.Id); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateChangeSearchFilterId(id string) error {
	if id == "" {
		return statusSearchFilterIDIsEmpty.Err()
	}
	return nil
}

func validateDeleteSearchFilterRequest(
	req *accountproto.DeleteSearchFilterRequest,
) error {
	if req.Email == "" {
		return statusEmailIsEmpty.Err()
	}
	if req.OrganizationId == "" {
		return statusMissingOrganizationID.Err()
	}
	if req.Command == nil {
		return statusNoCommand.Err()
	}
	if req.Command.Id == "" {
		return statusSearchFilterIDIsEmpty.Err()
	}
	return nil
}

func validateUpdateAPIKeyRequest(req *accountproto.UpdateAPIKeyRequest) error {
	if req.Id == "" {
		return statusMissingAPIKeyID.Err()
	}
	return nil
}
