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
	"strings"
	"testing"

	protobuf "google.golang.org/protobuf/proto"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/wrapperspb"

	acmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	v2acc "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	cachev3mock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/environment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2/mock"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	ftstorage "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	ftstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func mockAdminEnvAuth(s *EnvironmentService) {
	s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2ByEnvironmentID(
		gomock.Any(), gomock.Any(), gomock.Any(),
	).Return(&accdomain.AccountV2{
		AccountV2: &accountproto.AccountV2{
			Email:            "email",
			OrganizationRole: accountproto.AccountV2_Role_Organization_OWNER,
		},
	}, nil)
}

// errPublish is returned by the publisher mock to simulate a publish failure
// after the transaction has committed.
var errPublish = pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "publish error")

// errStorage is returned by storage mocks to simulate a failed write inside
// the transaction.
var errStorage = pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "storage error")

// errCommit simulates a transaction that fails to commit after the callback succeeded.
var errCommit = pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "commit error")

func TestGetEnvironmentV2(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		id          string
		expectedErr error
	}{
		{
			desc:        "err: missing id",
			id:          "",
			expectedErr: statusEnvironmentIDRequired.Err(),
		},
		{
			desc: "err: ErrEnvironmentNotFound",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil, v2es.ErrEnvironmentNotFound)
			},
			id:          "id-0",
			expectedErr: statusEnvironmentNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			id:          "id-1",
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(&domain.EnvironmentV2{}, nil)
			},
			id:          "id-3",
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			s := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(s)
			}
			req := &proto.GetEnvironmentV2Request{Id: p.id}
			resp, err := s.GetEnvironmentV2(ctx, req)
			assert.Equal(t, p.expectedErr, err)
			if err == nil {
				assert.NotNil(t, resp)
			}
		})
	}
}

func TestListEnvironmentsV2(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		input       *proto.ListEnvironmentsV2Request
		expected    *proto.ListEnvironmentsV2Response
		expectedErr error
	}{
		{
			desc:        "err: ErrInvalidCursor",
			input:       &proto.ListEnvironmentsV2Request{Cursor: "XXX"},
			expected:    nil,
			expectedErr: statusInvalidCursor.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().ListEnvironmentsV2(
					gomock.Any(), gomock.Any(),
				).Return(nil, 0, int64(0), pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			input:       &proto.ListEnvironmentsV2Request{},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().ListEnvironmentsV2(
					gomock.Any(), gomock.Any(),
				).Return([]*proto.EnvironmentV2{}, 0, int64(0), nil)
			},
			input:       &proto.ListEnvironmentsV2Request{PageSize: 2, Cursor: ""},
			expected:    &proto.ListEnvironmentsV2Response{Environments: []*proto.EnvironmentV2{}, Cursor: "0"},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(s)
			}
			actual, err := s.ListEnvironmentsV2(ctx, p.input)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestCreateEnvironmentV2(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	envExpectedTrue, err := domain.NewEnvironmentV2(
		"Env Name-dev01",
		"url-code-01",
		"description",
		"project-id01",
		"organization-id01",
		true,
		nil,
	)

	envExpectedFalse, err := domain.NewEnvironmentV2(
		"Env Name-dev01",
		"url-code-01",
		"description",
		"project-id01",
		"organization-id01",
		false,
		nil,
	)

	envExpectedTrue.Archived = false
	require.NoError(t, err)

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.CreateEnvironmentV2Request
		expected    *proto.EnvironmentV2
		expectedErr error
	}{
		{
			desc:  "err: ErrInvalidEnvironmentName: empty name",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name: "",
			},
			expectedErr: statusEnvironmentNameRequired.Err(),
		},
		{
			desc:  "err: ErrInvalidEnvironmentName: only space",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name: "    ",
			},
			expectedErr: statusEnvironmentNameRequired.Err(),
		},
		{
			desc:  "err: ErrInvalidEnvironmentName: max name length exceeded",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name: strings.Repeat("a", 51),
			},
			expectedErr: statusInvalidEnvironmentName.Err(),
		},
		{
			desc:  "err: ErrInvalidEnvironmentUrlCode: empty url code",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name:    "name",
				UrlCode: "",
			},
			expectedErr: statusInvalidEnvironmentUrlCode.Err(),
		},
		{
			desc:  "err: ErrInvalidEnvironmentUrlCode: can't use uppercase",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name:    "name",
				UrlCode: "URLCODE",
			},
			expectedErr: statusInvalidEnvironmentUrlCode.Err(),
		},
		{
			desc:  "err: ErrInvalidEnvironmentUrlCode: can't use space",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name:    "name",
				UrlCode: "url code",
			},
			expectedErr: statusInvalidEnvironmentUrlCode.Err(),
		},
		{
			desc:  "err: ErrInvalidEnvironmentUrlCode: max url code length exceeded",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name:    "name",
				UrlCode: strings.Repeat("a", 51),
			},
			expectedErr: statusInvalidEnvironmentUrlCode.Err(),
		},
		{
			desc:  "err: ErrProjectIDRequired",
			setup: nil,
			req: &proto.CreateEnvironmentV2Request{
				Name:      "name",
				UrlCode:   "url-code",
				ProjectId: "",
			},
			expectedErr: statusProjectIDRequired.Err(),
		},
		{
			desc: "err: ErrProjectNotFound",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(nil, v2es.ErrProjectNotFound)
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:      "name",
				UrlCode:   "url-code",
				ProjectId: "project-id",
			},
			expectedErr: statusProjectNotFound.Err(),
		},
		{
			desc: "err: ErrEnvironmentAlreadyExists",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Project{
					Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
				}, nil)
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrEnvironmentAlreadyExists)
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:      "name",
				UrlCode:   "url-code",
				ProjectId: "project-id",
			},
			expectedErr: statusEnvironmentAlreadyExists.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:      "name",
				UrlCode:   "url-code",
				ProjectId: "project-id",
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "err: storage write fails, event is not published",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Project{
					Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
				}, nil)
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(errStorage)
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:      "name",
				UrlCode:   "url-code",
				ProjectId: "project-id",
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
		{
			desc: "err: commit fails, event is not published",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Project{
					Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
				}, nil)
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					return errCommit
				})
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:      "name",
				UrlCode:   "url-code",
				ProjectId: "project-id",
			},
			expectedErr: api.NewGRPCStatus(errCommit).Err(),
		},
		{
			desc: "err: publish fails after commit",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Project{
					Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
				}, nil)
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(errPublish).Times(1)
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:      "name",
				UrlCode:   "url-code",
				ProjectId: "project-id",
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "success: require comment is true",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Project{
					Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
				}, nil)
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:           envExpectedTrue.Name,
				UrlCode:        envExpectedTrue.UrlCode,
				Description:    envExpectedTrue.Description,
				ProjectId:      envExpectedTrue.ProjectId,
				RequireComment: true,
			},
			expected: envExpectedTrue.EnvironmentV2,
		},
		{
			desc: "success: require comment is false",
			setup: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Project{
					Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
				}, nil)
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req: &proto.CreateEnvironmentV2Request{
				Name:           envExpectedFalse.Name,
				UrlCode:        envExpectedFalse.UrlCode,
				Description:    envExpectedFalse.Description,
				ProjectId:      envExpectedFalse.ProjectId,
				RequireComment: false,
			},
			expected: envExpectedFalse.EnvironmentV2,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			resp, err := service.CreateEnvironmentV2(ctx, p.req)
			if resp != nil {
				assert.True(t, len(resp.Environment.Id) > 0)
				assert.Equal(t, p.expected.Name, resp.Environment.Name)
				assert.Equal(t, p.expected.UrlCode, resp.Environment.UrlCode)
				assert.Equal(t, p.expected.Description, resp.Environment.Description)
				assert.Equal(t, p.expected.ProjectId, resp.Environment.ProjectId)
				assert.Equal(t, p.expected.Archived, resp.Environment.Archived)
				assert.Equal(t, p.expected.RequireComment, resp.Environment.RequireComment)
				assert.True(t, resp.Environment.CreatedAt > 0)
				assert.True(t, resp.Environment.UpdatedAt > 0)
			}
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateEnvironmentV2(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.UpdateEnvironmentV2Request
		expectedErr error
	}{
		{
			desc: "err: ErrInvalidEnvironmentName: only space",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:          "id01",
				Name:        wrapperspb.String("  "),
				Description: wrapperspb.String("desc-1"),
			},
			expectedErr: statusEnvironmentNameRequired.Err(),
		},
		{
			desc: "err: ErrInvalidEnvironmentName: max name length exceeded",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:          "id01",
				Name:        wrapperspb.String(strings.Repeat("a", 51)),
				Description: wrapperspb.String("desc-1"),
			},
			expectedErr: statusInvalidEnvironmentName.Err(),
		},
		{
			desc: "err: ErrEnvironmentNotFound",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrEnvironmentNotFound)
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:   "id01",
				Name: wrapperspb.String("name-0"),
			},
			expectedErr: statusEnvironmentNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:   "id02",
				Name: wrapperspb.String("name-1"),
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "err: storage write fails, event is not published",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(&domain.EnvironmentV2{
					EnvironmentV2: &proto.EnvironmentV2{Id: "id01", OrganizationId: "organization-id01"},
				}, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().UpdateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(errStorage)
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:          "id01",
				Name:        wrapperspb.String("name-1"),
				Description: wrapperspb.String("desc-1"),
			},
			expectedErr: api.NewGRPCStatus(errStorage).Err(),
		},
		{
			desc: "err: commit fails, event is not published",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(&domain.EnvironmentV2{
					EnvironmentV2: &proto.EnvironmentV2{Id: "id01", OrganizationId: "organization-id01"},
				}, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					return errCommit
				})
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().UpdateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:          "id01",
				Name:        wrapperspb.String("name-1"),
				Description: wrapperspb.String("desc-1"),
			},
			expectedErr: api.NewGRPCStatus(errCommit).Err(),
		},
		{
			desc: "err: publish fails after commit",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(&domain.EnvironmentV2{
					EnvironmentV2: &proto.EnvironmentV2{Id: "id01", OrganizationId: "organization-id01"},
				}, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().UpdateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(errPublish).Times(1)
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:          "id01",
				Name:        wrapperspb.String("name-1"),
				Description: wrapperspb.String("desc-1"),
			},
			expectedErr: statusInternal.Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(&domain.EnvironmentV2{
					EnvironmentV2: &proto.EnvironmentV2{Id: "id01", OrganizationId: "organization-id01"},
				}, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().UpdateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).Times(1)
			},
			req: &proto.UpdateEnvironmentV2Request{
				Id:             "id01",
				Name:           wrapperspb.String("name-1"),
				Description:    wrapperspb.String("desc-1"),
				RequireComment: wrapperspb.Bool(true),
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.UpdateEnvironmentV2(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestArchiveEnvironmentV2(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.ArchiveEnvironmentV2Request
		expectedErr error
	}{
		{
			desc: "err: ErrEnvironmentNotFound",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrEnvironmentNotFound)
			},
			req:         &proto.ArchiveEnvironmentV2Request{Id: "id01"},
			expectedErr: statusEnvironmentNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req:         &proto.ArchiveEnvironmentV2Request{Id: "id02"},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(&domain.EnvironmentV2{
					EnvironmentV2: &proto.EnvironmentV2{},
				}, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().UpdateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req:         &proto.ArchiveEnvironmentV2Request{Id: "id01"},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.ArchiveEnvironmentV2(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUnarchiveEnvironmentV2(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.UnarchiveEnvironmentV2Request
		expectedErr error
	}{
		{
			desc: "err: ErrEnvironmentNotFound",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrEnvironmentNotFound)
			},
			req:         &proto.UnarchiveEnvironmentV2Request{Id: "id01"},
			expectedErr: statusEnvironmentNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req:         &proto.UnarchiveEnvironmentV2Request{Id: "id02"},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				mockAdminEnvAuth(s)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().GetEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(&domain.EnvironmentV2{
					EnvironmentV2: &proto.EnvironmentV2{},
				}, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().UpdateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req:         &proto.UnarchiveEnvironmentV2Request{Id: "id01"},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.UnarchiveEnvironmentV2(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestEnvironmentV2APIs_Unauthenticated(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	unauthCtx := metadata.NewIncomingContext(context.TODO(), metadata.MD{
		"accept-language": []string{"ja"},
	})

	expectedErr := statusUnauthenticated.Err()

	patterns := []struct {
		desc      string
		setupFunc func(*EnvironmentService)
		testFunc  func(*EnvironmentService) error
	}{
		{
			desc: "CreateEnvironmentV2 - unauthenticated",
			setupFunc: func(s *EnvironmentService) {
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Project{
					Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
				}, nil)
			},
			testFunc: func(s *EnvironmentService) error {
				_, err := s.CreateEnvironmentV2(unauthCtx, &proto.CreateEnvironmentV2Request{
					Name:      "name",
					UrlCode:   "url-code",
					ProjectId: "project-id",
				})
				return err
			},
		},
		{
			desc: "UpdateEnvironmentV2 - unauthenticated",
			setupFunc: func(s *EnvironmentService) {
				// For unauthenticated users, the error should occur before any storage calls
			},
			testFunc: func(s *EnvironmentService) error {
				_, err := s.UpdateEnvironmentV2(unauthCtx, &proto.UpdateEnvironmentV2Request{
					Id:   "env-id",
					Name: wrapperspb.String("new-name"),
				})
				return err
			},
		},
		{
			desc: "ArchiveEnvironmentV2 - unauthenticated",
			setupFunc: func(s *EnvironmentService) {
				// For unauthenticated users, the error should occur before any storage calls
			},
			testFunc: func(s *EnvironmentService) error {
				_, err := s.ArchiveEnvironmentV2(unauthCtx, &proto.ArchiveEnvironmentV2Request{
					Id: "env-id",
				})
				return err
			},
		},
		{
			desc: "UnarchiveEnvironmentV2 - unauthenticated",
			setupFunc: func(s *EnvironmentService) {
				// For unauthenticated users, the error should occur before any storage calls
			},
			testFunc: func(s *EnvironmentService) error {
				_, err := s.UnarchiveEnvironmentV2(unauthCtx, &proto.UnarchiveEnvironmentV2Request{
					Id: "env-id",
				})
				return err
			},
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			service := newEnvironmentService(t, mockController, nil)
			if p.setupFunc != nil {
				p.setupFunc(service)
			}
			err := p.testFunc(service)
			assert.Equal(t, expectedErr, err)
		})
	}
}

func TestEnvironmentV2APIs_PermissionDenied(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	roleTestCtx := metadata.NewIncomingContext(createContextWithTokenRoleUnassigned(t), metadata.MD{
		"accept-language": []string{"ja"},
	})

	expectedErr := statusPermissionDenied.Err()

	rolePatterns := []struct {
		role      string
		roleValue accountproto.AccountV2_Role_Organization
	}{
		{"member", accountproto.AccountV2_Role_Organization_MEMBER},
		{"unassigned", accountproto.AccountV2_Role_Organization_UNASSIGNED},
	}

	for _, rolePattern := range rolePatterns {
		t.Run(rolePattern.role, func(t *testing.T) {
			patterns := []struct {
				desc      string
				setupFunc func(*EnvironmentService)
				testFunc  func(*EnvironmentService) error
			}{
				{
					desc: "CreateEnvironmentV2 - permission denied",
					setupFunc: func(s *EnvironmentService) {
						s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().GetProject(
							gomock.Any(), gomock.Any(),
						).Return(&domain.Project{
							Project: &proto.Project{Id: "project-id", OrganizationId: "organization-id01"},
						}, nil)
						s.accountClient.(*acmock.MockClient).EXPECT().GetAccountV2(
							gomock.Any(), &accountproto.GetAccountV2Request{
								Email:          "email",
								OrganizationId: "organization-id01",
							},
						).Return(&accountproto.GetAccountV2Response{
							Account: &accountproto.AccountV2{
								OrganizationRole: rolePattern.roleValue,
							},
						}, nil)
					},
					testFunc: func(s *EnvironmentService) error {
						_, err := s.CreateEnvironmentV2(roleTestCtx, &proto.CreateEnvironmentV2Request{
							Name:      "name",
							UrlCode:   "url-code",
							ProjectId: "project-id",
						})
						return err
					},
				},
				{
					desc: "UpdateEnvironmentV2 - permission denied",
					setupFunc: func(s *EnvironmentService) {
						s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2ByEnvironmentID(
							gomock.Any(), gomock.Any(), gomock.Any(),
						).Return(&accdomain.AccountV2{
							AccountV2: &accountproto.AccountV2{
								OrganizationRole: rolePattern.roleValue,
							},
						}, nil)
					},
					testFunc: func(s *EnvironmentService) error {
						_, err := s.UpdateEnvironmentV2(roleTestCtx, &proto.UpdateEnvironmentV2Request{
							Id:   "env-id",
							Name: wrapperspb.String("new-name"),
						})
						return err
					},
				},
				{
					desc: "ArchiveEnvironmentV2 - permission denied",
					setupFunc: func(s *EnvironmentService) {
						s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2ByEnvironmentID(
							gomock.Any(), gomock.Any(), gomock.Any(),
						).Return(&accdomain.AccountV2{
							AccountV2: &accountproto.AccountV2{
								OrganizationRole: rolePattern.roleValue,
							},
						}, nil)
					},
					testFunc: func(s *EnvironmentService) error {
						_, err := s.ArchiveEnvironmentV2(roleTestCtx, &proto.ArchiveEnvironmentV2Request{
							Id: "env-id",
						})
						return err
					},
				},
				{
					desc: "UnarchiveEnvironmentV2 - permission denied",
					setupFunc: func(s *EnvironmentService) {
						s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2ByEnvironmentID(
							gomock.Any(), gomock.Any(), gomock.Any(),
						).Return(&accdomain.AccountV2{
							AccountV2: &accountproto.AccountV2{
								OrganizationRole: rolePattern.roleValue,
							},
						}, nil)
					},
					testFunc: func(s *EnvironmentService) error {
						_, err := s.UnarchiveEnvironmentV2(roleTestCtx, &proto.UnarchiveEnvironmentV2Request{
							Id: "env-id",
						})
						return err
					},
				},
			}

			for _, p := range patterns {
				t.Run(p.desc, func(t *testing.T) {
					t.Parallel()
					service := newEnvironmentService(t, mockController, nil)
					if p.setupFunc != nil {
						p.setupFunc(service)
					}
					err := p.testFunc(service)
					assert.Equal(t, expectedErr, err)
				})
			}
		})
	}
}

func TestDeleteEnvironmentV2Data(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	notDeleted := false
	errCommit := errors.New("commit failed")

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.DeleteEnvironmentDataRequest
		expectedErr error
		expected    *proto.DeleteEnvironmentDataResponse
	}{
		{
			desc: "err: data deletion disabled",
			setup: func(s *EnvironmentService) {
				s.opts.isDataDeletionEnabled = false
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				DryRun:         true,
			},
			expectedErr: statusDataDeletionDisabled.Err(),
			expected:    nil,
		},
		{
			desc: "Environment not found",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(0), nil)
				}
				s.featureStorage.(*ftstoragemock.MockFeatureStorage).EXPECT().
					ListFeatures(gomock.Any(), gomock.Any()).
					Return([]*ftproto.Feature{}, 0, int64(0), nil)
				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(statusEnvironmentNotFound.Err())
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
			},
			expectedErr: statusEnvironmentNotFound.Err(),
			expected:    nil,
		},
		{
			desc: "success dry run",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(1), nil)
				}
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				DryRun:         true,
			},
			expectedErr: nil,
			expected: &proto.DeleteEnvironmentDataResponse{
				Summaries: []*proto.EnvironmentDeletionSummary{
					{
						EnvironmentId:        "env-id",
						FeaturesDeleted:      1,
						ExperimentsDeleted:   1,
						SubscriptionsDeleted: 1,
						PushesDeleted:        1,
						TagsDeleted:          1,
						SegmentsDeleted:      1,
						FlagTriggersDeleted:  1,
						ApiKeysDeleted:       1,
						OperationsDeleted:    1,
						GoalsDeleted:         1,
					},
				},
			},
		},
		{
			desc: "success no force",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(1), nil)
				}
				s.featureStorage.(*ftstoragemock.MockFeatureStorage).EXPECT().
					ListFeatures(gomock.Any(), gomock.Any()).
					Return([]*ftproto.Feature{}, 0, int64(0), nil)
				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{}, 0, int64(0), nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
			},
			expectedErr: nil,
			expected: &proto.DeleteEnvironmentDataResponse{
				Summaries: []*proto.EnvironmentDeletionSummary{
					{
						EnvironmentId:        "env-id",
						FeaturesDeleted:      1,
						ExperimentsDeleted:   1,
						SubscriptionsDeleted: 1,
						PushesDeleted:        1,
						TagsDeleted:          1,
						SegmentsDeleted:      1,
						FlagTriggersDeleted:  1,
						ApiKeysDeleted:       1,
						OperationsDeleted:    1,
						GoalsDeleted:         1,
					},
				},
			},
		},
		{
			desc: "err: running features without force",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(1), nil)
				}
				s.featureStorage.(*ftstoragemock.MockFeatureStorage).EXPECT().
					ListFeatures(gomock.Any(), ftstorage.ListFeaturesParams{
						PageSize:      1,
						EnvironmentID: "env-id",
						Status:        ftproto.FeatureLastUsedInfo_ACTIVE,
						Deleted:       &notDeleted,
					}).
					Return([]*ftproto.Feature{{Id: "feature-id"}}, 0, int64(1), nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
			},
			expectedErr: statusCannotDeleteEnvironment.Err(),
		},
		{
			desc: "success with force",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(1), nil)
				}
				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{{
						Email:          "demo@bucketeer.io",
						OrganizationId: "org-id",
						EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
							{EnvironmentId: "env-id", Role: accountproto.AccountV2_Role_Environment_EDITOR},
							{EnvironmentId: "env-2", Role: accountproto.AccountV2_Role_Environment_VIEWER},
						},
					}}, 1, int64(1), nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					UpdateAccountV2(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, a *accdomain.AccountV2) error {
						assert.Equal(t, "demo@bucketeer.io", a.Email)
						require.Len(t, a.EnvironmentRoles, 1)
						assert.Equal(t, "env-2", a.EnvironmentRoles[0].EnvironmentId)
						return nil
					})
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				Force:          true,
			},
			expectedErr: nil,
			expected: &proto.DeleteEnvironmentDataResponse{
				Summaries: []*proto.EnvironmentDeletionSummary{
					{
						EnvironmentId:        "env-id",
						FeaturesDeleted:      1,
						ExperimentsDeleted:   1,
						SubscriptionsDeleted: 1,
						PushesDeleted:        1,
						TagsDeleted:          1,
						SegmentsDeleted:      1,
						FlagTriggersDeleted:  1,
						ApiKeysDeleted:       1,
						OperationsDeleted:    1,
						GoalsDeleted:         1,
					},
				},
			},
		},
		{
			desc: "err: environment of the system admin organization",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "admin-org"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "admin-org").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "admin-org", SystemAdmin: true}}, nil)
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				Force:          true,
			},
			expectedErr: statusCannotDeleteSystemAdminEnvironment.Err(),
			expected:    nil,
		},
		{
			desc:  "empty environment id",
			setup: func(s *EnvironmentService) {},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id", ""},
			},
			expectedErr: statusEnvironmentIDRequired.Err(),
			expected:    nil,
		},
		{
			desc: "dry run with force only previews",
			setup: func(s *EnvironmentService) {
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(1), nil)
				}
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				DryRun:         true,
				Force:          true,
			},
			expectedErr: nil,
			expected: &proto.DeleteEnvironmentDataResponse{
				Summaries: []*proto.EnvironmentDeletionSummary{
					{
						EnvironmentId:        "env-id",
						FeaturesDeleted:      1,
						ExperimentsDeleted:   1,
						SubscriptionsDeleted: 1,
						PushesDeleted:        1,
						TagsDeleted:          1,
						SegmentsDeleted:      1,
						FlagTriggersDeleted:  1,
						ApiKeysDeleted:       1,
						OperationsDeleted:    1,
						GoalsDeleted:         1,
					},
				},
			},
		},
		{
			desc: "the stored ids replace the requested ones",
			setup: func(s *EnvironmentService) {
				for _, requested := range []string{"ENV-ID", "env-id"} {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						GetEnvironmentV2(gomock.Any(), requested).
						Return(&domain.EnvironmentV2{
							EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
						}, nil)
				}
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), "env-id", gomock.Any()).
						Return(int64(0), nil)
				}
				for _, target := range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), "env-id", target).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), []string{"env-id"}).
					Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, params v2acc.ListAccountsV2Params) (
						[]*accountproto.AccountV2, int, int64, error,
					) {
						assert.Equal(t, "org-id", params.OrganizationID)
						assert.Equal(t, "env-id", *params.EnvironmentID)
						return []*accountproto.AccountV2{}, 0, int64(0), nil
					})
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).Times(1)
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"ENV-ID", "env-id"},
				Force:          true,
			},
			expectedErr: nil,
			expected: &proto.DeleteEnvironmentDataResponse{
				Summaries: []*proto.EnvironmentDeletionSummary{{EnvironmentId: "env-id"}},
			},
		},
		{
			desc: "success with force deletes audit logs when enabled",
			setup: func(s *EnvironmentService) {
				s.opts.isAuditLogDeletionEnabled = true
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(0), nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteTargetFromEnvironmentV2(gomock.Any(), "env-id", auditLogTarget).
					Return(nil)
				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{}, 0, int64(0), nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				Force:          true,
			},
			expectedErr: nil,
			expected: &proto.DeleteEnvironmentDataResponse{
				Summaries: []*proto.EnvironmentDeletionSummary{
					{EnvironmentId: "env-id"},
				},
			},
		},
		{
			desc: "success with force evicts caches",
			setup: func(s *EnvironmentService) {
				committed := false
				afterCommit := func(string) error {
					assert.True(t, committed, "cache evicted before the transaction committed")
					return nil
				}
				featuresCache := cachev3mock.NewMockFeaturesCache(mockController)
				segmentUsersCache := cachev3mock.NewMockSegmentUsersCache(mockController)
				apiKeyCache := cachev3mock.NewMockEnvironmentAPIKeyCache(mockController)
				experimentsCache := cachev3mock.NewMockExperimentsCache(mockController)
				holdoutGroupCache := cachev3mock.NewMockHoldoutGroupCache(mockController)
				holdoutMeasuredGroupsCache := cachev3mock.NewMockHoldoutMeasuredGroupsCache(mockController)
				autoOpsRulesCache := cachev3mock.NewMockAutoOpsRulesCache(mockController)
				persistentAutoOpsRulesCache := cachev3mock.NewMockAutoOpsRulesCache(mockController)
				s.caches = &caches{
					features:               featuresCache,
					segmentUsers:           segmentUsersCache,
					environmentAPIKey:      apiKeyCache,
					experiments:            experimentsCache,
					holdoutGroup:           holdoutGroupCache,
					holdoutMeasuredGroups:  holdoutMeasuredGroupsCache,
					autoOpsRules:           autoOpsRulesCache,
					persistentAutoOpsRules: persistentAutoOpsRulesCache,
				}
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAPIKeys(gomock.Any(), gomock.Any()).
					Return([]*accountproto.APIKey{{Id: "key-1", ApiKey: "secret-1"}}, 0, int64(1), nil)
				apiKeyCache.EXPECT().Evict("secret-1").DoAndReturn(afterCommit)
				segmentUsersCache.EXPECT().EvictAll("env-id").DoAndReturn(afterCommit)
				featuresCache.EXPECT().Evict("env-id").DoAndReturn(afterCommit)
				experimentsCache.EXPECT().Evict("env-id").DoAndReturn(afterCommit)
				holdoutGroupCache.EXPECT().Evict("env-id").DoAndReturn(afterCommit)
				holdoutMeasuredGroupsCache.EXPECT().Evict("env-id").DoAndReturn(afterCommit)
				autoOpsRulesCache.EXPECT().Evict("env-id").DoAndReturn(afterCommit)
				persistentAutoOpsRulesCache.EXPECT().Evict("env-id").DoAndReturn(afterCommit)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(1), nil)
				}
				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{}, 0, int64(0), nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					committed = true
					return nil
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				Force:          true,
			},
			expectedErr: nil,
			expected: &proto.DeleteEnvironmentDataResponse{
				Summaries: []*proto.EnvironmentDeletionSummary{
					{
						EnvironmentId:        "env-id",
						FeaturesDeleted:      1,
						ExperimentsDeleted:   1,
						SubscriptionsDeleted: 1,
						PushesDeleted:        1,
						TagsDeleted:          1,
						SegmentsDeleted:      1,
						FlagTriggersDeleted:  1,
						ApiKeysDeleted:       1,
						OperationsDeleted:    1,
						GoalsDeleted:         1,
					},
				},
			},
		},
		{
			desc: "err: commit failure does not evict caches",
			setup: func(s *EnvironmentService) {
				featuresCache := cachev3mock.NewMockFeaturesCache(mockController)
				segmentUsersCache := cachev3mock.NewMockSegmentUsersCache(mockController)
				apiKeyCache := cachev3mock.NewMockEnvironmentAPIKeyCache(mockController)
				experimentsCache := cachev3mock.NewMockExperimentsCache(mockController)
				holdoutGroupCache := cachev3mock.NewMockHoldoutGroupCache(mockController)
				holdoutMeasuredGroupsCache := cachev3mock.NewMockHoldoutMeasuredGroupsCache(mockController)
				autoOpsRulesCache := cachev3mock.NewMockAutoOpsRulesCache(mockController)
				persistentAutoOpsRulesCache := cachev3mock.NewMockAutoOpsRulesCache(mockController)
				s.caches = &caches{
					features:               featuresCache,
					segmentUsers:           segmentUsersCache,
					environmentAPIKey:      apiKeyCache,
					experiments:            experimentsCache,
					holdoutGroup:           holdoutGroupCache,
					holdoutMeasuredGroups:  holdoutMeasuredGroupsCache,
					autoOpsRules:           autoOpsRulesCache,
					persistentAutoOpsRules: persistentAutoOpsRulesCache,
				}
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAPIKeys(gomock.Any(), gomock.Any()).
					Return([]*accountproto.APIKey{{Id: "key-1", ApiKey: "secret-1"}}, 0, int64(1), nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					GetEnvironmentV2(gomock.Any(), "env-id").
					Return(&domain.EnvironmentV2{
						EnvironmentV2: &proto.EnvironmentV2{Id: "env-id", OrganizationId: "org-id"},
					}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-id").
					Return(&domain.Organization{Organization: &proto.Organization{Id: "org-id"}}, nil)
				for range 10 {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						CountTargetEntitiesInEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(1), nil)
				}
				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{}, 0, int64(0), nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					if err := fn(ctx); err != nil {
						return err
					}
					return errCommit
				})
			},
			req: &proto.DeleteEnvironmentDataRequest{
				EnvironmentIds: []string{"env-id"},
				Force:          true,
			},
			expectedErr: api.NewGRPCStatus(errCommit).Err(),
			expected:    nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			resp, err := service.DeleteEnvironmentData(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
			if !protobuf.Equal(p.expected, resp) {
				t.Errorf("expected %+v, got %+v", p.expected, resp)
			}
		})
	}
}
