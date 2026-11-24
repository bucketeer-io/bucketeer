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
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	accountclient "github.com/bucketeer-io/bucketeer/v2/pkg/account/client"
	accdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	v2acc "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/auth"
	"github.com/bucketeer-io/bucketeer/v2/pkg/auth/google"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	v2 "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	ftstorage "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	"github.com/bucketeer-io/bucketeer/v2/pkg/role"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database"
	teamstorage "github.com/bucketeer-io/bucketeer/v2/pkg/team/storage"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	authproto "github.com/bucketeer-io/bucketeer/v2/proto/auth"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

type options struct {
	emailFilter               *regexp.Regexp
	isDemoSiteEnabled         bool
	isDataDeletionEnabled     bool
	isAuditLogDeletionEnabled bool
	caches                    *caches
	logger                    *zap.Logger
}

type Option func(*options)

func WithEmailFilter(regexp *regexp.Regexp) Option {
	return func(opts *options) {
		opts.emailFilter = regexp
	}
}

func WithLogger(logger *zap.Logger) Option {
	return func(opts *options) {
		opts.logger = logger
	}
}

// WithDataDeletionEnabled unlocks DeleteOrganizationData and DeleteEnvironmentData.
func WithDataDeletionEnabled(isDataDeletionEnabled bool) Option {
	return func(opts *options) {
		opts.isDataDeletionEnabled = isDataDeletionEnabled
	}
}

// WithAuditLogDeletionEnabled makes the deletion APIs clear the audit logs of the deleted data.
func WithAuditLogDeletionEnabled(isAuditLogDeletionEnabled bool) Option {
	return func(opts *options) {
		opts.isAuditLogDeletionEnabled = isAuditLogDeletionEnabled
	}
}

// WithCaches sets the Redis instances the services share, so deleting an environment can evict its entries.
func WithCaches(nonPersistentRedis, persistentRedis cache.MultiGetDeleteCountCache) Option {
	return func(opts *options) {
		opts.caches = &caches{
			features:               cachev3.NewFeaturesCache(nonPersistentRedis, 0),
			segmentUsers:           cachev3.NewSegmentUsersCache(nonPersistentRedis, 0),
			environmentAPIKey:      cachev3.NewEnvironmentAPIKeyCache(nonPersistentRedis, 0),
			experiments:            cachev3.NewExperimentsCache(nonPersistentRedis),
			holdoutGroup:           cachev3.NewHoldoutGroupCache(nonPersistentRedis, 0),
			holdoutMeasuredGroups:  cachev3.NewHoldoutMeasuredGroupsCache(nonPersistentRedis),
			autoOpsRules:           cachev3.NewAutoOpsRulesCache(nonPersistentRedis, 0),
			persistentAutoOpsRules: cachev3.NewAutoOpsRulesCache(persistentRedis, 0),
		}
	}
}

func WithDemoSiteEnabled(isDemoSiteEnabled bool) Option {
	return func(opts *options) {
		opts.isDemoSiteEnabled = isDemoSiteEnabled
	}
}

type EnvironmentService struct {
	issuer              string
	audience            string
	signer              token.Signer
	accountClient       accountclient.Client
	dbClient            database.Client
	projectStorage      v2.ProjectStorage
	orgStorage          v2.OrganizationStorage
	environmentStorage  v2.EnvironmentStorage
	accountStorage      v2acc.AccountStorage
	teamStorage         teamstorage.TeamStorage
	featureStorage      ftstorage.FeatureStorage
	caches              *caches
	publisher           publisher.Publisher
	googleAuthenticator auth.Authenticator
	verifier            token.Verifier
	opts                *options
	logger              *zap.Logger
}

func NewEnvironmentService(
	ac accountclient.Client,
	dbClient database.Client,
	projectStorage v2.ProjectStorage,
	orgStorage v2.OrganizationStorage,
	environmentStorage v2.EnvironmentStorage,
	accountStorage v2acc.AccountStorage,
	teamStorage teamstorage.TeamStorage,
	featureStorage ftstorage.FeatureStorage,
	publisher publisher.Publisher,
	config *auth.OAuthConfig,
	issuer string,
	audience string,
	signer token.Signer,
	verifier token.Verifier,
	opts ...Option,
) *EnvironmentService {
	dopts := &options{
		logger: zap.NewNop(),
	}
	for _, opt := range opts {
		opt(dopts)
	}
	logger := dopts.logger.Named("api")
	return &EnvironmentService{
		accountClient:      ac,
		dbClient:           dbClient,
		projectStorage:     projectStorage,
		orgStorage:         orgStorage,
		environmentStorage: environmentStorage,
		accountStorage:     accountStorage,
		teamStorage:        teamStorage,
		featureStorage:     featureStorage,
		caches:             dopts.caches,
		publisher:          publisher,
		googleAuthenticator: google.NewAuthenticator(
			&config.GoogleConfig, logger,
		),
		issuer:   issuer,
		audience: audience,
		signer:   signer,
		verifier: verifier,
		opts:     dopts,
		logger:   logger,
	}
}

func (s *EnvironmentService) Register(server *grpc.Server) {
	environmentproto.RegisterEnvironmentServiceServer(server, s)
}

func (s *EnvironmentService) ExchangeDemoToken(
	ctx context.Context,
	req *environmentproto.ExchangeDemoTokenRequest,
) (*environmentproto.ExchangeDemoTokenResponse, error) {
	if !s.opts.isDemoSiteEnabled {
		s.logger.Error("Demo site is not enabled",
			zap.Any("type", req.Type),
			zap.String("redirect_url", req.RedirectUrl),
		)
		return nil, statusDemoSiteDisabled.Err()
	}
	if err := validateExchangeDemoTokenRequest(req); err != nil {
		s.logger.Error("Failed to validate the exchange demo token request",
			zap.Error(err),
			zap.Any("type", req.Type),
			zap.String("redirect_url", req.RedirectUrl),
		)
		return nil, err
	}
	authenticator, err := s.getAuthenticator(req.Type)
	if err != nil {
		s.logger.Error("Failed to get the authenticator",
			zap.Error(err),
			zap.Any("type", req.Type),
			zap.String("redirect_url", req.RedirectUrl),
		)
		return nil, statusInternal.Err()
	}
	userInfo, err := authenticator.Exchange(ctx, req.Code, req.RedirectUrl)
	if err != nil {
		s.logger.Error("Failed to exchange",
			zap.Error(err),
			zap.Any("type", req.Type),
			zap.String("redirect_url", req.RedirectUrl),
		)
		return nil, statusInternal.Err()
	}
	existedInSystem, err := s.checkEmailExistedInSystem(ctx, userInfo.Email)
	if err != nil {
		return nil, err
	}
	if existedInSystem {
		s.logger.Error("Email already exists in the system",
			zap.String("email", userInfo.Email),
			zap.Any("type", req.Type),
			zap.String("redirect_url", req.RedirectUrl),
		)
		return nil, statusUserAlreadyInOrganization.Err()
	}

	demoToken, err := s.generateDemoToken(ctx, userInfo.Email)
	if err != nil {
		s.logger.Error("Failed to generate demoToken",
			zap.Error(err),
			zap.Any("type", req.Type),
			zap.String("redirect_url", req.RedirectUrl),
		)
		return nil, err
	}
	return &environmentproto.ExchangeDemoTokenResponse{
		DemoCreationToken: demoToken,
	}, nil
}

func (s *EnvironmentService) checkEmailExistedInSystem(
	ctx context.Context,
	email string,
) (bool, error) {
	getAccountOrgs, err := s.accountClient.GetMyOrganizationsByEmail(ctx, &accproto.GetMyOrganizationsByEmailRequest{
		Email: email,
	})
	if err != nil {
		s.logger.Error(
			"Failed to get organizations by email",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.String("email", email), zap.Error(err))...,
		)
		return false, statusInternal.Err()
	}
	if len(getAccountOrgs.Organizations) > 0 {
		s.logger.Error(
			"Email already exists in the system",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.String("email", email))...)
		return true, nil
	}
	return false, nil
}

func (s *EnvironmentService) generateDemoToken(
	ctx context.Context,
	userEmail string,
) (*environmentproto.DemoCreationToken, error) {
	if err := s.checkEmail(userEmail); err != nil {
		s.logger.Error(
			"Access denied email",
			log.FieldsFromIncomingContext(ctx).AddFields(zap.String("email", userEmail))...,
		)
		return nil, err
	}

	// Create demo access token
	timeNow := time.Now()
	accessTokenTTL := timeNow.Add(5 * time.Minute)
	accessToken := &token.DemoCreationToken{
		Issuer:   s.issuer,
		Subject:  userEmail,
		Audience: s.audience,
		Expiry:   accessTokenTTL,
		IssuedAt: timeNow,
		Email:    userEmail,
	}

	signedAccessToken, err := s.signer.SignDemoCreationToken(accessToken)
	if err != nil {
		s.logger.Error(
			"Failed to sign access token",
			zap.Error(err),
		)
		return nil, statusInternal.Err()
	}

	return &environmentproto.DemoCreationToken{
		AccessToken: signedAccessToken,
		TokenType:   "Bearer",
		Expiry:      accessTokenTTL.Unix(),
	}, nil
}

func (s *EnvironmentService) checkEmail(
	email string,
) error {
	if s.opts.emailFilter == nil {
		return nil
	}
	if s.opts.emailFilter.MatchString(email) {
		return nil
	}
	return statusPermissionDenied.Err()
}

func (s *EnvironmentService) getAuthenticator(
	authType authproto.AuthType,
) (auth.Authenticator, error) {
	switch authType {
	case authproto.AuthType_AUTH_TYPE_GOOGLE:
		return s.googleAuthenticator, nil
	default:
		// Any auth type without a configured authenticator (including the
		// not yet supported GitHub type) is rejected here, so callers never
		// receive a nil authenticator.
		s.logger.Error("Unknown auth type", zap.String("authType", authType.String()))
		return nil, auth.StatusUnknownAuthType.Err()
	}
}

func validateExchangeDemoTokenRequest(
	req *environmentproto.ExchangeDemoTokenRequest,
) error {
	if req.Type == authproto.AuthType_AUTH_TYPE_UNSPECIFIED {
		return auth.StatusMissingAuthType.Err()
	}
	if req.Code == "" {
		return auth.StatusMissingCode.Err()
	}
	if req.RedirectUrl == "" {
		return auth.StatusMissingRedirectURL.Err()
	}
	return nil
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

func (s *EnvironmentService) checkSystemAdminRole(
	ctx context.Context,
) (*eventproto.Editor, error) {
	editor, err := role.CheckSystemAdminRole(ctx)
	if err != nil {
		switch status.Code(err) {
		case codes.Unauthenticated:
			s.logger.Error(
				"Unauthenticated",
				log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
			)
			return nil, statusUnauthenticated.Err()
		case codes.PermissionDenied:
			s.logger.Error(
				"Permission denied",
				log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
			)
			return nil, statusPermissionDenied.Err()
		default:
			s.logger.Error(
				"Failed to check role",
				log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
			)
			return nil, api.NewGRPCStatus(err).Err()
		}
	}
	return editor, nil
}

func (s *EnvironmentService) checkOrganizationRole(
	ctx context.Context,
	organizationID string,
	requiredRole accproto.AccountV2_Role_Organization,
) (*eventproto.Editor, error) {
	return role.CheckOrganizationRoleWithLog(
		ctx,
		requiredRole,
		organizationID,
		func(email string) (*accproto.GetAccountV2Response, error) {
			return s.accountClient.GetAccountV2(ctx, &accproto.GetAccountV2Request{
				Email:          email,
				OrganizationId: organizationID,
			})
		},
		s.logger,
		statusUnauthenticated.Err(),
		statusPermissionDenied.Err(),
		func(err error) error { return api.NewGRPCStatus(err).Err() },
	)
}

func (s *EnvironmentService) checkOrganizationRoleByEnvironmentID(
	ctx context.Context,
	requiredRole accproto.AccountV2_Role_Organization,
	environmentID string,
) (*eventproto.Editor, error) {
	return role.CheckOrganizationRoleByEnvironmentIDWithLog(
		ctx,
		requiredRole,
		environmentID,
		func(email string) (*accproto.GetAccountV2Response, error) {
			account, err := s.getAccountV2ByEnvironmentID(ctx, email, environmentID)
			if err != nil {
				return nil, err
			}
			return &accproto.GetAccountV2Response{Account: account.AccountV2}, nil
		},
		s.logger,
		statusUnauthenticated.Err(),
		statusPermissionDenied.Err(),
		func(err error) error { return api.NewGRPCStatus(err).Err() },
	)
}

func (s *EnvironmentService) getAccountV2ByEnvironmentID(
	ctx context.Context,
	email, environmentID string,
) (*accdomain.AccountV2, error) {
	account, err := s.accountStorage.GetAccountV2ByEnvironmentID(ctx, email, environmentID)
	if err != nil {
		if errors.Is(err, v2acc.ErrAccountNotFound) {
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

// publishDomainEvent publishes a domain event after the transaction that
// produced it has committed. Publishing inside the transaction would emit the
// event even when the transaction is rolled back afterwards.
// On failure it logs the publisher error and returns statusInternal, so the
// caller does not receive a success response for a committed change whose
// event was never published, and the publisher's error text does not leak
// into the response.
func (s *EnvironmentService) publishDomainEvent(
	ctx context.Context,
	event *eventproto.Event,
) error {
	if err := s.publisher.Publish(ctx, event); err != nil {
		s.logger.Error(
			"Failed to publish domain event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("organizationId", event.OrganizationId),
			)...,
		)
		return statusInternal.Err()
	}
	return nil
}
