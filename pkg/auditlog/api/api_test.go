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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	accountclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	v2asmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	v2als "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/storage/v2"
	v2alsmock "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/storage/v2/mock"
	domainevent "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	"github.com/bucketeer-io/bucketeer/v2/pkg/locale"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/auditlog"
	domaineventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

func TestNewAuditLogService(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()
	accountClientMock := accountclientmock.NewMockClient(mockController)
	accountStorageMock := v2asmock.NewMockAccountStorage(mockController)
	auditLogStorageMock := v2alsmock.NewMockAuditLogStorage(mockController)
	logger := zap.NewNop()
	s := NewAuditLogService(
		accountClientMock,
		accountStorageMock,
		auditLogStorageMock,
		WithLogger(logger),
	)
	assert.IsType(t, &auditlogService{}, s)
}

func TestGetAuditLog(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		service     *auditlogService
		context     context.Context
		setup       func(*auditlogService)
		input       *proto.GetAuditLogRequest
		expected    *proto.GetAuditLogResponse
		expectedErr error
	}{
		{
			desc:    "err: missing environment_id and organization_id",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup:   nil,
			input: &proto.GetAuditLogRequest{
				Id: "id-1",
			},
			expected:    nil,
			expectedErr: statusMissingEnvironmentOrOrganization.Err(),
		},
		{
			desc:    "errPermissionDenied",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_UNASSIGNED, accountproto.AccountV2_Role_Environment_UNASSIGNED),
			context: createContextWithToken(t, false),
			setup:   func(s *auditlogService) {},
			input: &proto.GetAuditLogRequest{
				Id:            "id-1",
				EnvironmentId: "env-1",
			},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "errPermissionDenied: organization member",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_MEMBER),
			context: createContextWithToken(t, false),
			setup:   func(s *auditlogService) {},
			input: &proto.GetAuditLogRequest{
				Id:             "id-1",
				OrganizationId: "org-1",
			},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success: system admin without organization membership",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_UNASSIGNED),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().GetAuditLog(
					gomock.Any(), "id-1", "", "org-1",
				).Return(&proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "test@bucketeer.io",
					},
				}, nil)
			},
			input: &proto.GetAuditLogRequest{
				Id:             "id-1",
				OrganizationId: "org-1",
			},
			expected: &proto.GetAuditLogResponse{
				AuditLog: &proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "test@bucketeer.io",
					},
					LocalizedMessage: domainevent.LocalizedMessage(domaineventproto.Event_UNKNOWN, locale.NewLocalizer(context.Background())),
				},
			},
			expectedErr: nil,
		},
		{
			desc:    "success: public api editor key obfuscated",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_UNASSIGNED),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().GetAuditLog(
					gomock.Any(), "id-1", "", "org-1",
				).Return(&proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "maintainer@bucketeer.io",
						PublicApiEditor: &domaineventproto.Editor_PublicAPIEditor{
							Token:      "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
							Maintainer: "maintainer@bucketeer.io",
							Name:       "key-1",
						},
					},
				}, nil)
			},
			input: &proto.GetAuditLogRequest{
				Id:             "id-1",
				OrganizationId: "org-1",
			},
			expected: &proto.GetAuditLogResponse{
				AuditLog: &proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "maintainer@bucketeer.io",
						PublicApiEditor: &domaineventproto.Editor_PublicAPIEditor{
							Token:      "0123....cdef",
							Maintainer: "maintainer@bucketeer.io",
							Name:       "key-1",
						},
					},
					LocalizedMessage: domainevent.LocalizedMessage(domaineventproto.Event_UNKNOWN, locale.NewLocalizer(context.Background())),
				},
			},
			expectedErr: nil,
		},
		{
			desc:    "success: environment and organization scope combined",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_ADMIN),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				// The environment scope is authorized on its own, so the caller's
				// account is also resolved for the requested environment.
				s.accountClient.(*accountclientmock.MockClient).EXPECT().GetAccountV2ByEnvironmentID(
					gomock.Any(), gomock.Any(),
				).Return(&accountproto.GetAccountV2ByEnvironmentIDResponse{
					Account: &accountproto.AccountV2{
						Email:            "email",
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
					},
				}, nil)
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().GetAuditLog(
					gomock.Any(), "id-1", "env-1", "org-1",
				).Return(&proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "test@bucketeer.io",
					},
				}, nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{}, nil)
			},
			input: &proto.GetAuditLogRequest{
				Id:             "id-1",
				EnvironmentId:  "env-1",
				OrganizationId: "org-1",
			},
			expected: &proto.GetAuditLogResponse{
				AuditLog: &proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "test@bucketeer.io",
					},
					LocalizedMessage: domainevent.LocalizedMessage(domaineventproto.Event_UNKNOWN, locale.NewLocalizer(context.Background())),
				},
			},
			expectedErr: nil,
		},
		{
			desc:    "success: organization audit log",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_ADMIN),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().GetAuditLog(
					gomock.Any(), "id-1", "", "org-1",
				).Return(&proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "test@bucketeer.io",
					},
				}, nil)
			},
			input: &proto.GetAuditLogRequest{
				Id:             "id-1",
				OrganizationId: "org-1",
			},
			expected: &proto.GetAuditLogResponse{
				AuditLog: &proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "test@bucketeer.io",
					},
					LocalizedMessage: domainevent.LocalizedMessage(domaineventproto.Event_UNKNOWN, locale.NewLocalizer(context.Background())),
				},
			},
			expectedErr: nil,
		},
		{
			desc:    "err: missing ID",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup:   nil,
			input: &proto.GetAuditLogRequest{
				Id:            "",
				EnvironmentId: "env-1",
			},
			expected:    nil,
			expectedErr: statusMissingID.Err(),
		},
		{
			desc:    "err: ErrInternal",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().GetAuditLog(
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.AuditlogPackageName, "internal"))
			},
			input: &proto.GetAuditLogRequest{
				Id:            "id-1",
				EnvironmentId: "env-1",
			},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AuditlogPackageName, "internal")).Err(),
		},
		{
			desc:    "success",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().GetAuditLog(
					gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
				).Return(&proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email: "test@bucketeer.io",
					},
				}, nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{
					{
						Email:       "test@bucketeer.io",
						AvatarImage: []byte{0x1},
					},
				}, nil)
			},
			input: &proto.GetAuditLogRequest{
				Id:            "id-1",
				EnvironmentId: "env-1",
			},
			expected: &proto.GetAuditLogResponse{
				AuditLog: &proto.AuditLog{
					Id: "id-1",
					Editor: &domaineventproto.Editor{
						Email:       "test@bucketeer.io",
						AvatarImage: []byte{0x1},
					},
					LocalizedMessage: domainevent.LocalizedMessage(domaineventproto.Event_UNKNOWN, locale.NewLocalizer(context.Background())),
				},
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := p.service
			if p.setup != nil {
				p.setup(s)
			}
			ctx := p.context
			ctx = metadata.NewIncomingContext(ctx, metadata.MD{
				"accept-language": []string{"en"},
			})

			actual, err := s.GetAuditLog(ctx, p.input)
			if err != nil {
				assert.Equal(t, p.expectedErr, err)
				return
			}
			assert.Equal(t, p.expected.AuditLog, actual.AuditLog)
		})
	}
}

func TestListAuditLogs(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		service     *auditlogService
		context     context.Context
		setup       func(*auditlogService)
		input       *proto.ListAuditLogsRequest
		expected    *proto.ListAuditLogsResponse
		expectedErr error
	}{
		{
			desc:        "err: ErrInvalidCursor",
			service:     newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context:     createContextWithToken(t, true),
			setup:       nil,
			input:       &proto.ListAuditLogsRequest{Cursor: "XXX", EnvironmentId: "ns0"},
			expected:    nil,
			expectedErr: statusInvalidCursor.Err(),
		},
		{
			desc:    "err: ErrInternal",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(), gomock.Any(),
				).Return(nil, 0, int64(0), pkgErr.NewErrorInternal(pkgErr.AuditlogPackageName, "internal"))
			},
			input:       &proto.ListAuditLogsRequest{EnvironmentId: "ns0"},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AuditlogPackageName, "internal")).Err(),
		},
		{
			desc:        "errPermissionDenied",
			service:     newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_UNASSIGNED, accountproto.AccountV2_Role_Environment_UNASSIGNED),
			context:     createContextWithToken(t, false),
			setup:       func(s *auditlogService) {},
			input:       &proto.ListAuditLogsRequest{PageSize: 2, Cursor: "", EnvironmentId: "ns0"},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(), gomock.Any(),
				).Return(createAuditLogs(t), 2, int64(10), nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{}, nil)
			},
			input:       &proto.ListAuditLogsRequest{PageSize: 2, Cursor: "", EnvironmentId: "ns0"},
			expected:    &proto.ListAuditLogsResponse{AuditLogs: createAuditLogs(t), Cursor: "2", TotalCount: 10},
			expectedErr: nil,
		},
		{
			desc:    "success with default page size when page_size is 0",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(),
					v2als.ListAuditLogsParams{
						EnvironmentID:  "ns0",
						OrderBy:        proto.ListAuditLogsRequest_DEFAULT,
						OrderDirection: proto.ListAuditLogsRequest_DESC,
						PageSize:       200,
						Cursor:         "0",
					},
				).Return(createAuditLogs(t), 200, int64(10), nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{}, nil)
			},
			input:       &proto.ListAuditLogsRequest{PageSize: 0, Cursor: "", EnvironmentId: "ns0"},
			expected:    &proto.ListAuditLogsResponse{AuditLogs: createAuditLogs(t), Cursor: "200", TotalCount: 10},
			expectedErr: nil,
		},
		{
			desc:    "success with Viewer Account",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_MEMBER, accountproto.AccountV2_Role_Environment_VIEWER),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(), gomock.Any(),
				).Return(createAuditLogs(t), 2, int64(10), nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{}, nil)
			},
			input:       &proto.ListAuditLogsRequest{PageSize: 2, Cursor: "", EnvironmentId: "ns0"},
			expected:    &proto.ListAuditLogsResponse{AuditLogs: createAuditLogs(t), Cursor: "2", TotalCount: 10},
			expectedErr: nil,
		},
		{
			desc:    "success: page size exceeds maximum",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(),
					v2als.ListAuditLogsParams{
						EnvironmentID:  "ns0",
						OrderBy:        proto.ListAuditLogsRequest_TIMESTAMP,
						OrderDirection: proto.ListAuditLogsRequest_DESC,
						PageSize:       200,
						Cursor:         "0",
					},
				).Return(createAuditLogs(t), 200, int64(10), nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{}, nil)
			},
			input: &proto.ListAuditLogsRequest{
				PageSize:       1000,
				EnvironmentId:  "ns0",
				OrderBy:        proto.ListAuditLogsRequest_TIMESTAMP,
				OrderDirection: proto.ListAuditLogsRequest_DESC,
			},
			expected: &proto.ListAuditLogsResponse{
				AuditLogs:  createAuditLogs(t),
				Cursor:     "200",
				TotalCount: 10,
			},
			expectedErr: nil,
		},
		{
			desc:        "err: missing environment_id and organization_id",
			service:     newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context:     createContextWithToken(t, true),
			setup:       nil,
			input:       &proto.ListAuditLogsRequest{PageSize: 2},
			expected:    nil,
			expectedErr: statusMissingEnvironmentOrOrganization.Err(),
		},
		{
			desc:        "errPermissionDenied: organization member",
			service:     newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_MEMBER),
			context:     createContextWithToken(t, false),
			setup:       func(s *auditlogService) {},
			input:       &proto.ListAuditLogsRequest{PageSize: 2, OrganizationId: "org-1"},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success: system admin without organization membership",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_UNASSIGNED),
			context: createContextWithToken(t, true),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(),
					v2als.ListAuditLogsParams{
						EnvironmentID:  "env-1",
						OrganizationID: "org-1",
						OrderBy:        proto.ListAuditLogsRequest_DEFAULT,
						OrderDirection: proto.ListAuditLogsRequest_DESC,
						PageSize:       2,
						Cursor:         "0",
					},
				).Return(createAuditLogs(t), 2, int64(10), nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{}, nil)
			},
			input: &proto.ListAuditLogsRequest{
				PageSize:       2,
				EnvironmentId:  "env-1",
				OrganizationId: "org-1",
			},
			expected:    &proto.ListAuditLogsResponse{AuditLogs: createAuditLogs(t), Cursor: "2", TotalCount: 10},
			expectedErr: nil,
		},
		{
			desc:    "success: organization scope",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_ADMIN),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				entityType := int32(domaineventproto.Event_ORGANIZATION)
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(),
					v2als.ListAuditLogsParams{
						OrganizationID: "org-1",
						EntityType:     &entityType,
						OrderBy:        proto.ListAuditLogsRequest_DEFAULT,
						OrderDirection: proto.ListAuditLogsRequest_DESC,
						PageSize:       2,
						Cursor:         "0",
					},
				).Return(createAuditLogs(t), 2, int64(10), nil)
			},
			input: &proto.ListAuditLogsRequest{
				PageSize:       2,
				OrganizationId: "org-1",
				EntityType:     wrapperspb.Int32(int32(domaineventproto.Event_ORGANIZATION)),
			},
			expected:    &proto.ListAuditLogsResponse{AuditLogs: createAuditLogs(t), Cursor: "2", TotalCount: 10},
			expectedErr: nil,
		},
		{
			desc:    "success: environment and organization scope combined",
			service: newAuditLogServiceWithGetAccountMock(t, mockController, accountproto.AccountV2_Role_Organization_ADMIN),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				// The environment scope is authorized on its own, so the caller's
				// account is also resolved for the requested environment.
				s.accountClient.(*accountclientmock.MockClient).EXPECT().GetAccountV2ByEnvironmentID(
					gomock.Any(), gomock.Any(),
				).Return(&accountproto.GetAccountV2ByEnvironmentIDResponse{
					Account: &accountproto.AccountV2{
						Email:            "email",
						OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
					},
				}, nil)
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(),
					v2als.ListAuditLogsParams{
						EnvironmentID:  "env-1",
						OrganizationID: "org-1",
						OrderBy:        proto.ListAuditLogsRequest_DEFAULT,
						OrderDirection: proto.ListAuditLogsRequest_DESC,
						PageSize:       2,
						Cursor:         "0",
					},
				).Return(createAuditLogs(t), 2, int64(10), nil)
				s.accountStorage.(*v2asmock.MockAccountStorage).EXPECT().GetAvatarAccountsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*accountproto.AccountV2{}, nil)
			},
			input: &proto.ListAuditLogsRequest{
				PageSize:       2,
				EnvironmentId:  "env-1",
				OrganizationId: "org-1",
			},
			expected:    &proto.ListAuditLogsResponse{AuditLogs: createAuditLogs(t), Cursor: "2", TotalCount: 10},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := p.service
			if p.setup != nil {
				p.setup(s)
			}
			ctx := p.context
			ctx = metadata.NewIncomingContext(ctx, metadata.MD{
				"accept-language": []string{"ja"},
			})

			actual, err := s.ListAuditLogs(ctx, p.input)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestListFeatureHistory(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	patterns := []struct {
		desc        string
		service     *auditlogService
		context     context.Context
		setup       func(*auditlogService)
		input       *proto.ListFeatureHistoryRequest
		expected    *proto.ListFeatureHistoryResponse
		expectedErr error
	}{
		{
			desc:        "err: ErrMissingEnvironmentID",
			service:     newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context:     createContextWithToken(t, false),
			setup:       nil,
			input:       &proto.ListFeatureHistoryRequest{},
			expected:    nil,
			expectedErr: statusMissingEnvironmentID.Err(),
		},
		{
			desc:        "err: ErrInvalidCursor",
			service:     newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context:     createContextWithToken(t, false),
			setup:       nil,
			input:       &proto.ListFeatureHistoryRequest{Cursor: "XXX", EnvironmentId: "ns0"},
			expected:    nil,
			expectedErr: statusInvalidCursor.Err(),
		},
		{
			desc:    "err: ErrInternal",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(), gomock.Any(),
				).Return(nil, 0, int64(0), pkgErr.NewErrorInternal(pkgErr.AuditlogPackageName, "internal"))
			},
			input:       &proto.ListFeatureHistoryRequest{EnvironmentId: "ns0"},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.AuditlogPackageName, "internal")).Err(),
		},
		{
			desc:    "errPermissionDenied",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_UNASSIGNED, accountproto.AccountV2_Role_Environment_UNASSIGNED),
			context: createContextWithTokenRoleUnassigned(t),
			setup:   func(s *auditlogService) {},
			input: &proto.ListFeatureHistoryRequest{
				FeatureId: "fid-1", PageSize: 2, Cursor: "", EnvironmentId: "ns0",
			},
			expected:    nil,
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc:    "success",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(), gomock.Any(),
				).Return(createAuditLogs(t), 2, int64(10), nil)
			},
			input: &proto.ListFeatureHistoryRequest{
				FeatureId: "fid-1", PageSize: 2, Cursor: "", EnvironmentId: "ns0",
			},
			expected:    &proto.ListFeatureHistoryResponse{AuditLogs: createAuditLogs(t), Cursor: "2", TotalCount: int64(10)},
			expectedErr: nil,
		},
		{
			desc:    "success with viewer account",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_MEMBER, accountproto.AccountV2_Role_Environment_VIEWER),
			context: createContextWithTokenRoleUnassigned(t),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(), gomock.Any(),
				).Return(createAuditLogs(t), 2, int64(10), nil)
			},
			input: &proto.ListFeatureHistoryRequest{
				FeatureId: "fid-1", PageSize: 2, Cursor: "", EnvironmentId: "ns0",
			},
			expected:    &proto.ListFeatureHistoryResponse{AuditLogs: createAuditLogs(t), Cursor: "2", TotalCount: int64(10)},
			expectedErr: nil,
		},
		{
			desc:    "success with default page size when page_size is 0",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				entityType := int32(domaineventproto.Event_FEATURE)
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(),
					v2als.ListAuditLogsParams{
						EnvironmentID:  "ns0",
						EntityType:     &entityType,
						EntityID:       "fid-1",
						OrderBy:        proto.ListAuditLogsRequest_DEFAULT,
						OrderDirection: proto.ListAuditLogsRequest_DESC,
						PageSize:       200,
						Cursor:         "0",
					},
				).Return(createAuditLogs(t), 200, int64(10), nil)
			},
			input: &proto.ListFeatureHistoryRequest{
				FeatureId: "fid-1", PageSize: 0, Cursor: "", EnvironmentId: "ns0",
			},
			expected:    &proto.ListFeatureHistoryResponse{AuditLogs: createAuditLogs(t), Cursor: "200", TotalCount: int64(10)},
			expectedErr: nil,
		},
		{
			desc:    "success: public api editor key obfuscated",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(), gomock.Any(),
				).Return(createPublicAPIAuditLogs(t, "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"), 2, int64(10), nil)
			},
			input:       &proto.ListFeatureHistoryRequest{FeatureId: "fid-1", EnvironmentId: "ns0"},
			expected:    &proto.ListFeatureHistoryResponse{AuditLogs: createPublicAPIAuditLogs(t, "0123....cdef"), Cursor: "2", TotalCount: int64(10)},
			expectedErr: nil,
		},
		{
			desc:    "success: page size exceeds maximum",
			service: newAuditLogServiceWithGetAccountByEnvironmentMock(t, mockController, accountproto.AccountV2_Role_Organization_OWNER, accountproto.AccountV2_Role_Environment_EDITOR),
			context: createContextWithToken(t, false),
			setup: func(s *auditlogService) {
				entityType := int32(domaineventproto.Event_FEATURE)
				s.auditLogStorage.(*v2alsmock.MockAuditLogStorage).EXPECT().ListAuditLogs(
					gomock.Any(),
					v2als.ListAuditLogsParams{
						EnvironmentID:  "ns0",
						EntityType:     &entityType,
						EntityID:       "fid-1",
						OrderBy:        proto.ListAuditLogsRequest_DEFAULT,
						OrderDirection: proto.ListAuditLogsRequest_DESC,
						PageSize:       200,
						Cursor:         "0",
					},
				).Return(createAuditLogs(t), 200, int64(10), nil)
			},
			input: &proto.ListFeatureHistoryRequest{
				FeatureId: "fid-1", PageSize: 1000, Cursor: "", EnvironmentId: "ns0",
			},
			expected:    &proto.ListFeatureHistoryResponse{AuditLogs: createAuditLogs(t), Cursor: "200", TotalCount: int64(10)},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := p.service
			if p.setup != nil {
				p.setup(s)
			}
			ctx := p.context
			ctx = metadata.NewIncomingContext(ctx, metadata.MD{
				"accept-language": []string{"ja"},
			})

			actual, err := s.ListFeatureHistory(ctx, p.input)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func newAuditLogServiceWithGetAccountByEnvironmentMock(t *testing.T, mockController *gomock.Controller, ro accountproto.AccountV2_Role_Organization, re accountproto.AccountV2_Role_Environment) *auditlogService {
	t.Helper()
	logger, err := log.NewLogger()
	require.NoError(t, err)
	accountClientMock := accountclientmock.NewMockClient(mockController)
	ar := &accountproto.GetAccountV2ByEnvironmentIDResponse{
		Account: &accountproto.AccountV2{
			Email:            "email",
			OrganizationRole: ro,
			EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
				{
					EnvironmentId: "ns0",
					Role:          re,
				},
			},
		},
	}
	accountClientMock.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any()).Return(ar, nil).AnyTimes()
	return &auditlogService{
		accountClient:   accountClientMock,
		accountStorage:  v2asmock.NewMockAccountStorage(mockController),
		auditLogStorage: v2alsmock.NewMockAuditLogStorage(mockController),
		logger:          logger.Named("api"),
	}
}

func newAuditLogServiceWithGetAccountMock(
	t *testing.T,
	mockController *gomock.Controller,
	ro accountproto.AccountV2_Role_Organization,
) *auditlogService {
	t.Helper()
	logger, err := log.NewLogger()
	require.NoError(t, err)
	accountClientMock := accountclientmock.NewMockClient(mockController)
	ar := &accountproto.GetAccountV2Response{
		Account: &accountproto.AccountV2{
			Email:            "email",
			OrganizationRole: ro,
		},
	}
	accountClientMock.EXPECT().GetAccountV2(gomock.Any(), gomock.Any()).Return(ar, nil).AnyTimes()
	return &auditlogService{
		accountClient:   accountClientMock,
		accountStorage:  v2asmock.NewMockAccountStorage(mockController),
		auditLogStorage: v2alsmock.NewMockAuditLogStorage(mockController),
		logger:          logger.Named("api"),
	}
}

func createAuditLogs(t *testing.T) []*proto.AuditLog {
	t.Helper()
	ctx := context.TODO()
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})
	localizer := locale.NewLocalizer(ctx)
	msgUnknown := domainevent.LocalizedMessage(domaineventproto.Event_UNKNOWN, localizer)
	return []*proto.AuditLog{
		{Id: "id-0", LocalizedMessage: msgUnknown, Editor: &domaineventproto.Editor{}},
		{Id: "id-1", LocalizedMessage: msgUnknown, Editor: &domaineventproto.Editor{}},
	}
}

func createPublicAPIAuditLogs(t *testing.T, apiKey string) []*proto.AuditLog {
	t.Helper()
	auditlogs := createAuditLogs(t)
	auditlogs[0].Editor = &domaineventproto.Editor{
		Email: "maintainer@bucketeer.io",
		PublicApiEditor: &domaineventproto.Editor_PublicAPIEditor{
			Token:      apiKey,
			Maintainer: "maintainer@bucketeer.io",
			Name:       "key-1",
		},
	}
	return auditlogs
}

func createContextWithToken(t *testing.T, isSystemAdmin bool) context.Context {
	t.Helper()
	token := &token.AccessToken{
		Email:         "test@example.com",
		IsSystemAdmin: isSystemAdmin,
	}
	ctx := context.TODO()
	return context.WithValue(ctx, rpc.AccessTokenKey, token)
}

func createContextWithTokenRoleUnassigned(t *testing.T) context.Context {
	t.Helper()
	token := &token.AccessToken{
		Email: "test@example.com",
	}
	ctx := context.TODO()
	return context.WithValue(ctx, rpc.AccessTokenKey, token)
}

func TestSanitizeEvents(t *testing.T) {
	t.Parallel()
	resolvable, err := anypb.New(&domaineventproto.AccountV2CreatedEvent{})
	require.NoError(t, err)
	legacy := &anypb.Any{TypeUrl: "type.googleapis.com/bucketeer.event.domain.AccountCreatedEvent"}
	logs := []*proto.AuditLog{
		{Id: "id-1", Event: resolvable},
		{Id: "id-2", Event: legacy},
		{Id: "id-3"},
	}
	sanitizeEvents(logs...)
	assert.NotNil(t, logs[0].Event)
	assert.Nil(t, logs[1].Event)
	assert.Nil(t, logs[2].Event)
}

func TestAttachEditorAvatars(t *testing.T) {
	t.Parallel()
	avatar := func(n int) []byte { return make([]byte, n) }
	accounts := map[string]*accountproto.AccountV2{
		"a@example.com":     {Email: "a@example.com", AvatarImage: avatar(10), AvatarFileType: "image/png"},
		"b@example.com":     {Email: "b@example.com", AvatarImage: avatar(20), AvatarFileType: "image/jpeg"},
		"c@example.com":     {Email: "c@example.com", AvatarImage: avatar(5), AvatarFileType: "image/png"},
		"empty@example.com": {Email: "empty@example.com"},
	}
	editor := func(email string) *domaineventproto.Editor {
		return &domaineventproto.Editor{Email: email}
	}
	apiKeyEditor := func(email string) *domaineventproto.Editor {
		return &domaineventproto.Editor{
			Email:           email,
			PublicApiEditor: &domaineventproto.Editor_PublicAPIEditor{Maintainer: email},
		}
	}
	patterns := []struct {
		desc                   string
		editors                []*domaineventproto.Editor
		maxBytes               int
		expectedSizes          []int // avatar size per row; 0 means no avatar
		expectedPublicAPISizes []int // avatar size in public_api_editor per row; nil means none on any row
		expectedSkipped        int
	}{
		{
			desc:          "one editor: only the first row carries the avatar",
			editors:       []*domaineventproto.Editor{editor("a@example.com"), editor("a@example.com"), editor("a@example.com")},
			maxBytes:      100,
			expectedSizes: []int{10, 0, 0},
		},
		{
			desc:          "several editors: the first row of each carries their avatar",
			editors:       []*domaineventproto.Editor{editor("a@example.com"), editor("b@example.com"), editor("a@example.com"), editor("b@example.com")},
			maxBytes:      100,
			expectedSizes: []int{10, 20, 0, 0},
		},
		{
			desc:          "editors without an account or an avatar are skipped without counting",
			editors:       []*domaineventproto.Editor{editor("unknown@example.com"), editor("empty@example.com"), editor("a@example.com")},
			maxBytes:      100,
			expectedSizes: []int{0, 0, 10},
		},
		{
			desc:            "an avatar that would go over the budget is left out, smaller ones still fit",
			editors:         []*domaineventproto.Editor{editor("a@example.com"), editor("b@example.com"), editor("c@example.com")},
			maxBytes:        15,
			expectedSizes:   []int{10, 0, 5},
			expectedSkipped: 1,
		},
		{
			desc:            "an avatar larger than the budget is left out on every row",
			editors:         []*domaineventproto.Editor{editor("b@example.com"), editor("b@example.com")},
			maxBytes:        15,
			expectedSizes:   []int{0, 0},
			expectedSkipped: 1,
		},
		{
			desc:          "an avatar that exactly fills the budget is kept",
			editors:       []*domaineventproto.Editor{editor("a@example.com")},
			maxBytes:      10,
			expectedSizes: []int{10},
		},
		{
			desc:                   "API key edits: the first row also carries the avatar in public_api_editor",
			editors:                []*domaineventproto.Editor{apiKeyEditor("a@example.com"), apiKeyEditor("a@example.com")},
			maxBytes:               100,
			expectedSizes:          []int{10, 0},
			expectedPublicAPISizes: []int{10, 0},
		},
		{
			desc:            "API key edits: both copies count towards the budget",
			editors:         []*domaineventproto.Editor{apiKeyEditor("a@example.com")},
			maxBytes:        15,
			expectedSizes:   []int{0},
			expectedSkipped: 1,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			auditlogs := make([]*proto.AuditLog, 0, len(p.editors))
			for _, e := range p.editors {
				auditlogs = append(auditlogs, &proto.AuditLog{Editor: e})
			}
			skipped := attachEditorAvatars(auditlogs, accounts, p.maxBytes)
			assert.Equal(t, p.expectedSkipped, skipped)
			for i, al := range auditlogs {
				assert.Len(t, al.Editor.AvatarImage, p.expectedSizes[i], "row %d", i)
				if p.expectedSizes[i] > 0 {
					assert.Equal(t, accounts[al.Editor.Email].AvatarFileType, al.Editor.AvatarFileType, "row %d", i)
				} else {
					assert.Empty(t, al.Editor.AvatarFileType, "row %d", i)
				}
				expectedPublicAPISize := 0
				if p.expectedPublicAPISizes != nil {
					expectedPublicAPISize = p.expectedPublicAPISizes[i]
				}
				assert.Len(t, al.Editor.GetPublicApiEditor().GetAvatarImage(), expectedPublicAPISize, "row %d", i)
			}
		})
	}
}
