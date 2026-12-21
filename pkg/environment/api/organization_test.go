package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/metadata"
	protobuf "google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/wrapperspb"

	acmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	accountdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/environment/domain"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	storagemock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2/mock"
	pkgErr "github.com/bucketeer-io/bucketeer/v2/pkg/error"
	ftstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/role"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	dbmock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	teamstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/team/storage/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	ftproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	teamproto "github.com/bucketeer-io/bucketeer/v2/proto/team"
)

func TestGetOrganizationMySQL(t *testing.T) {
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
			desc:        "err: ErrOrganizationIDRequired",
			setup:       nil,
			id:          "",
			expectedErr: statusOrganizationIDRequired.Err(),
		},
		{
			desc: "err: ErrOrganizationNotFound",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil, v2es.ErrOrganizationNotFound)
			},
			id:          "err-id-0",
			expectedErr: statusOrganizationNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil, pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal"))
			},
			id:          "err-id-1",
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), gomock.Any(),
				).Return(&domain.Organization{
					Organization: &proto.Organization{Id: "success-id-0"},
				}, nil)
			},
			id:          "success-id-0",
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(s)
			}
			req := &proto.GetOrganizationRequest{Id: p.id}
			resp, err := s.GetOrganization(ctx, req)
			assert.Equal(t, p.expectedErr, err)
			if err == nil {
				assert.NotNil(t, resp)
			}
		})
	}
}

func TestListOrganizationsMySQL(t *testing.T) {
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
		input       *proto.ListOrganizationsRequest
		expected    *proto.ListOrganizationsResponse
		expectedErr error
	}{
		{
			desc:        "err: ErrInvalidCursor",
			input:       &proto.ListOrganizationsRequest{Cursor: "XXX"},
			expected:    nil,
			expectedErr: statusInvalidCursor.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().ListOrganizations(
					gomock.Any(), gomock.Any(),
				).Return(nil, 0, int64(0), pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal"))
			},
			input:       &proto.ListOrganizationsRequest{},
			expected:    nil,
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().ListOrganizations(
					gomock.Any(), gomock.Any(),
				).Return([]*proto.Organization{}, 0, int64(0), nil)
			},
			input:       &proto.ListOrganizationsRequest{PageSize: 2, Cursor: ""},
			expected:    &proto.ListOrganizationsResponse{Organizations: []*proto.Organization{}, Cursor: "0", TotalCount: 0},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(s)
			}
			actual, err := s.ListOrganizations(ctx, p.input)
			assert.Equal(t, p.expectedErr, err)
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestCreateOrganizationMySQL(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	orgExpected, err := domain.NewOrganization(
		"name",
		"url-code",
		"test@example.com",
		"description",
		false,
		false,
	)
	require.NoError(t, err)
	trialOrgExpected, err := domain.NewOrganization(
		"name2",
		"url-code2",
		"test@test.org",
		"description2",
		true,
		false,
	)
	require.NoError(t, err)

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.CreateOrganizationRequest
		expected    *proto.Organization
		expectedErr error
	}{
		{
			desc:  "err: ErrInvalidOrganizationName: empty name",
			setup: nil,
			req: &proto.CreateOrganizationRequest{
				Name: "",
			},
			expectedErr: statusOrganizationNameRequired.Err(),
		},
		{
			desc:  "err: ErrInvalidOrganizationName: only space",
			setup: nil,
			req: &proto.CreateOrganizationRequest{
				Name: "    ",
			},
			expectedErr: statusOrganizationNameRequired.Err(),
		},
		{
			desc:  "err: ErrInvalidOrganizationName: max name length exceeded",
			setup: nil,
			req: &proto.CreateOrganizationRequest{
				Name: strings.Repeat("a", 51),
			},
			expectedErr: statusInvalidOrganizationName.Err(),
		},
		{
			desc:  "err: ErrInvalidOrganizationUrlCode: can't use uppercase",
			setup: nil,
			req: &proto.CreateOrganizationRequest{
				Name:    "id-1",
				UrlCode: "CODE",
			},
			expectedErr: statusInvalidOrganizationUrlCode.Err(),
		},
		{
			desc:  "err: ErrInvalidOrganizationUrlCode: max id length exceeded",
			setup: nil,
			req: &proto.CreateOrganizationRequest{
				Name:    "id-1",
				UrlCode: strings.Repeat("a", 51),
			},
			expectedErr: statusInvalidOrganizationUrlCode.Err(),
		},
		{
			desc: "err: ErrOrganizationAlreadyExists: duplicate id",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationAlreadyExists)
			},
			req: &proto.CreateOrganizationRequest{
				Name:       "id-0",
				UrlCode:    "id-0",
				OwnerEmail: "test@test.org",
			},
			expectedErr: statusOrganizationAlreadyExists.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req: &proto.CreateOrganizationRequest{
				Name:       "id-1",
				UrlCode:    "id-1",
				OwnerEmail: "test@test.org",
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().CreateOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().CreateProject(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Times(2).Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().CreateAccountV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.CreateOrganizationRequest{
				Name:        orgExpected.Name,
				UrlCode:     orgExpected.UrlCode,
				Description: orgExpected.Description,
				IsTrial:     false,
				OwnerEmail:  "test@test.org",
			},
			expected:    orgExpected.Organization,
			expectedErr: nil,
		},
		{
			desc: "success trial",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().CreateOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().CreateProject(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Times(2).Return(nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().CreateAccountV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.CreateOrganizationRequest{
				Name:        trialOrgExpected.Name,
				UrlCode:     trialOrgExpected.UrlCode,
				Description: trialOrgExpected.Description,
				IsTrial:     trialOrgExpected.Trial,
				OwnerEmail:  "test@test.org",
			},
			expected:    trialOrgExpected.Organization,
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			resp, err := service.CreateOrganization(ctx, p.req)
			if resp != nil {
				assert.True(t, len(resp.Organization.Name) > 0)
				assert.Equal(t, p.expected.Name, resp.Organization.Name)
				assert.Equal(t, p.expected.UrlCode, resp.Organization.UrlCode)
				assert.Equal(t, p.expected.Description, resp.Organization.Description)
				assert.Equal(t, p.expected.Disabled, resp.Organization.Disabled)
				assert.Equal(t, p.expected.Archived, resp.Organization.Archived)
				assert.Equal(t, p.expected.Trial, resp.Organization.Trial)
				assert.True(t, resp.Organization.CreatedAt > 0)
				assert.True(t, resp.Organization.UpdatedAt > 0)
			}
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateOrganizationMySQL(t *testing.T) {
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
		req         *proto.UpdateOrganizationRequest
		expectedErr error
	}{
		{
			desc: "err: ErrInvalidOrganizationName: empty name",
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:   "id-0",
				Name: wrapperspb.String(""),
			},
			expectedErr: statusOrganizationNameRequired.Err(),
		},
		{
			desc: "err: ErrInvalidOrganizationName: only space",
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:   "id-0",
				Name: wrapperspb.String("    "),
			},
			expectedErr: statusOrganizationNameRequired.Err(),
		},
		{
			desc: "err: ErrInvalidOrganizationName: max name length exceeded",
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:   "id-0",
				Name: wrapperspb.String(strings.Repeat("a", 51)),
			},
			expectedErr: statusInvalidOrganizationName.Err(),
		},
		{
			desc: "err: ErrOrganizationNotFound",
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationNotFound)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:   "err-id-0",
				Name: wrapperspb.String("id-0"),
			},
			expectedErr: statusOrganizationNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal"))
			},
			req: &proto.UpdateOrganizationRequest{
				Id:   "err-id-1",
				Name: wrapperspb.String("id-1"),
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:   "success-id-0",
				Name: wrapperspb.String("id-0"),
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(s)
			}
			_, err := s.UpdateOrganization(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestEnableOrganizationMySQL(t *testing.T) {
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
		req         *proto.EnableOrganizationRequest
		expectedErr error
	}{
		{
			desc:  "err: ErrOrganizationIDRequired",
			setup: nil,
			req: &proto.EnableOrganizationRequest{
				Id: "",
			},
			expectedErr: statusOrganizationIDRequired.Err(),
		},
		{
			desc: "err: ErrOrganizationNotFound",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationNotFound)
			},
			req: &proto.EnableOrganizationRequest{
				Id: "id-0",
			},
			expectedErr: statusOrganizationNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal"))
			},
			req: &proto.EnableOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.EnableOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.EnableOrganization(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestDisableOrganizationMySQL(t *testing.T) {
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
		req         *proto.DisableOrganizationRequest
		expectedErr error
	}{
		{
			desc:  "err: ErrOrganizationIDRequired",
			setup: nil,
			req: &proto.DisableOrganizationRequest{
				Id: "",
			},
			expectedErr: statusOrganizationIDRequired.Err(),
		},
		{
			desc: "err: ErrOrganizationNotFound",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationNotFound)
			},
			req: &proto.DisableOrganizationRequest{
				Id: "id-0",
			},
			expectedErr: statusOrganizationNotFound.Err(),
		},
		{
			desc: "err: ErrCannotUpdateSystemAdmin",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(domain.ErrCannotDisableSystemAdmin)
			},
			req: &proto.DisableOrganizationRequest{
				Id: "id-0",
			},
			expectedErr: statusCannotUpdateSystemAdmin.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal"))
			},
			req: &proto.DisableOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.DisableOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.DisableOrganization(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestArchiveOrganizationMySQL(t *testing.T) {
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
		req         *proto.ArchiveOrganizationRequest
		expectedErr error
	}{
		{
			desc:  "err: ErrOrganizationIDRequired",
			setup: nil,
			req: &proto.ArchiveOrganizationRequest{
				Id: "",
			},
			expectedErr: statusOrganizationIDRequired.Err(),
		},
		{
			desc: "err: ErrOrganizationNotFound",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationNotFound)
			},
			req: &proto.ArchiveOrganizationRequest{
				Id: "id-0",
			},
			expectedErr: statusOrganizationNotFound.Err(),
		},
		{
			desc: "err: ErrCannotUpdateSystemAdmin",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(domain.ErrCannotArchiveSystemAdmin)
			},
			req: &proto.ArchiveOrganizationRequest{
				Id: "id-0",
			},
			expectedErr: statusCannotUpdateSystemAdmin.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal"))
			},
			req: &proto.ArchiveOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "internal")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.ArchiveOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.ArchiveOrganization(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUnarchiveOrganizationMySQL(t *testing.T) {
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
		req         *proto.UnarchiveOrganizationRequest
		expectedErr error
	}{
		{
			desc:  "err: ErrOrganizationIDRequired",
			setup: nil,
			req: &proto.UnarchiveOrganizationRequest{
				Id: "",
			},
			expectedErr: statusOrganizationIDRequired.Err(),
		},
		{
			desc: "err: ErrOrganizationNotFound",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationNotFound)
			},
			req: &proto.UnarchiveOrganizationRequest{
				Id: "id-0",
			},
			expectedErr: statusOrganizationNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req: &proto.UnarchiveOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.UnarchiveOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.UnarchiveOrganization(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestConvertTrialOrganizationMySQL(t *testing.T) {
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
		req         *proto.ConvertTrialOrganizationRequest
		expectedErr error
	}{
		{
			desc:  "err: ErrOrganizationIDRequired",
			setup: nil,
			req: &proto.ConvertTrialOrganizationRequest{
				Id: "",
			},
			expectedErr: statusOrganizationIDRequired.Err(),
		},
		{
			desc: "err: ErrOrganizationNotFound",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationNotFound)
			},
			req: &proto.ConvertTrialOrganizationRequest{
				Id: "id-0",
			},
			expectedErr: statusOrganizationNotFound.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req: &proto.ConvertTrialOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.ConvertTrialOrganizationRequest{
				Id: "id-1",
			},
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.ConvertTrialOrganization(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestEnvironmentService_CreateDemoOrganization(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createDemoContextWithToken(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	orgExpected, err := domain.NewOrganization(
		"name",
		"url-code",
		"test@example.com",
		"description",
		false,
		false,
	)
	require.NoError(t, err)

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.CreateDemoOrganizationRequest
		expected    *proto.Organization
		expectedErr error
	}{
		{
			desc:        "err: ErrInvalidOrganizationName: empty name",
			setup:       nil,
			req:         &proto.CreateDemoOrganizationRequest{Name: ""},
			expectedErr: statusOrganizationNameRequired.Err(),
		},
		{
			desc:        "err: ErrInvalidOrganizationName: only space",
			setup:       nil,
			req:         &proto.CreateDemoOrganizationRequest{Name: "    "},
			expectedErr: statusOrganizationNameRequired.Err(),
		},
		{
			desc:        "err: ErrInvalidOrganizationName: max name length exceeded",
			setup:       nil,
			req:         &proto.CreateDemoOrganizationRequest{Name: strings.Repeat("a", 51)},
			expectedErr: statusInvalidOrganizationName.Err(),
		},
		{
			desc:        "err: ErrInvalidOrganizationUrlCode: can't use uppercase",
			setup:       nil,
			req:         &proto.CreateDemoOrganizationRequest{Name: "id-1", UrlCode: "CODE"},
			expectedErr: statusInvalidOrganizationUrlCode.Err(),
		},
		{
			desc:        "err: ErrInvalidOrganizationUrlCode: max id length exceeded",
			setup:       nil,
			req:         &proto.CreateDemoOrganizationRequest{Name: "id-1", UrlCode: strings.Repeat("a", 51)},
			expectedErr: statusInvalidOrganizationUrlCode.Err(),
		},
		{
			desc: "err: ErrOrganizationAlreadyExists: duplicate id",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(v2es.ErrOrganizationAlreadyExists)
			},
			req:         &proto.CreateDemoOrganizationRequest{Name: "id-0", UrlCode: "id-0"},
			expectedErr: statusOrganizationAlreadyExists.Err(),
		},
		{
			desc: "err: ErrInternal",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error"))
			},
			req:         &proto.CreateDemoOrganizationRequest{Name: "id-1", UrlCode: "id-1"},
			expectedErr: api.NewGRPCStatus(pkgErr.NewErrorInternal(pkgErr.EnvironmentPackageName, "error")).Err(),
		},
		{
			desc: "success",
			setup: func(s *EnvironmentService) {
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Do(func(ctx context.Context, fn func(ctx context.Context) error) {
					_ = fn(ctx)
				}).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().CreateOrganization(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().CreateProject(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().CreateEnvironmentV2(
					gomock.Any(), gomock.Any(),
				).Return(nil).Times(2)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().CreateAccountV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
			},
			req: &proto.CreateDemoOrganizationRequest{
				Name:        orgExpected.Name,
				UrlCode:     orgExpected.UrlCode,
				Description: orgExpected.Description,
			},
			expected:    orgExpected.Organization,
			expectedErr: nil,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newDemoEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			resp, err := service.CreateDemoOrganization(ctx, p.req)
			if resp != nil {
				assert.True(t, len(resp.Organization.Name) > 0)
				assert.Equal(t, p.expected.Name, resp.Organization.Name)
				assert.Equal(t, p.expected.UrlCode, resp.Organization.UrlCode)
				assert.Equal(t, p.expected.Description, resp.Organization.Description)
				assert.Equal(t, p.expected.Disabled, resp.Organization.Disabled)
				assert.Equal(t, p.expected.Archived, resp.Organization.Archived)
				assert.Equal(t, p.expected.Trial, resp.Organization.Trial)
				assert.True(t, resp.Organization.CreatedAt > 0)
				assert.True(t, resp.Organization.UpdatedAt > 0)
			}
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestValidateOwnershipTransfer(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	// Create context with system admin token for most tests
	ctxAdmin := createContextWithToken(t)
	ctxAdmin = metadata.NewIncomingContext(ctxAdmin, metadata.MD{
		"accept-language": []string{"ja"},
	})

	// Create context with non-admin token for ownership validation tests
	ctxOwner := createContextWithTokenRoleUnassigned(t)
	ctxOwner = metadata.NewIncomingContext(ctxOwner, metadata.MD{
		"accept-language": []string{"ja"},
	})

	patterns := []struct {
		desc        string
		ctx         context.Context
		setup       func(*EnvironmentService)
		req         *proto.UpdateOrganizationRequest
		expectedErr error
	}{
		{
			desc: "success: no ownership transfer (name change only)",
			ctx:  ctxAdmin,
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:   "org-1",
				Name: wrapperspb.String("New Organization Name"),
			},
			expectedErr: nil,
		},
		{
			desc: "err: no-op ownership transfer (same owner email)",
			ctx:  ctxAdmin,
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), "org-1",
				).Return(&domain.Organization{
					Organization: &proto.Organization{
						Id:         "org-1",
						OwnerEmail: "current-owner@example.com",
					},
				}, nil)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:         "org-1",
				OwnerEmail: wrapperspb.String("current-owner@example.com"),
			},
			expectedErr: statusNoCommand.Err(),
		},
		{
			desc: "success: unchanged owner email with a description change",
			ctx:  ctxAdmin,
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), "org-1",
				).Return(&domain.Organization{
					Organization: &proto.Organization{
						Id:         "org-1",
						OwnerEmail: "current-owner@example.com",
					},
				}, nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				// Ownership is transferred concurrently before the transaction starts.
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), "org-1",
				).Return(&domain.Organization{
					Organization: &proto.Organization{
						Id:         "org-1",
						OwnerEmail: "new-owner@example.com",
					},
				}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().UpdateOrganization(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(_ context.Context, org *domain.Organization) error {
					assert.Equal(t, "new-owner@example.com", org.OwnerEmail)
					assert.Equal(t, "new description", org.Description)
					return nil
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:          "org-1",
				Description: wrapperspb.String("new description"),
				OwnerEmail:  wrapperspb.String("current-owner@example.com"),
			},
			expectedErr: nil,
		},
		{
			desc: "err: non-owner trying to transfer ownership",
			ctx:  ctxOwner,
			setup: func(s *EnvironmentService) {
				s.accountClient.(*acmock.MockClient).EXPECT().GetAccountV2(
					gomock.Any(), gomock.Any(),
				).Return(&accountproto.GetAccountV2Response{
					Account: &accountproto.AccountV2{
						Email:            "email",
						OrganizationRole: accountproto.AccountV2_Role_Organization_OWNER,
					},
				}, nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), "org-1",
				).Return(&domain.Organization{
					Organization: &proto.Organization{
						Id:         "org-1",
						OwnerEmail: "current-owner@example.com", // Different from token email
					},
				}, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "current-owner@example.com", "org-1",
				).Return(&accountdomain.AccountV2{
					AccountV2: &accountproto.AccountV2{Email: "current-owner@example.com"},
				}, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "email", "org-1",
				).Return(&accountdomain.AccountV2{
					AccountV2: &accountproto.AccountV2{Email: "email"},
				}, nil)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:         "org-1",
				OwnerEmail: wrapperspb.String("new-owner@example.com"),
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc: "err: new owner account not found",
			ctx:  ctxAdmin,
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), "org-1",
				).Return(&domain.Organization{
					Organization: &proto.Organization{
						Id:         "org-1",
						OwnerEmail: "current-owner@example.com",
					},
				}, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "new-owner@example.com", "org-1",
				).Return(nil, v2as.ErrAccountNotFound)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:         "org-1",
				OwnerEmail: wrapperspb.String("new-owner@example.com"),
			},
			expectedErr: statusAccountNotFound.Err(),
		},
		{
			desc: "err: new owner account is disabled",
			ctx:  ctxAdmin,
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), "org-1",
				).Return(&domain.Organization{
					Organization: &proto.Organization{
						Id:         "org-1",
						OwnerEmail: "current-owner@example.com",
					},
				}, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "new-owner@example.com", "org-1",
				).Return(&accountdomain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:    "new-owner@example.com",
						Disabled: true,
					},
				}, nil)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:         "org-1",
				OwnerEmail: wrapperspb.String("new-owner@example.com"),
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc: "success: valid ownership transfer passes validation",
			ctx:  ctxAdmin,
			setup: func(s *EnvironmentService) {
				mockAdminOrgAuth(s)
				// Mock validation phase - validateOwnershipTransfer
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
					gomock.Any(), "org-1",
				).Return(&domain.Organization{
					Organization: &proto.Organization{
						Id:         "org-1",
						OwnerEmail: "current-owner@example.com",
					},
				}, nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "new-owner@example.com", "org-1",
				).Return(&accountdomain.AccountV2{
					AccountV2: &accountproto.AccountV2{
						Email:    "new-owner@example.com",
						Disabled: false,
					},
				}, nil)

				// Mock transaction execution (simplified)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)

				// Mock updateOwnerRole calls (these happen after transaction)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "current-owner@example.com", "org-1",
				).Return(&accountdomain.AccountV2{
					AccountV2: &accountproto.AccountV2{Email: "current-owner@example.com"},
				}, nil).AnyTimes()
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().UpdateAccountV2(
					gomock.Any(), gomock.Any(),
				).Return(nil).AnyTimes()
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "new-owner@example.com", "org-1",
				).Return(&accountdomain.AccountV2{
					AccountV2: &accountproto.AccountV2{Email: "new-owner@example.com"},
				}, nil).AnyTimes()
			},
			req: &proto.UpdateOrganizationRequest{
				Id:         "org-1",
				OwnerEmail: wrapperspb.String("new-owner@example.com"),
			},
			expectedErr: nil,
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			_, err := service.UpdateOrganization(p.ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateOrganizationOwnerEmailAccountWithoutOwnerRole(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithTokenRoleUnassigned(t)
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		"accept-language": []string{"ja"},
	})

	mockAdminRoleAuth := func(s *EnvironmentService) {
		s.accountClient.(*acmock.MockClient).EXPECT().GetAccountV2(
			gomock.Any(), gomock.Any(),
		).Return(&accountproto.GetAccountV2Response{
			Account: &accountproto.AccountV2{
				Email:            "email",
				OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
			},
		}, nil)
	}
	mockOrganization := func(s *EnvironmentService, ownerEmail string) {
		s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().GetOrganization(
			gomock.Any(), "org-1",
		).Return(&domain.Organization{
			Organization: &proto.Organization{
				Id:         "org-1",
				OwnerEmail: ownerEmail,
			},
		}, nil)
	}
	mockAccount := func(s *EnvironmentService, lookupEmail, storedEmail string, disabled bool) {
		s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
			gomock.Any(), lookupEmail, "org-1",
		).Return(&accountdomain.AccountV2{
			AccountV2: &accountproto.AccountV2{
				Email:            storedEmail,
				OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
				Disabled:         disabled,
			},
		}, nil)
	}

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.UpdateOrganizationRequest
		expectedErr error
	}{
		{
			desc: "success: owner email account updates the description",
			setup: func(s *EnvironmentService) {
				mockAdminRoleAuth(s)
				mockOrganization(s, "Email")
				mockAccount(s, "Email", "email", false)
				mockAccount(s, "email", "email", false)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).Return(nil)
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:          "org-1",
				Description: wrapperspb.String("new description"),
			},
			expectedErr: nil,
		},
		{
			desc: "success: owner email account transfers ownership",
			setup: func(s *EnvironmentService) {
				mockAdminRoleAuth(s)
				// checkOrganizationOwner
				mockOrganization(s, "Email")
				mockAccount(s, "Email", "email", false)
				mockAccount(s, "email", "email", false)
				// validateOwnershipTransfer
				mockOrganization(s, "Email")
				mockAccount(s, "Email", "email", false)
				mockAccount(s, "email", "email", false)
				mockAccount(s, "new-owner@example.com", "new-owner@example.com", false)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				mockOrganization(s, "Email")
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().UpdateOrganization(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(_ context.Context, org *domain.Organization) error {
					assert.Equal(t, "new-owner@example.com", org.OwnerEmail)
					return nil
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
				// updateOwnerRole
				mockAccount(s, "Email", "email", false)
				mockAccount(s, "new-owner@example.com", "new-owner@example.com", false)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().UpdateAccountV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(_ context.Context, acc *accountdomain.AccountV2) error {
					assert.Equal(t, "email", acc.Email)
					assert.Equal(t, accountproto.AccountV2_Role_Organization_ADMIN, acc.OrganizationRole)
					return nil
				})
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().UpdateAccountV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(_ context.Context, acc *accountdomain.AccountV2) error {
					assert.Equal(t, "new-owner@example.com", acc.Email)
					assert.Equal(t, accountproto.AccountV2_Role_Organization_OWNER, acc.OrganizationRole)
					return nil
				})
			},
			req: &proto.UpdateOrganizationRequest{
				Id:         "org-1",
				OwnerEmail: wrapperspb.String("new-owner@example.com"),
			},
			expectedErr: nil,
		},
		{
			desc: "err: admin that is not the owner email account",
			setup: func(s *EnvironmentService) {
				mockAdminRoleAuth(s)
				mockOrganization(s, "owner@example.com")
				mockAccount(s, "owner@example.com", "owner@example.com", false)
				mockAccount(s, "email", "email", false)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:          "org-1",
				Description: wrapperspb.String("new description"),
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc: "err: owner email does not reference an account",
			setup: func(s *EnvironmentService) {
				mockAdminRoleAuth(s)
				mockOrganization(s, "owner@example.com")
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().GetAccountV2(
					gomock.Any(), "owner@example.com", "org-1",
				).Return(nil, v2as.ErrAccountNotFound)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:          "org-1",
				Description: wrapperspb.String("new description"),
			},
			expectedErr: statusPermissionDenied.Err(),
		},
		{
			desc: "err: owner email account is disabled",
			setup: func(s *EnvironmentService) {
				mockAdminRoleAuth(s)
				mockOrganization(s, "email")
				mockAccount(s, "email", "email", true)
				mockAccount(s, "email", "email", true)
			},
			req: &proto.UpdateOrganizationRequest{
				Id:          "org-1",
				Description: wrapperspb.String("new description"),
			},
			expectedErr: statusPermissionDenied.Err(),
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			s := newEnvironmentService(t, mockController, nil)
			p.setup(s)
			_, err := s.UpdateOrganization(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
		})
	}
}

func TestUpdateOrganizationServiceTokenMaintainerWithoutOwnerRole(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := context.WithValue(context.TODO(), rpc.AccessTokenKey, &token.AccessToken{
		Issuer:         "issuer",
		Audience:       "audience",
		Expiry:         time.Now().AddDate(100, 0, 0),
		IssuedAt:       time.Now(),
		Email:          "service@example.com",
		IsSystemAdmin:  true,
		IsServiceToken: true,
	})
	ctx = metadata.NewIncomingContext(ctx, metadata.MD{
		role.APIKeyTokenMDKey:      []string{"api-key-token"},
		role.APIKeyMaintainerMDKey: []string{"owner@example.com"},
		role.APIKeyNameMDKey:       []string{"api-key-name"},
	})

	// Owner email lookups and writes are not expected, so the mocks fail the
	// test if the owner email fallback runs for the API key maintainer.
	s := newEnvironmentService(t, mockController, nil)
	s.accountClient.(*acmock.MockClient).EXPECT().GetAccountV2(
		gomock.Any(), gomock.Any(),
	).Return(&accountproto.GetAccountV2Response{
		Account: &accountproto.AccountV2{
			Email:            "owner@example.com",
			OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
		},
	}, nil)

	_, err := s.UpdateOrganization(ctx, &proto.UpdateOrganizationRequest{
		Id:          "org-1",
		Description: wrapperspb.String("new description"),
	})
	assert.Equal(t, statusPermissionDenied.Err(), err)
}

func TestEnvironmentService_DeleteOrganizationData(t *testing.T) {
	t.Parallel()
	mockController := gomock.NewController(t)
	defer mockController.Finish()

	ctx := createContextWithToken(t)

	patterns := []struct {
		desc        string
		setup       func(*EnvironmentService)
		req         *proto.DeleteOrganizationDataRequest
		expectedErr error
		expected    *proto.DeleteOrganizationDataResponse
	}{
		{
			desc: "err: data deletion disabled",
			setup: func(s *EnvironmentService) {
				s.opts.isDataDeletionEnabled = false
			},
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-id"},
				DryRun:          true,
			},
			expectedErr: statusDataDeletionDisabled.Err(),
			expected:    nil,
		},
		{
			desc:  "err: ErrOrganizationIDsRequired",
			setup: func(s *EnvironmentService) {},
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{},
			},
			expectedErr: statusOrganizationIDRequired.Err(),
			expected:    nil,
		},
		{
			desc: "success dry",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-1").
					Return(&domain.Organization{
						Organization: &proto.Organization{Id: "org-1"},
					}, nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					ListProjects(gomock.Any(), gomock.Any()).
					Return([]*proto.Project{}, 0, int64(0), nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{
						{Email: "demo@bucketeer.io", OrganizationId: "org-1"},
					}, 1, int64(1), nil)
				s.teamStorage.(*teamstoragemock.MockTeamStorage).EXPECT().
					ListTeams(gomock.Any(), gomock.Any()).
					Return([]*teamproto.Team{
						{Id: "team-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				for range 10 {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						CountEnvTargetEntitiesInOrganization(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(0), nil)
				}
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
			},
			expectedErr: nil,
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1"},
				DryRun:          true,
			},
			expected: &proto.DeleteOrganizationDataResponse{
				Summaries: []*proto.OrganizationDeletionSummary{
					{
						OrganizationId:       "org-1",
						EnvironmentsDeleted:  1,
						ProjectsDeleted:      0,
						FeaturesDeleted:      0,
						AccountsDeleted:      1,
						ExperimentsDeleted:   0,
						SubscriptionsDeleted: 0,
						PushesDeleted:        0,
						TagsDeleted:          0,
						TeamsDeleted:         1,
						SegmentsDeleted:      0,
						FlagTriggersDeleted:  0,
						ApiKeysDeleted:       0,
						OperationsDeleted:    0,
						GoalsDeleted:         0,
					},
				},
			},
		},
		{
			desc: "success force",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-1").
					Return(&domain.Organization{
						Organization: &proto.Organization{Id: "org-1"},
					}, nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					ListProjects(gomock.Any(), gomock.Any()).
					Return([]*proto.Project{}, 0, int64(0), nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{
						{Email: "demo@bucketeer.io", OrganizationId: "org-1"},
					}, 1, int64(1), nil)
				s.teamStorage.(*teamstoragemock.MockTeamStorage).EXPECT().
					ListTeams(gomock.Any(), gomock.Any()).
					Return([]*teamproto.Team{
						{Id: "team-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				for range 10 {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						CountEnvTargetEntitiesInOrganization(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(0), nil)
				}

				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					DeleteProjects(gomock.Any(), gomock.Any()).
					Return(nil)
				for range targetEntitiesInOrganization {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						DeleteOrganizationData(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					DeleteOrganizations(gomock.Any(), gomock.Any()).
					Return(nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			},
			expectedErr: nil,
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1"},
				Force:           true,
			},
			expected: &proto.DeleteOrganizationDataResponse{
				Summaries: []*proto.OrganizationDeletionSummary{
					{
						OrganizationId:       "org-1",
						EnvironmentsDeleted:  1,
						ProjectsDeleted:      0,
						FeaturesDeleted:      0,
						AccountsDeleted:      1,
						ExperimentsDeleted:   0,
						SubscriptionsDeleted: 0,
						PushesDeleted:        0,
						TagsDeleted:          0,
						TeamsDeleted:         1,
						SegmentsDeleted:      0,
						FlagTriggersDeleted:  0,
						ApiKeysDeleted:       0,
						OperationsDeleted:    0,
						GoalsDeleted:         0,
					},
				},
			},
		},
		{
			desc: "success force deletes audit logs when enabled",
			setup: func(s *EnvironmentService) {
				s.opts.isAuditLogDeletionEnabled = true
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-1").
					Return(&domain.Organization{
						Organization: &proto.Organization{Id: "org-1"},
					}, nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil).Times(2)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					ListProjects(gomock.Any(), gomock.Any()).
					Return([]*proto.Project{}, 0, int64(0), nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{}, 0, int64(0), nil)
				s.teamStorage.(*teamstoragemock.MockTeamStorage).EXPECT().
					ListTeams(gomock.Any(), gomock.Any()).
					Return([]*teamproto.Team{}, 0, int64(0), nil)
				for range 10 {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						CountEnvTargetEntitiesInOrganization(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(0), nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteTargetFromEnvironmentV2(gomock.Any(), "env-1", auditLogTarget).
					Return(nil)
				for range targetEntitiesInEnvironment {
					s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
						DeleteTargetFromEnvironmentV2(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					DeleteEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					DeleteProjects(gomock.Any(), gomock.Any()).
					Return(nil)
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					DeleteOrganizationData(gomock.Any(), auditLogTarget, []string{"org-1"}).
					Return(nil)
				for range targetEntitiesInOrganization {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						DeleteOrganizationData(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					DeleteOrganizations(gomock.Any(), gomock.Any()).
					Return(nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			},
			expectedErr: nil,
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1"},
				Force:           true,
			},
			expected: &proto.DeleteOrganizationDataResponse{
				Summaries: []*proto.OrganizationDeletionSummary{
					{OrganizationId: "org-1", EnvironmentsDeleted: 1},
				},
			},
		},
		{
			desc: "success no force",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-1").
					Return(&domain.Organization{
						Organization: &proto.Organization{Id: "org-1"},
					}, nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					ListProjects(gomock.Any(), gomock.Any()).
					Return([]*proto.Project{}, 0, int64(0), nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{
						{Email: "demo@bucketeer.io", OrganizationId: "org-1"},
					}, 1, int64(1), nil)
				s.teamStorage.(*teamstoragemock.MockTeamStorage).EXPECT().
					ListTeams(gomock.Any(), gomock.Any()).
					Return([]*teamproto.Team{
						{Id: "team-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				for range 10 {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						CountEnvTargetEntitiesInOrganization(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(2), nil)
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
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					DeleteProjects(gomock.Any(), gomock.Any()).
					Return(nil)
				for range targetEntitiesInOrganization {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						DeleteOrganizationData(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(nil)
				}
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					DeleteOrganizations(gomock.Any(), gomock.Any()).
					Return(nil)
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
				s.publisher.(*publishermock.MockPublisher).EXPECT().
					Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			},
			expectedErr: nil,
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1"},
				Force:           false,
			},
			expected: &proto.DeleteOrganizationDataResponse{
				Summaries: []*proto.OrganizationDeletionSummary{
					{
						OrganizationId:       "org-1",
						EnvironmentsDeleted:  1,
						ProjectsDeleted:      0,
						FeaturesDeleted:      2,
						AccountsDeleted:      1,
						ExperimentsDeleted:   2,
						SubscriptionsDeleted: 2,
						PushesDeleted:        2,
						TagsDeleted:          2,
						TeamsDeleted:         1,
						SegmentsDeleted:      2,
						FlagTriggersDeleted:  2,
						ApiKeysDeleted:       2,
						OperationsDeleted:    2,
						GoalsDeleted:         2,
					},
				},
			},
		},
		{
			desc:  "err: empty organization id",
			setup: func(s *EnvironmentService) {},
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1", ""},
			},
			expectedErr: statusOrganizationIDRequired.Err(),
			expected:    nil,
		},
		{
			desc: "err: system admin organization",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-1").
					Return(&domain.Organization{
						Organization: &proto.Organization{Id: "org-1", SystemAdmin: true},
					}, nil)
			},
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1"},
				Force:           true,
			},
			expectedErr: statusCannotDeleteSystemAdminOrganization.Err(),
			expected:    nil,
		},
		{
			desc: "dry run with force only previews",
			setup: func(s *EnvironmentService) {
				s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
					GetOrganization(gomock.Any(), "org-1").
					Return(&domain.Organization{
						Organization: &proto.Organization{Id: "org-1"},
					}, nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					ListProjects(gomock.Any(), gomock.Any()).
					Return([]*proto.Project{}, 0, int64(0), nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{
						{Email: "demo@bucketeer.io", OrganizationId: "org-1"},
					}, 1, int64(1), nil)
				s.teamStorage.(*teamstoragemock.MockTeamStorage).EXPECT().
					ListTeams(gomock.Any(), gomock.Any()).
					Return([]*teamproto.Team{
						{Id: "team-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil)
				for range 10 {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						CountEnvTargetEntitiesInOrganization(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(0), nil)
				}
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
			},
			expectedErr: nil,
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1"},
				DryRun:          true,
				Force:           true,
			},
			expected: &proto.DeleteOrganizationDataResponse{
				Summaries: []*proto.OrganizationDeletionSummary{
					{
						OrganizationId:       "org-1",
						EnvironmentsDeleted:  1,
						ProjectsDeleted:      0,
						FeaturesDeleted:      0,
						AccountsDeleted:      1,
						ExperimentsDeleted:   0,
						SubscriptionsDeleted: 0,
						PushesDeleted:        0,
						TagsDeleted:          0,
						TeamsDeleted:         1,
						SegmentsDeleted:      0,
						FlagTriggersDeleted:  0,
						ApiKeysDeleted:       0,
						OperationsDeleted:    0,
						GoalsDeleted:         0,
					},
				},
			},
		},
		{
			desc: "success dry with case variant ids",
			setup: func(s *EnvironmentService) {
				for _, id := range []string{"org-1", "ORG-1"} {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						GetOrganization(gomock.Any(), id).
						Return(&domain.Organization{
							Organization: &proto.Organization{Id: "org-1"},
						}, nil)
				}
				s.environmentStorage.(*storagemock.MockEnvironmentStorage).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return([]*proto.EnvironmentV2{
						{Id: "env-1", OrganizationId: "org-1"},
					}, 0, int64(1), nil).Times(2)
				s.projectStorage.(*storagemock.MockProjectStorage).EXPECT().
					ListProjects(gomock.Any(), gomock.Any()).
					Return([]*proto.Project{}, 0, int64(0), nil)
				s.accountStorage.(*accstoragemock.MockAccountStorage).EXPECT().
					ListAccountsV2(gomock.Any(), gomock.Any()).
					Return([]*accountproto.AccountV2{}, 0, int64(0), nil)
				s.teamStorage.(*teamstoragemock.MockTeamStorage).EXPECT().
					ListTeams(gomock.Any(), gomock.Any()).
					Return([]*teamproto.Team{}, 0, int64(0), nil)
				for range 10 {
					s.orgStorage.(*storagemock.MockOrganizationStorage).EXPECT().
						CountEnvTargetEntitiesInOrganization(gomock.Any(), gomock.Any(), gomock.Any()).
						Return(int64(0), nil)
				}
				s.dbClient.(*dbmock.MockClient).EXPECT().RunInTransactionV2(
					gomock.Any(), gomock.Any(),
				).DoAndReturn(func(ctx context.Context, fn func(ctx context.Context) error) error {
					return fn(ctx)
				})
			},
			expectedErr: nil,
			req: &proto.DeleteOrganizationDataRequest{
				OrganizationIds: []string{"org-1", "ORG-1"},
				DryRun:          true,
			},
			expected: &proto.DeleteOrganizationDataResponse{
				Summaries: []*proto.OrganizationDeletionSummary{
					{
						OrganizationId:      "org-1",
						EnvironmentsDeleted: 1,
					},
				},
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			service := newEnvironmentService(t, mockController, nil)
			if p.setup != nil {
				p.setup(service)
			}
			resp, err := service.DeleteOrganizationData(ctx, p.req)
			assert.Equal(t, p.expectedErr, err)
			if !protobuf.Equal(p.expected, resp) {
				t.Errorf("expected %+v, got %+v", p.expected, resp)
			}
		})
	}
}
