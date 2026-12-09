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
	"fmt"
	"time"

	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"

	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mock"
	tagstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/tag/storage/mock"

	accountclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	aoclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client/mock"
	autoopsclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client/mock"
	cachev3mock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	envclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client/mock"
	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	experimentstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	databasemock "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	environmentId = "test"
	tag           = "tag"
	userID        = "user-id"
)

var (
	defaultOptions = options{
		logger: zap.NewNop(),
	}
)

type dummyWebhookCryptoUtil struct{}

func (u *dummyWebhookCryptoUtil) Encrypt(ctx context.Context, data []byte) ([]byte, error) {
	return []byte(data), nil
}

func (u *dummyWebhookCryptoUtil) Decrypt(ctx context.Context, data []byte) ([]byte, error) {
	return []byte(data), nil
}

func createContextWithToken() context.Context {
	token := &token.AccessToken{
		Issuer:        "issuer",
		Audience:      "audience",
		Expiry:        time.Now().AddDate(100, 0, 0),
		IssuedAt:      time.Now(),
		Email:         "email",
		IsSystemAdmin: true,
	}
	ctx := context.TODO()
	return context.WithValue(ctx, rpc.AccessTokenKey, token)
}

func createContextWithTokenRoleUnassigned() context.Context {
	token := &token.AccessToken{
		Issuer:   "issuer",
		Audience: "audience",
		Expiry:   time.Now().AddDate(100, 0, 0),
		IssuedAt: time.Now(),
		Email:    "email",
	}
	ctx := context.TODO()
	return context.WithValue(ctx, rpc.AccessTokenKey, token)
}

// FIXME: Deprecated. Do not use for a new test. Replace this with createFeatureServiceNew.
func createFeatureService(c *gomock.Controller) *FeatureService {
	p := publishermock.NewMockPublisher(c)
	p.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	p.EXPECT().PublishMulti(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	a := accountclientmock.NewMockClient(c)
	ar := &accountproto.GetAccountV2ByEnvironmentIDResponse{
		Account: &accountproto.AccountV2{
			Email:            "email",
			OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
			EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
				{
					EnvironmentId: "ns0",
					Role:          accountproto.AccountV2_Role_Environment_EDITOR,
				},
			},
		},
	}
	a.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any()).Return(ar, nil).AnyTimes()
	e := experimentclientmock.NewMockClient(c)
	e.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(&experimentproto.ListExperimentsResponse{}, nil).AnyTimes()
	experiments := experimentstoragemock.NewMockExperimentStorage(c)
	experiments.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(nil, 0, int64(0), nil).AnyTimes()
	at := autoopsclientmock.NewMockClient(c)
	env := envclientmock.NewMockClient(c)
	at.EXPECT().ListProgressiveRollouts(gomock.Any(), gomock.Any()).Return(&autoopsproto.ListProgressiveRolloutsResponse{}, nil).AnyTimes()
	return &FeatureService{
		mock.NewMockFlagTriggerStorage(c),
		mock.NewMockFeatureStorage(c),
		mock.NewMockSegmentStorage(c),
		mock.NewMockSegmentUserStorage(c),
		mock.NewMockScheduledFlagChangeStorage(c),
		nil,
		experiments,
		tagstoragemock.NewMockTagStorage(c),
		databasemock.NewMockClient(c),
		a,
		e,
		cachev3mock.NewMockFeaturesCache(c),
		nil,
		at,
		env,
		cachev3mock.NewMockSegmentUsersCache(c),
		cachev3mock.NewMockUserAttributesCache(c),
		p,
		p,
		singleflight.Group{},
		"http://localhost",
		&defaultOptions,
		defaultOptions.logger,
	}
}

func createFeatureServiceNew(c *gomock.Controller) *FeatureService {
	segmentUsersPublisher := publishermock.NewMockPublisher(c)
	domainPublisher := publishermock.NewMockPublisher(c)
	a := accountclientmock.NewMockClient(c)
	ar := &accountproto.GetAccountV2Response{
		Account: &accountproto.AccountV2{
			Email: "email",
		},
	}
	a.EXPECT().GetAccountV2(gomock.Any(), gomock.Any()).Return(ar, nil).AnyTimes()
	arByEnv := &accountproto.GetAccountV2ByEnvironmentIDResponse{
		Account: &accountproto.AccountV2{
			Email:            "email",
			OrganizationRole: accountproto.AccountV2_Role_Organization_ADMIN,
			EnvironmentRoles: []*accountproto.AccountV2_EnvironmentRole{
				{EnvironmentId: "namespace", Role: accountproto.AccountV2_Role_Environment_EDITOR},
			},
		},
	}
	a.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any()).Return(arByEnv, nil).AnyTimes()
	experiments := experimentstoragemock.NewMockExperimentStorage(c)
	experiments.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(nil, 0, int64(0), nil).AnyTimes()
	return &FeatureService{
		flagTriggerStorage:         mock.NewMockFlagTriggerStorage(c),
		featureStorage:             mock.NewMockFeatureStorage(c),
		segmentStorage:             mock.NewMockSegmentStorage(c),
		segmentUserStorage:         mock.NewMockSegmentUserStorage(c),
		scheduledFlagChangeStorage: mock.NewMockScheduledFlagChangeStorage(c),
		experimentStorage:          experiments,
		dbClient:                   databasemock.NewMockClient(c),
		tagStorage:                 tagstoragemock.NewMockTagStorage(c),
		accountClient:              a,
		autoOpsClient:              aoclientmock.NewMockClient(c),
		experimentClient:           experimentclientmock.NewMockClient(c),
		environmentClient:          envclientmock.NewMockClient(c),
		featuresCache:              cachev3mock.NewMockFeaturesCache(c),
		segmentUsersPublisher:      segmentUsersPublisher,
		userAttributesCache:        cachev3mock.NewMockUserAttributesCache(c),
		domainPublisher:            domainPublisher,
		triggerURL:                 "http://localhost",
		opts:                       &defaultOptions,
		logger:                     defaultOptions.logger,
	}
}

func createFeatureServiceWithGetAccountByEnvironmentMock(c *gomock.Controller, ro accountproto.AccountV2_Role_Organization, re accountproto.AccountV2_Role_Environment) *FeatureService {
	segmentUsersPublisher := publishermock.NewMockPublisher(c)
	domainPublisher := publishermock.NewMockPublisher(c)
	a := accountclientmock.NewMockClient(c)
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
	a.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any()).Return(ar, nil).AnyTimes()
	experiments := experimentstoragemock.NewMockExperimentStorage(c)
	experiments.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).Return(nil, 0, int64(0), nil).AnyTimes()
	return &FeatureService{
		flagTriggerStorage:         mock.NewMockFlagTriggerStorage(c),
		featureStorage:             mock.NewMockFeatureStorage(c),
		scheduledFlagChangeStorage: mock.NewMockScheduledFlagChangeStorage(c),
		experimentStorage:          experiments,
		segmentUsersCache:          cachev3mock.NewMockSegmentUsersCache(c),
		segmentStorage:             mock.NewMockSegmentStorage(c),
		segmentUserStorage:         mock.NewMockSegmentUserStorage(c),
		dbClient:                   databasemock.NewMockClient(c),
		accountClient:              a,
		autoOpsClient:              aoclientmock.NewMockClient(c),
		experimentClient:           experimentclientmock.NewMockClient(c),
		environmentClient:          envclientmock.NewMockClient(c),
		featuresCache:              cachev3mock.NewMockFeaturesCache(c),
		segmentUsersPublisher:      segmentUsersPublisher,
		userAttributesCache:        cachev3mock.NewMockUserAttributesCache(c),
		domainPublisher:            domainPublisher,
		triggerURL:                 "http://localhost",
		opts:                       &defaultOptions,
		logger:                     defaultOptions.logger,
	}
}

func createFeatureVariations() []*featureproto.Variation {
	return []*featureproto.Variation{
		{
			Value:       "variation_value_1",
			Name:        "variation_name_1",
			Description: "variation_description_1",
		},
		{
			Value:       "variation_value_2",
			Name:        "variation_name_2",
			Description: "variation_description_2",
		},
	}
}

func createFeatureTags() []string {
	return []string{"feature-tag-1", "feature-tag-2", "feature-tag-3"}
}

func contains(needle string, haystack []string) bool {
	for i := range haystack {
		if haystack[i] == needle {
			return true
		}
	}
	return false
}

type msgLengthMatcher struct{ length int }

func newMsgLengthMatcher(length int) gomock.Matcher {
	return &msgLengthMatcher{length: length}
}

func (m *msgLengthMatcher) Matches(x interface{}) bool {
	return len(x.([]publisher.Message)) == m.length
}

func (m *msgLengthMatcher) String() string {
	return fmt.Sprintf("length: %d", m.length)
}
