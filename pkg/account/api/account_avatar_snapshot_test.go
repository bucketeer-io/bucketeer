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
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	accstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	auditlogdomain "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/domain"
	alstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

// An account that already has a large avatar can still be updated: the avatar
// stays on the account but is left out of the audit log and the published event.
func TestUpdateAccountV2OmitsAvatarFromSnapshots(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	avatar := bytes.Repeat([]byte{0xff, 0xd8, 0x01, 0x02}, 64*1024)

	ctx := createContextWithDefaultEditor(t, false)
	s := createAccountService(t, mockController, nil)
	s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
		gomock.Any(), gomock.Any(), gomock.Any(),
	).DoAndReturn(func(context.Context, string, string) (*domain.AccountV2, error) {
		return &domain.AccountV2{AccountV2: &accountproto.AccountV2{
			Email:            "bucketeer@example.com",
			FirstName:        "Test",
			LastName:         "User",
			Language:         "en",
			OrganizationId:   "org0",
			OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
			AvatarImage:      avatar,
			AvatarFileType:   "image/jpeg",
		}}, nil
	}).Times(2)
	s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
		return fn(ctx)
	})
	var stored *domain.AccountV2
	s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().UpdateAccountV2(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(_ context.Context, a *domain.AccountV2) error {
		stored = a
		return nil
	})
	var auditLog *auditlogdomain.AuditLog
	s.auditLogStorage.(*alstoragemock.MockAuditLogStorage).EXPECT().CreateAuditLog(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(_ context.Context, al *auditlogdomain.AuditLog) error {
		auditLog = al
		return nil
	})
	var event *eventproto.Event
	s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
		gomock.Any(), gomock.Any(),
	).DoAndReturn(func(_ context.Context, msg publisher.Message) error {
		event = msg.(*eventproto.Event)
		return nil
	})

	resp, err := s.UpdateAccountV2(ctx, &accountproto.UpdateAccountV2Request{
		Email:          "bucketeer@example.com",
		OrganizationId: "org0",
		FirstName:      wrapperspb.String("newFirstName"),
	})
	require.NoError(t, err)

	assert.Equal(t, avatar, stored.AvatarImage, "the stored account keeps its avatar")
	assert.Equal(t, avatar, resp.Account.AvatarImage, "the response keeps the avatar")
	require.NotNil(t, auditLog)
	require.NotNil(t, event)
	snapshots := map[string]string{
		"audit log entity data":          auditLog.EntityData,
		"audit log previous entity data": auditLog.PreviousEntityData,
		"event entity data":              event.EntityData,
		"event previous entity data":     event.PreviousEntityData,
	}
	for name, data := range snapshots {
		var snapshot map[string]interface{}
		require.NoError(t, json.Unmarshal([]byte(data), &snapshot), name)
		assert.Nil(t, snapshot["avatar_image"], name)
		assert.Equal(t, "image/jpeg", snapshot["avatar_file_type"], name)
		assert.Equal(t, "bucketeer@example.com", snapshot["email"], name)
	}
	assert.Contains(t, auditLog.EntityData, "newFirstName")
	assert.Contains(t, auditLog.PreviousEntityData, `"first_name": "Test"`)
}
