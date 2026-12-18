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

package processor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	accountdomain "github.com/bucketeer-io/bucketeer/v2/pkg/account/domain"
	accstorage "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accountstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mock"
	autoopsclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	cachev3mock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	domaineventdomain "github.com/bucketeer-io/bucketeer/v2/pkg/domainevent/domain"
	experimentclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client/mock"
	experimentdomain "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/domain"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	featureclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	holdoutmock "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	publishermock "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/puller"
	redispubsub "github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/redis"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	domaineventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

type testNetError struct {
	timeout   bool
	temporary bool
	msg       string
}

func (e *testNetError) Error() string   { return e.msg }
func (e *testNetError) Timeout() bool   { return e.timeout }
func (e *testNetError) Temporary() bool { return e.temporary }

var _ net.Error = (*testNetError)(nil)

type cacheRefresherMocks struct {
	featureClient          *featureclientmock.MockClient
	experimentClient       *experimentclientmock.MockClient
	autoOpsClient          *autoopsclientmock.MockClient
	accountStorage         *accountstoragemock.MockAccountStorage
	featuresCache          *cachev3mock.MockFeaturesCache
	segmentUsersCache      *cachev3mock.MockSegmentUsersCache
	environmentAPIKeyCache *cachev3mock.MockEnvironmentAPIKeyCache
	experimentsCache       *cachev3mock.MockExperimentsCache
	autoOpsRulesCache      *cachev3mock.MockAutoOpsRulesCache
	invalidationPublisher  *publishermock.MockPublisher
}

func newCacheRefresherWithMocks(t *testing.T) (*cacheRefresher, *cacheRefresherMocks) {
	ctrl := gomock.NewController(t)
	m := &cacheRefresherMocks{
		featureClient:          featureclientmock.NewMockClient(ctrl),
		experimentClient:       newExperimentClientMock(ctrl),
		autoOpsClient:          autoopsclientmock.NewMockClient(ctrl),
		accountStorage:         accountstoragemock.NewMockAccountStorage(ctrl),
		featuresCache:          cachev3mock.NewMockFeaturesCache(ctrl),
		segmentUsersCache:      cachev3mock.NewMockSegmentUsersCache(ctrl),
		environmentAPIKeyCache: cachev3mock.NewMockEnvironmentAPIKeyCache(ctrl),
		experimentsCache:       cachev3mock.NewMockExperimentsCache(ctrl),
		autoOpsRulesCache:      cachev3mock.NewMockAutoOpsRulesCache(ctrl),
		invalidationPublisher:  publishermock.NewMockPublisher(ctrl),
	}
	p := NewCacheRefresher(
		m.featureClient,
		m.experimentClient,
		m.autoOpsClient,
		m.accountStorage,
		m.featuresCache,
		m.segmentUsersCache,
		m.environmentAPIKeyCache,
		m.experimentsCache,
		m.autoOpsRulesCache,
		nil,
		nil,
		nil,
		m.invalidationPublisher,
		zap.NewNop(),
	).(*cacheRefresher)
	p.now = func() time.Time { return refresherFixedNow }
	return p, m
}

// refresherFixedNow is the deterministic clock used by the test refresher;
// refresherFixedGeneration is the generation every PutIfNewer is expected to
// carry.
var (
	refresherFixedNow        = time.Date(2026, 10, 9, 1, 2, 3, 456_789_000, time.UTC)
	refresherFixedGeneration = refresherFixedNow.UnixNano()
)

func TestNewCacheRefresherUsesWallClock(t *testing.T) {
	t.Parallel()
	p := NewCacheRefresher(
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, zap.NewNop(),
	).(*cacheRefresher)
	require.NotNil(t, p.now)
	before := time.Now()
	assert.False(t, p.now().Before(before))
}

// The generation must be captured before the first ListFeatures page is
// requested; otherwise a read that began before a concurrent writer's could
// be stamped after it and win incorrectly.
func TestCacheRefresherFeaturesGenerationCapturedBeforeFetch(t *testing.T) {
	t.Parallel()
	cr, mocks := newCacheRefresherWithMocks(t)
	first := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	calls := 0
	cr.now = func() time.Time {
		calls++
		return first.Add(time.Duration(calls) * time.Hour)
	}
	mocks.featureClient.EXPECT().
		ListFeatures(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, *featureproto.ListFeaturesRequest, ...grpc.CallOption) (*featureproto.ListFeaturesResponse, error) {
			assert.Equal(t, 1, calls, "generation must be captured before the fetch")
			return &featureproto.ListFeaturesResponse{Features: []*featureproto.Feature{{Id: "f"}}}, nil
		})
	mocks.featuresCache.EXPECT().
		PutIfNewer(gomock.Any(), "env-1", first.Add(time.Hour).UnixNano()).
		Return(true, nil)
	mocks.invalidationPublisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)

	err := cr.refreshFeatures(context.Background(), &domaineventproto.Event{
		EntityType:    domaineventproto.Event_FEATURE,
		EntityId:      "feature-id-1",
		EnvironmentId: "env-1",
		Type:          domaineventproto.Event_FEATURE_UPDATED,
	})
	require.NoError(t, err)
}

// A rejected (stale) write is not an error: the event is acked, the stale
// counter is incremented, and the L1 invalidation is still published so api
// pods pick up the newer snapshot that is already in L2.
//
// Not parallel: the stale counter is process-global and asserted by delta.
func TestCacheRefresherHandleMessageStalePutStillPublishesAndAcks(t *testing.T) {
	cr, mocks := newCacheRefresherWithMocks(t)

	mocks.featureClient.EXPECT().
		ListFeatures(gomock.Any(), gomock.Any()).
		Return(&featureproto.ListFeaturesResponse{Features: []*featureproto.Feature{{Id: "f"}}}, nil)
	mocks.featuresCache.EXPECT().
		PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
		Return(false, nil)
	mocks.invalidationPublisher.EXPECT().
		Publish(gomock.Any(), gomock.Any()).
		Return(nil)

	data, err := proto.Marshal(&domaineventproto.Event{
		Id:            "evt-feature",
		EntityType:    domaineventproto.Event_FEATURE,
		EntityId:      "feature-id-1",
		EnvironmentId: "env-1",
		Type:          domaineventproto.Event_FEATURE_UPDATED,
	})
	require.NoError(t, err)

	staleCounter := cachev3.FeaturesPutRejectedStaleCounter(cachev3.FeaturesWriterRefresher, "env-1")
	staleBefore := testutil.ToFloat64(staleCounter)
	acked := false
	nacked := false
	msg := &puller.Message{
		Data: data,
		Ack:  func() { acked = true },
		Nack: func() { nacked = true },
	}
	cr.handleMessage(context.Background(), msg)

	assert.True(t, acked)
	assert.False(t, nacked)
	assert.Equal(t, float64(1), testutil.ToFloat64(staleCounter)-staleBefore)
}

// An accepted write must not touch the stale counter.
// Not parallel: the stale counter is process-global and asserted by delta.
func TestCacheRefresherAcceptedPutDoesNotCountStale(t *testing.T) {
	cr, mocks := newCacheRefresherWithMocks(t)
	mocks.featureClient.EXPECT().
		ListFeatures(gomock.Any(), gomock.Any()).
		Return(&featureproto.ListFeaturesResponse{}, nil)
	mocks.featuresCache.EXPECT().
		PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
		Return(true, nil)
	mocks.invalidationPublisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)

	staleCounter := cachev3.FeaturesPutRejectedStaleCounter(cachev3.FeaturesWriterRefresher, "env-1")
	staleBefore := testutil.ToFloat64(staleCounter)
	err := cr.refreshFeatures(context.Background(), &domaineventproto.Event{
		EntityType:    domaineventproto.Event_FEATURE,
		EnvironmentId: "env-1",
		Type:          domaineventproto.Event_FEATURE_UPDATED,
	})
	require.NoError(t, err)
	assert.Equal(t, float64(0), testutil.ToFloat64(staleCounter)-staleBefore)
}

// When the fetch fails the cache must not be touched and no generation is
// consumed by a write.
func TestCacheRefresherFetchFailureSkipsPut(t *testing.T) {
	t.Parallel()
	cr, mocks := newCacheRefresherWithMocks(t)
	fetchErr := errors.New("feature service unavailable")
	mocks.featureClient.EXPECT().
		ListFeatures(gomock.Any(), gomock.Any()).
		Return(nil, fetchErr)
	err := cr.refreshFeatures(context.Background(), &domaineventproto.Event{
		EntityType:    domaineventproto.Event_FEATURE,
		EnvironmentId: "env-1",
	})
	assert.Equal(t, fetchErr, err)
}

func TestCacheRefresherHandleMessage(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		desc  string
		event *domaineventproto.Event
		setup func(m *cacheRefresherMocks, event *domaineventproto.Event)
	}{
		{
			desc: "feature event refreshes features cache and publishes invalidation",
			event: &domaineventproto.Event{
				Id:            "evt-feature",
				EntityType:    domaineventproto.Event_FEATURE,
				EntityId:      "feature-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_FEATURE_UPDATED,
			},
			setup: func(m *cacheRefresherMocks, _ *domaineventproto.Event) {
				m.featureClient.EXPECT().
					ListFeatures(gomock.Any(), gomock.Any()).
					Return(&featureproto.ListFeaturesResponse{
						Features: []*featureproto.Feature{
							{Id: "feature-id-1"},
						},
						Cursor: "",
					}, nil)
				m.featuresCache.EXPECT().
					PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
					Return(true, nil)
				m.invalidationPublisher.EXPECT().
					Publish(gomock.Any(), gomock.Any()).
					Return(nil)
			},
		},
		{
			desc: "segment delete evicts L2 and publishes invalidation without calling ListSegmentUsers/GetSegment",
			event: &domaineventproto.Event{
				Id:            "evt-segment-delete",
				EntityType:    domaineventproto.Event_SEGMENT,
				EntityId:      "segment-id-deleted",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_SEGMENT_DELETED,
			},
			setup: func(m *cacheRefresherMocks, _ *domaineventproto.Event) {
				// Crucially: NO ListSegmentUsers / GetSegment calls — those would
				// return NotFound for a deleted segment and the refresh would be
				// dropped, leaving stale users in L2.
				m.segmentUsersCache.EXPECT().
					Evict("segment-id-deleted", "env-1").
					Return(nil)
				m.invalidationPublisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			desc: "segment event refreshes segment users cache and publishes invalidation",
			event: &domaineventproto.Event{
				Id:            "evt-segment",
				EntityType:    domaineventproto.Event_SEGMENT,
				EntityId:      "segment-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_SEGMENT_USER_ADDED,
			},
			setup: func(m *cacheRefresherMocks, event *domaineventproto.Event) {
				m.featureClient.EXPECT().
					ListSegmentUsers(
						gomock.Any(),
						gomock.Any(),
						gomock.Eq(grpc.MaxCallRecvMsgSize(featureclient.MaxSegmentUsersResponseBytes)),
					).
					Return(&featureproto.ListSegmentUsersResponse{
						Users: []*featureproto.SegmentUser{
							{Id: "user-1", SegmentId: "segment-id-1"},
						},
					}, nil)
				segmentRules := []*featureproto.Rule{
					{
						Id: "segment-rule-1",
						Clauses: []*featureproto.Clause{
							{
								Id:        "segment-clause-1",
								Attribute: "plan",
								Operator:  featureproto.Clause_EQUALS,
								Values:    []string{"premium"},
							},
						},
					},
				}
				m.featureClient.EXPECT().
					GetSegment(gomock.Any(), gomock.Any()).
					Return(&featureproto.GetSegmentResponse{
						Segment: &featureproto.Segment{
							Id:        "segment-id-1",
							Rules:     segmentRules,
							UpdatedAt: 12345,
						},
					}, nil)
				m.segmentUsersCache.EXPECT().
					Put(gomock.Any(), "env-1").
					DoAndReturn(func(su *featureproto.SegmentUsers, envID string) error {
						// The cached blob must carry the segment rules so
						// rule-based membership survives the refresh.
						assert.Equal(t, segmentRules, su.Rules)
						assert.Equal(t, int64(12345), su.UpdatedAt)
						assert.Len(t, su.Users, 1)
						return nil
					})
				m.invalidationPublisher.EXPECT().
					Publish(gomock.Any(), gomock.Any()).
					Return(nil)
			},
		},
		{
			desc: "api key event refreshes environment api key cache and publishes invalidation",
			event: &domaineventproto.Event{
				Id:            "evt-apikey",
				EntityType:    domaineventproto.Event_APIKEY,
				EntityId:      "apikey-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_APIKEY_CHANGED,
				EntityData:    `{"api_key": "secret-123"}`,
			},
			setup: func(m *cacheRefresherMocks, event *domaineventproto.Event) {
				m.accountStorage.EXPECT().
					GetEnvironmentAPIKey(gomock.Any(), "secret-123").
					Return(&accountdomain.EnvironmentAPIKey{
						EnvironmentAPIKey: &accountproto.EnvironmentAPIKey{
							ApiKey: &accountproto.APIKey{Id: "apikey-id-1", ApiKey: "secret-123"},
						},
					}, nil)
				m.environmentAPIKeyCache.EXPECT().
					Put("secret-123", gomock.Any()).
					Return(nil)
				m.invalidationPublisher.EXPECT().
					Publish(gomock.Any(), gomock.Any()).
					Return(nil)
			},
		},
		{
			desc: "api key event refreshes both previous and current secrets",
			event: &domaineventproto.Event{
				Id:                 "evt-apikey-2",
				EntityType:         domaineventproto.Event_APIKEY,
				EntityId:           "apikey-id-1",
				EnvironmentId:      "env-1",
				Type:               domaineventproto.Event_APIKEY_CHANGED,
				EntityData:         `{"api_key": "new-secret"}`,
				PreviousEntityData: `{"api_key": "old-secret"}`,
			},
			setup: func(m *cacheRefresherMocks, event *domaineventproto.Event) {
				m.accountStorage.EXPECT().
					GetEnvironmentAPIKey(gomock.Any(), "old-secret").
					Return(&accountdomain.EnvironmentAPIKey{
						EnvironmentAPIKey: &accountproto.EnvironmentAPIKey{
							ApiKey: &accountproto.APIKey{Id: "apikey-id-1", ApiKey: "old-secret"},
						},
					}, nil)
				m.environmentAPIKeyCache.EXPECT().Put("old-secret", gomock.Any()).Return(nil)
				m.accountStorage.EXPECT().
					GetEnvironmentAPIKey(gomock.Any(), "new-secret").
					Return(&accountdomain.EnvironmentAPIKey{
						EnvironmentAPIKey: &accountproto.EnvironmentAPIKey{
							ApiKey: &accountproto.APIKey{Id: "apikey-id-1", ApiKey: "new-secret"},
						},
					}, nil)
				m.environmentAPIKeyCache.EXPECT().Put("new-secret", gomock.Any()).Return(nil)
				m.invalidationPublisher.EXPECT().
					Publish(gomock.Any(), gomock.Any()).
					Return(nil)
			},
		},
		{
			desc: "api key event evicts L2 and publishes invalidation when key is missing in DB",
			event: &domaineventproto.Event{
				Id:            "evt-apikey-missing",
				EntityType:    domaineventproto.Event_APIKEY,
				EntityId:      "apikey-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_APIKEY_CHANGED,
				EntityData:    `{"api_key": "deleted-secret"}`,
			},
			setup: func(m *cacheRefresherMocks, event *domaineventproto.Event) {
				m.accountStorage.EXPECT().
					GetEnvironmentAPIKey(gomock.Any(), "deleted-secret").
					Return(nil, accstorage.ErrAPIKeyNotFound)
				m.environmentAPIKeyCache.EXPECT().Evict("deleted-secret").Return(nil)
				m.invalidationPublisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			desc: "experiment event refreshes experiments cache and publishes invalidation",
			event: &domaineventproto.Event{
				Id:            "evt-experiment",
				EntityType:    domaineventproto.Event_EXPERIMENT,
				EntityId:      "experiment-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_EXPERIMENT_CREATED,
			},
			setup: func(m *cacheRefresherMocks, _ *domaineventproto.Event) {
				m.experimentClient.EXPECT().
					ListExperiments(gomock.Any(), gomock.Any()).
					Return(&experimentproto.ListExperimentsResponse{
						Experiments: []*experimentproto.Experiment{
							{Id: "experiment-id-1"},
						},
					}, nil)
				m.experimentsCache.EXPECT().
					PutIfNewer(gomock.Any(), "env-1", gomock.Any()).
					Return(true, nil)
				m.invalidationPublisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			desc: "auto ops rule event refreshes auto ops rules cache and publishes invalidation",
			event: &domaineventproto.Event{
				Id:            "evt-autoops",
				EntityType:    domaineventproto.Event_AUTOOPS_RULE,
				EntityId:      "autoops-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_AUTOOPS_RULE_CREATED,
			},
			setup: func(m *cacheRefresherMocks, _ *domaineventproto.Event) {
				m.autoOpsClient.EXPECT().
					ListAutoOpsRules(gomock.Any(), gomock.Any()).
					Return(&autoopsproto.ListAutoOpsRulesResponse{
						AutoOpsRules: []*autoopsproto.AutoOpsRule{
							{Id: "autoops-id-1"},
						},
					}, nil)
				m.autoOpsRulesCache.EXPECT().
					PutIfNewer(gomock.Any(), "env-1", gomock.Any()).
					Return(true, nil)
				m.invalidationPublisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
			},
		},
		{
			desc: "unrelated entity type does not touch any cache",
			event: &domaineventproto.Event{
				Id:            "evt-account",
				EntityType:    domaineventproto.Event_ACCOUNT,
				EntityId:      "account-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_ACCOUNT_V2_CREATED,
			},
			setup: func(_ *cacheRefresherMocks, _ *domaineventproto.Event) {},
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			cr, mocks := newCacheRefresherWithMocks(t)
			p.setup(mocks, p.event)

			data, err := proto.Marshal(p.event)
			assert.NoError(t, err)

			acked := false
			nacked := false
			msg := &puller.Message{
				Data: data,
				Ack:  func() { acked = true },
				Nack: func() { nacked = true },
			}
			cr.handleMessage(context.Background(), msg)
			assert.True(t, acked, "message should be acked on success")
			assert.False(t, nacked, "message should not be nacked on success")
		})
	}
}

func TestCacheRefresherHandleMessageNackOnRepeatableError(t *testing.T) {
	t.Parallel()

	cr, mocks := newCacheRefresherWithMocks(t)

	mocks.featureClient.EXPECT().
		ListFeatures(gomock.Any(), gomock.Any()).
		Return(nil, context.DeadlineExceeded)

	data, err := proto.Marshal(&domaineventproto.Event{
		Id:            "evt-feature",
		EntityType:    domaineventproto.Event_FEATURE,
		EntityId:      "feature-id-1",
		EnvironmentId: "env-1",
		Type:          domaineventproto.Event_FEATURE_UPDATED,
	})
	assert.NoError(t, err)

	acked := false
	nacked := false
	msg := &puller.Message{
		Data: data,
		Ack:  func() { acked = true },
		Nack: func() { nacked = true },
	}
	cr.handleMessage(context.Background(), msg)

	assert.False(t, acked)
	assert.True(t, nacked)
}

// A Redis refusal of the L2 write or the invalidation publish (OOM, NOPERM,
// READONLY, ...) is not a transport error, but acking would drop the event
// and leave api pods and SSE clients on the old value. It must be nacked so
// the event is redelivered once Redis accepts writes again.
func TestCacheRefresherHandleMessageNacksOnRedisWriteRefusal(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		desc       string
		putErr     error
		publishErr error
	}{
		{
			desc:   "L2 put refused with OOM",
			putErr: errors.New("OOM command not allowed when used memory > 'maxmemory'."),
		},
		{
			desc:   "L2 put refused with READONLY",
			putErr: errors.New("READONLY You can't write against a read only replica."),
		},
		{
			desc:       "publish refused with NOPERM",
			publishErr: errors.New("NOPERM No permissions to access a key"),
		},
		{
			desc:       "publish refused with OOM",
			publishErr: errors.New("OOM command not allowed when used memory > 'maxmemory'."),
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			cr, mocks := newCacheRefresherWithMocks(t)

			mocks.featureClient.EXPECT().
				ListFeatures(gomock.Any(), gomock.Any()).
				Return(&featureproto.ListFeaturesResponse{}, nil)
			mocks.featuresCache.EXPECT().
				PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
				Return(p.putErr == nil, p.putErr)
			if p.putErr == nil {
				mocks.invalidationPublisher.EXPECT().
					Publish(gomock.Any(), gomock.Any()).
					Return(p.publishErr)
			}

			data, err := proto.Marshal(&domaineventproto.Event{
				Id:            "evt-feature",
				EntityType:    domaineventproto.Event_FEATURE,
				EntityId:      "feature-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_FEATURE_UPDATED,
			})
			assert.NoError(t, err)

			acked := false
			nacked := false
			msg := &puller.Message{
				Data: data,
				Ack:  func() { acked = true },
				Nack: func() { nacked = true },
			}
			cr.handleMessage(context.Background(), msg)

			assert.False(t, acked, "must not drop the event when Redis refuses the write")
			assert.True(t, nacked, "must nack so the event is redelivered")
		})
	}
}

// A publish that fails to marshal the event will fail the same way on every
// redelivery, so it is acked as a bad message rather than retried forever.
func TestCacheRefresherHandleMessageAcksOnPublishBadMessage(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		desc       string
		publishErr error
	}{
		{desc: "publisher bad message", publishErr: publisher.ErrBadMessage},
		{desc: "redis stream publisher bad message", publishErr: redispubsub.ErrStreamPublisherBadMessage},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			cr, mocks := newCacheRefresherWithMocks(t)

			mocks.featureClient.EXPECT().
				ListFeatures(gomock.Any(), gomock.Any()).
				Return(&featureproto.ListFeaturesResponse{}, nil)
			mocks.featuresCache.EXPECT().
				PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
				Return(true, nil)
			mocks.invalidationPublisher.EXPECT().
				Publish(gomock.Any(), gomock.Any()).
				Return(p.publishErr)

			data, err := proto.Marshal(&domaineventproto.Event{
				Id:            "evt-feature",
				EntityType:    domaineventproto.Event_FEATURE,
				EntityId:      "feature-id-1",
				EnvironmentId: "env-1",
				Type:          domaineventproto.Event_FEATURE_UPDATED,
			})
			assert.NoError(t, err)

			acked := false
			nacked := false
			msg := &puller.Message{
				Data: data,
				Ack:  func() { acked = true },
				Nack: func() { nacked = true },
			}
			cr.handleMessage(context.Background(), msg)

			assert.True(t, acked)
			assert.False(t, nacked)
		})
	}
}

// Regression test for the shutdown-mid-publish bug: if L2 was successfully
// refreshed but the publish step then fails because the worker context was
// canceled (graceful shutdown), the message must be NACKed so a healthy pod
// can re-publish the L1 invalidation. Acking would leave api pods serving
// stale L1 entries until TTL expiry.
func TestCacheRefresherHandleMessageNacksWhenPublishFailsWithContextCanceled(t *testing.T) {
	t.Parallel()

	cr, mocks := newCacheRefresherWithMocks(t)

	mocks.featureClient.EXPECT().
		ListFeatures(gomock.Any(), gomock.Any()).
		Return(&featureproto.ListFeaturesResponse{}, nil)
	mocks.featuresCache.EXPECT().
		PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
		Return(true, nil)
	mocks.invalidationPublisher.EXPECT().
		Publish(gomock.Any(), gomock.Any()).
		Return(context.Canceled)

	data, err := proto.Marshal(&domaineventproto.Event{
		Id:            "evt-feature",
		EntityType:    domaineventproto.Event_FEATURE,
		EntityId:      "feature-id-1",
		EnvironmentId: "env-1",
		Type:          domaineventproto.Event_FEATURE_UPDATED,
	})
	assert.NoError(t, err)

	acked := false
	nacked := false
	msg := &puller.Message{
		Data: data,
		Ack:  func() { acked = true },
		Nack: func() { nacked = true },
	}
	cr.handleMessage(context.Background(), msg)

	assert.False(t, acked, "must not ack when publish failed mid-flight")
	assert.True(t, nacked, "must nack so another pod re-publishes the invalidation")
}

func TestCacheRefresherWorkerIndexStability(t *testing.T) {
	t.Parallel()

	// Same env hashes to the same bucket every call.
	idx1 := workerIndex("env-abc", 16)
	idx2 := workerIndex("env-abc", 16)
	assert.Equal(t, idx1, idx2)
	assert.GreaterOrEqual(t, idx1, 0)
	assert.Less(t, idx1, 16)

	// Empty env is mapped, deterministically, to bucket 0.
	assert.Equal(t, 0, workerIndex("", 16))

	// n<=0 is also defensively handled.
	assert.Equal(t, 0, workerIndex("env-abc", 0))
}

func TestIsRepeatable(t *testing.T) {
	t.Parallel()

	patterns := []struct {
		desc     string
		err      error
		expected bool
	}{
		{
			desc:     "nil error",
			err:      nil,
			expected: false,
		},
		{
			desc:     "context.Canceled is repeatable (shutdown mid-refresh; let another pod retry)",
			err:      context.Canceled,
			expected: true,
		},
		{
			desc:     "context.DeadlineExceeded is repeatable",
			err:      context.DeadlineExceeded,
			expected: true,
		},
		{
			desc:     "cache.ErrNotFound is not repeatable",
			err:      cache.ErrNotFound,
			expected: false,
		},
		{
			desc:     "cache.ErrInvalidType is not repeatable",
			err:      cache.ErrInvalidType,
			expected: false,
		},
		{
			desc:     "net.Error with timeout is repeatable",
			err:      &testNetError{timeout: true, msg: "i/o timeout"},
			expected: true,
		},
		{
			desc:     "net.Error without timeout falls through to string check",
			err:      &testNetError{timeout: false, msg: "some net error"},
			expected: false,
		},
		{
			desc:     "net.Error without timeout but with connection reset message is repeatable",
			err:      &testNetError{timeout: false, msg: "read: connection reset by peer"},
			expected: true,
		},
		{
			desc:     "net.Error without timeout but with broken pipe message is repeatable",
			err:      &testNetError{timeout: false, msg: "write: broken pipe"},
			expected: true,
		},
		{
			desc:     "error containing timeout string is repeatable",
			err:      errors.New("redis: command Timeout exceeded"),
			expected: true,
		},
		{
			desc:     "error containing connection reset is repeatable",
			err:      errors.New("read: connection reset by peer"),
			expected: true,
		},
		{
			desc:     "error containing broken pipe is repeatable",
			err:      errors.New("write: broken pipe"),
			expected: true,
		},
		{
			desc:     "error containing connection refused is repeatable",
			err:      errors.New("dial tcp: connection refused"),
			expected: true,
		},
		{
			desc:     "error containing eof is repeatable",
			err:      errors.New("unexpected EOF"),
			expected: true,
		},
		{
			desc:     "wrapped context.DeadlineExceeded is repeatable",
			err:      fmt.Errorf("operation failed: %w", context.DeadlineExceeded),
			expected: true,
		},
		{
			desc:     "wrapped cache.ErrNotFound is not repeatable",
			err:      fmt.Errorf("lookup failed: %w", cache.ErrNotFound),
			expected: false,
		},
		{
			desc:     "Redis refusal from an L2 write or publish is repeatable",
			err:      writeError(errors.New("NOPERM No permissions to access a key")),
			expected: true,
		},
		{
			desc:     "write error wrapping a cache sentinel is repeatable",
			err:      writeError(cache.ErrNotFound),
			expected: true,
		},
		{
			desc:     "unwrapped Redis refusal is not repeatable",
			err:      errors.New("NOPERM No permissions to access a key"),
			expected: false,
		},
		{
			desc:     "generic error is not repeatable",
			err:      errors.New("something unexpected"),
			expected: false,
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			assert.Equal(t, p.expected, isRepeatable(p.err))
		})
	}
}

func TestCacheRefresherHoldoutGroup(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	storage := holdoutmock.NewMockHoldoutStorage(controller)
	holdoutCache := cachev3mock.NewMockHoldoutGroupCache(controller)
	publisher := publishermock.NewMockPublisher(controller)
	refresher := NewCacheRefresher(
		nil, nil, nil, nil, nil, nil, nil, nil, nil,
		storage,
		holdoutCache,
		nil,
		publisher,
		zap.NewNop(),
	).(*cacheRefresher)
	refresher.now = func() time.Time { return refresherFixedNow }
	event := &domaineventproto.Event{
		EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
		EnvironmentId: "env-1",
		EntityId:      "hg",
		Type:          domaineventproto.Event_HOLDOUT_GROUP_STOPPED,
		EntityData:    holdoutEntityData(t, &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1"}),
	}

	t.Run("writes the snapshot then publishes the invalidation", func(t *testing.T) {
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1"}
		storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").
			Return(&domain.HoldoutGroup{HoldoutGroup: group}, nil)
		holdoutCache.EXPECT().
			PutIfNewer(group, "env-1", refresherFixedGeneration).
			Return(true, nil)
		publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		require.NoError(t, refresher.refresh(context.Background(), event))
	})

	t.Run("empty snapshot still publishes", func(t *testing.T) {
		storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").
			Return(nil, v2hs.ErrHoldoutGroupNotFound)
		storage.EXPECT().GetClearedHoldoutUpdatedAt(gomock.Any(), "env-1").
			Return(int64(1700000000), nil)
		holdoutCache.EXPECT().
			PutIfNewer(&featureproto.HoldoutGroup{UpdatedAt: 1700000000}, "env-1", refresherFixedGeneration).
			Return(true, nil)
		publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		require.NoError(t, refresher.refresh(context.Background(), event))
	})

	t.Run("failed read writes the unavailable snapshot at the captured generation and publishes", func(t *testing.T) {
		storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").
			Return(nil, errors.New("db"))
		// The barrier keeps the generation marker so an older in-flight write is
		// rejected, and it is the unavailable snapshot so evaluation IDs issued
		// meanwhile are marked and recovery forces a full evaluation.
		holdoutCache.EXPECT().
			PutIfNewer(evaluation.UnavailableHoldoutSnapshot(), "env-1", refresherFixedGeneration).
			Return(true, nil)
		publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		assert.EqualError(t, refresher.refresh(context.Background(), event), "db")
	})

	t.Run("stale write still publishes", func(t *testing.T) {
		group := &featureproto.HoldoutGroup{Id: "hg"}
		storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").
			Return(&domain.HoldoutGroup{HoldoutGroup: group}, nil)
		holdoutCache.EXPECT().
			PutIfNewer(group, "env-1", refresherFixedGeneration).
			Return(false, nil)
		publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		require.NoError(t, refresher.refresh(context.Background(), event))
	})
}

// A holdout event refreshes only the holdout snapshot. The feature cache is
// not rebuilt and the feature service is not called: flag contents do not
// change when a group starts or stops.
func TestCacheRefresherHoldoutEventDoesNotTouchFeatureCache(t *testing.T) {
	t.Parallel()
	controller := gomock.NewController(t)
	featureClient := featureclientmock.NewMockClient(controller)
	storage := holdoutmock.NewMockHoldoutStorage(controller)
	featuresCache := cachev3mock.NewMockFeaturesCache(controller)
	holdoutCache := cachev3mock.NewMockHoldoutGroupCache(controller)
	publisher := publishermock.NewMockPublisher(controller)
	refresher := NewCacheRefresher(
		featureClient, nil, nil, nil,
		featuresCache, nil, nil, nil, nil,
		storage, holdoutCache, nil,
		publisher,
		zap.NewNop(),
	).(*cacheRefresher)
	refresher.now = func() time.Time { return refresherFixedNow }

	group := &featureproto.HoldoutGroup{
		Id:       "hg",
		Features: []*featureproto.HoldoutGroupFeature{{FeatureId: "targeted"}},
	}
	storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").
		Return(&domain.HoldoutGroup{HoldoutGroup: group}, nil)
	holdoutCache.EXPECT().
		PutIfNewer(group, "env-1", refresherFixedGeneration).
		Return(true, nil)
	// No ListFeatures and no features PutIfNewer expectations: gomock fails
	// the test if either is called.
	publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
	require.NoError(t, refresher.refresh(context.Background(), &domaineventproto.Event{
		EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
		EnvironmentId: "env-1",
		EntityId:      "hg",
		Type:          domaineventproto.Event_HOLDOUT_GROUP_STARTED,
		EntityData:    holdoutEntityData(t, group),
	}))
}

// A dismissal in the coverage report of a group, and its undo, change nothing
// a cache holds. The refresher reads no storage, writes no cache, calls no
// service and publishes no invalidation for them. The entity data does not
// matter: the event of an undo has none, which the experiments check alone
// would read as a group with internal experiments.
func TestCacheRefresherHoldoutCoverageEventTouchesNothing(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc  string
		event *domaineventproto.Event
	}{
		{
			desc: "dismissed",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				EnvironmentId: "env-1",
				EntityId:      "hg",
				Type:          domaineventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED,
				EntityData:    `{"holdout_group_id": "hg", "feature_id": "flag", "note": "not user facing"}`,
			},
		},
		{
			desc: "restored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				EnvironmentId: "env-1",
				EntityId:      "hg",
				Type:          domaineventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED,
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			// The mocks have no expectations: gomock fails the test when the
			// holdout storage, a cache, the experiment service or the
			// publisher is reached.
			h := newHoldoutExperimentsRefresher(t)
			require.NoError(t, h.refresher.refresh(context.Background(), p.event))
		})
	}
}

// holdoutEntityData encodes a group the way domainevent.NewEvent encodes the
// entity of a HOLDOUT_GROUP event.
func holdoutEntityData(t *testing.T, group *featureproto.HoldoutGroup) string {
	t.Helper()
	data, err := json.MarshalIndent(group, "", "  ")
	require.NoError(t, err)
	return string(data)
}

// The check reads the entity data that the holdout service puts on its
// events, so it is tested against events built by domainevent.NewEvent.
func TestHoldoutGroupHasExperiments(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc     string
		group    *featureproto.HoldoutGroup
		expected bool
	}{
		{
			desc:     "no goals",
			group:    &featureproto.HoldoutGroup{Id: "hg", Status: featureproto.HoldoutGroup_RUNNING},
			expected: false,
		},
		{
			desc:     "goals on a group that has not started",
			group:    &featureproto.HoldoutGroup{Id: "hg", GoalIds: []string{"goal"}},
			expected: false,
		},
		{
			desc:     "experiment of the whole period",
			group:    &featureproto.HoldoutGroup{Id: "hg", GoalIds: []string{"goal"}, ExperimentId: "e1"},
			expected: true,
		},
		{
			desc:     "experiment of the analysis period only",
			group:    &featureproto.HoldoutGroup{Id: "hg", GoalIds: []string{"goal"}, AnalysisExperimentId: "e2"},
			expected: true,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			event, err := domaineventdomain.NewEvent(
				&domaineventproto.Editor{Email: "admin@example.com"},
				domaineventproto.Event_HOLDOUT_GROUP,
				p.group.Id,
				domaineventproto.Event_HOLDOUT_GROUP_UPDATED,
				&domaineventproto.HoldoutGroupUpdatedEvent{Id: p.group.Id},
				"env-1",
				p.group,
				p.group,
			)
			require.NoError(t, err)
			assert.Equal(t, p.expected, holdoutGroupHasExperiments(event))
		})
	}

	t.Run("entity data that cannot be read counts as having one", func(t *testing.T) {
		t.Parallel()
		assert.True(t, holdoutGroupHasExperiments(&domaineventproto.Event{}))
		assert.True(t, holdoutGroupHasExperiments(&domaineventproto.Event{EntityData: "not json"}))
	})
}

type holdoutExperimentsRefresher struct {
	refresher        *cacheRefresher
	storage          *holdoutmock.MockHoldoutStorage
	holdoutCache     *cachev3mock.MockHoldoutGroupCache
	experimentClient *experimentclientmock.MockClient
	experimentsCache *cachev3mock.MockExperimentsCache
	publisher        *publishermock.MockPublisher
	// measuredGroupsCache has no default expectation: a test that does not
	// call expectMeasuredGroups fails when the cache or ListMeasuredGroups
	// is reached.
	measuredGroupsCache *cachev3mock.MockHoldoutMeasuredGroupsCache
}

func newHoldoutExperimentsRefresher(t *testing.T) *holdoutExperimentsRefresher {
	t.Helper()
	controller := gomock.NewController(t)
	h := &holdoutExperimentsRefresher{
		storage:          holdoutmock.NewMockHoldoutStorage(controller),
		holdoutCache:     cachev3mock.NewMockHoldoutGroupCache(controller),
		experimentClient: newExperimentClientMock(controller),
		experimentsCache: cachev3mock.NewMockExperimentsCache(controller),
		publisher:        publishermock.NewMockPublisher(controller),

		measuredGroupsCache: cachev3mock.NewMockHoldoutMeasuredGroupsCache(controller),
	}
	h.refresher = NewCacheRefresher(
		nil, h.experimentClient, nil, nil,
		nil, nil, nil, h.experimentsCache, nil,
		h.storage, h.holdoutCache, h.measuredGroupsCache,
		h.publisher,
		zap.NewNop(),
	).(*cacheRefresher)
	h.refresher.now = func() time.Time { return refresherFixedNow }
	return h
}

// expectHoldoutSnapshot expects the serving snapshot of the group to be read
// and cached, and returns the cache write.
func (h *holdoutExperimentsRefresher) expectHoldoutSnapshot(group *featureproto.HoldoutGroup) *gomock.Call {
	h.storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").
		Return(&domain.HoldoutGroup{HoldoutGroup: group}, nil)
	return h.holdoutCache.EXPECT().
		PutIfNewer(group, "env-1", refresherFixedGeneration).
		Return(true, nil)
}

// expectMeasuredGroups expects the measured groups to be read for the window
// that ends at the refresher's clock and cached, and returns the cache write.
func (h *holdoutExperimentsRefresher) expectMeasuredGroups(groups ...*featureproto.HoldoutGroup) *gomock.Call {
	stored := make([]*domain.HoldoutGroup, 0, len(groups))
	cached := &featureproto.HoldoutGroups{HoldoutGroups: make([]*featureproto.HoldoutGroup, 0, len(groups))}
	for _, group := range groups {
		stored = append(stored, &domain.HoldoutGroup{HoldoutGroup: group})
		cached.HoldoutGroups = append(cached.HoldoutGroups, group)
	}
	h.storage.EXPECT().
		ListMeasuredGroups(
			gomock.Any(),
			"env-1",
			refresherFixedNow.Add(-experimentdomain.StoppedExperimentEventWindow).Unix(),
		).
		Return(stored, nil)
	return h.measuredGroupsCache.EXPECT().
		PutIfNewer(cached, "env-1", refresherFixedGeneration).
		Return(true, nil)
}

func holdoutGroupEvent(t *testing.T, group *featureproto.HoldoutGroup) *domaineventproto.Event {
	t.Helper()
	return &domaineventproto.Event{
		EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
		EnvironmentId: "env-1",
		EntityId:      group.Id,
		Type:          domaineventproto.Event_HOLDOUT_GROUP_STARTED,
		EntityData:    holdoutEntityData(t, group),
	}
}

// The holdout service writes the internal experiments of a group and
// publishes no EXPERIMENT event, so a HOLDOUT_GROUP event of a group that has
// an internal experiment refreshes the experiments cache before the
// invalidation is published.
func TestCacheRefresherHoldoutEventRefreshesExperiments(t *testing.T) {
	t.Parallel()
	internal := &experimentproto.Experiment{
		Id:        "internal",
		Kind:      experimentproto.Experiment_HOLDOUT,
		FeatureId: "hg",
		Status:    experimentproto.Experiment_RUNNING,
	}
	groups := map[string]*featureproto.HoldoutGroup{
		"a group with the experiment of the whole period": {
			Id: "hg", EnvironmentId: "env-1", GoalIds: []string{"goal"}, ExperimentId: "internal",
		},
		"a group with only the experiment of the analysis period": {
			Id: "hg", EnvironmentId: "env-1", GoalIds: []string{"goal"}, AnalysisExperimentId: "internal",
		},
	}
	for name, group := range groups {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHoldoutExperimentsRefresher(t)
			holdoutPut := h.expectHoldoutSnapshot(group)
			// The measured groups are cached before the experiments, so a
			// reader of the internal experiment finds its group.
			measuredPut := h.expectMeasuredGroups(group).After(holdoutPut)
			list := h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).DoAndReturn(
				func(
					_ context.Context,
					req *experimentproto.ListExperimentsRequest,
					_ ...grpc.CallOption,
				) (*experimentproto.ListExperimentsResponse, error) {
					assert.Equal(t, "env-1", req.EnvironmentId)
					assert.Equal(t, []experimentproto.Experiment_Status{
						experimentproto.Experiment_RUNNING,
						experimentproto.Experiment_STOPPED,
					}, req.Statuses)
					assert.False(t, req.Archived.Value)
					// No kind filter: the internal experiments are part of the cache.
					assert.Empty(t, req.Kinds)
					return &experimentproto.ListExperimentsResponse{
						Experiments: []*experimentproto.Experiment{internal},
					}, nil
				},
			).After(measuredPut)
			experimentsPut := h.experimentsCache.EXPECT().PutIfNewer(
				&experimentproto.Experiments{Experiments: []*experimentproto.Experiment{internal}},
				"env-1",
				refresherFixedGeneration,
			).Return(true, nil).After(list)
			h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).After(experimentsPut)
			require.NoError(t, h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group)))
		})
	}

	t.Run("unreadable entity data refreshes the experiments", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1"}
		h.expectHoldoutSnapshot(group)
		h.expectMeasuredGroups()
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(&experimentproto.ListExperimentsResponse{}, nil)
		h.experimentsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).Return(true, nil)
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		event := holdoutGroupEvent(t, group)
		event.EntityData = ""
		require.NoError(t, h.refresher.refresh(context.Background(), event))
	})

	t.Run("a failed experiments read still publishes the invalidation", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.expectHoldoutSnapshot(group)
		h.expectMeasuredGroups(group)
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(nil, context.DeadlineExceeded)
		// The experiments cache is not written.
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		err := h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group))
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.True(t, isRepeatable(err))
	})

	t.Run("a refused experiments cache write is repeatable and still publishes", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.expectHoldoutSnapshot(group)
		h.expectMeasuredGroups(group)
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(&experimentproto.ListExperimentsResponse{}, nil)
		h.experimentsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
			Return(false, errors.New("OOM command not allowed"))
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		err := h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group))
		require.Error(t, err)
		assert.True(t, isRepeatable(err))
	})

	// The measured groups and the experiments are read apart from the
	// serving snapshot, and their readers need the change too.
	t.Run("a failed read of the serving snapshot still refreshes the measured groups and the experiments", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").Return(nil, errors.New("db"))
		barrierPut := h.holdoutCache.EXPECT().
			PutIfNewer(evaluation.UnavailableHoldoutSnapshot(), "env-1", refresherFixedGeneration).
			Return(true, nil)
		measuredPut := h.expectMeasuredGroups(group).After(barrierPut)
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(&experimentproto.ListExperimentsResponse{}, nil).After(measuredPut)
		experimentsPut := h.experimentsCache.EXPECT().
			PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).Return(true, nil)
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).After(experimentsPut)
		assert.EqualError(t, h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group)), "db")
	})

	t.Run("a failed read of the serving snapshot and of the measured groups replaces both", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.storage.EXPECT().GetLiveServingGroup(gomock.Any(), "env-1").Return(nil, errors.New("db"))
		h.holdoutCache.EXPECT().
			PutIfNewer(evaluation.UnavailableHoldoutSnapshot(), "env-1", refresherFixedGeneration).
			Return(true, nil)
		h.storage.EXPECT().ListMeasuredGroups(gomock.Any(), "env-1", gomock.Any()).
			Return(nil, context.DeadlineExceeded)
		h.measuredGroupsCache.EXPECT().PutIfNewer(
			gomock.Cond(func(groups *featureproto.HoldoutGroups) bool {
				return groups != nil && len(groups.HoldoutGroups) == 0
			}),
			"env-1",
			refresherFixedGeneration,
		).Return(true, nil)
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(&experimentproto.ListExperimentsResponse{}, nil)
		h.experimentsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).Return(true, nil)
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		err := h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group))
		// The serving error alone would drop the event. The measurement
		// error can be retried, so the event is redelivered.
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.True(t, isRepeatable(err))
	})

	t.Run("a failed read of the measured groups still refreshes the experiments and publishes", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.expectHoldoutSnapshot(group)
		h.storage.EXPECT().ListMeasuredGroups(gomock.Any(), "env-1", gomock.Any()).
			Return(nil, context.DeadlineExceeded)
		// The list that could not be read is replaced by an empty one at the
		// generation of this refresh, so the list cached before the change
		// is not read as the current one.
		h.measuredGroupsCache.EXPECT().PutIfNewer(
			gomock.Cond(func(groups *featureproto.HoldoutGroups) bool {
				return groups != nil && len(groups.HoldoutGroups) == 0
			}),
			"env-1",
			refresherFixedGeneration,
		).Return(true, nil)
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(&experimentproto.ListExperimentsResponse{}, nil)
		h.experimentsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).Return(true, nil)
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		err := h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group))
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.True(t, isRepeatable(err))
	})

	t.Run("a dropped measured groups error does not hide a repeatable experiments error", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.expectHoldoutSnapshot(group)
		h.storage.EXPECT().ListMeasuredGroups(gomock.Any(), "env-1", gomock.Any()).
			Return(nil, errors.New("db"))
		h.measuredGroupsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
			Return(true, nil)
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(nil, context.DeadlineExceeded)
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		err := h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group))
		// The measured groups error alone would drop the event, and the
		// experiments cache would keep the state from before the change.
		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.True(t, isRepeatable(err))
	})

	t.Run("a failed read whose empty list cannot be written is repeatable and still publishes", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.expectHoldoutSnapshot(group)
		// Not repeatable by itself: the failed cache write makes it so.
		h.storage.EXPECT().ListMeasuredGroups(gomock.Any(), "env-1", gomock.Any()).
			Return(nil, errors.New("bad row"))
		h.measuredGroupsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
			Return(false, errors.New("OOM command not allowed"))
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(&experimentproto.ListExperimentsResponse{}, nil)
		h.experimentsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).Return(true, nil)
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		err := h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group))
		require.Error(t, err)
		assert.True(t, isRepeatable(err))
	})

	t.Run("a refused measured groups cache write is repeatable and still publishes", func(t *testing.T) {
		t.Parallel()
		h := newHoldoutExperimentsRefresher(t)
		group := &featureproto.HoldoutGroup{Id: "hg", EnvironmentId: "env-1", ExperimentId: "internal"}
		h.expectHoldoutSnapshot(group)
		h.storage.EXPECT().ListMeasuredGroups(gomock.Any(), "env-1", gomock.Any()).
			Return([]*domain.HoldoutGroup{{HoldoutGroup: group}}, nil)
		h.measuredGroupsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).
			Return(false, errors.New("OOM command not allowed"))
		h.experimentClient.EXPECT().ListExperiments(gomock.Any(), gomock.Any()).
			Return(&experimentproto.ListExperimentsResponse{}, nil)
		h.experimentsCache.EXPECT().PutIfNewer(gomock.Any(), "env-1", refresherFixedGeneration).Return(true, nil)
		h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil)
		err := h.refresher.refresh(context.Background(), holdoutGroupEvent(t, group))
		require.Error(t, err)
		assert.True(t, isRepeatable(err))
	})
}

// A group without goals has no internal experiment, and its events must not
// reach the experiments cache or the measured groups cache: the experiment
// client, the experiments cache, ListMeasuredGroups and the measured groups
// cache have no expectation, so a call to any of them fails the test.
func TestCacheRefresherHoldoutEventWithoutExperimentsLeavesExperimentsCache(t *testing.T) {
	t.Parallel()
	types := []domaineventproto.Event_Type{
		domaineventproto.Event_HOLDOUT_GROUP_CREATED,
		domaineventproto.Event_HOLDOUT_GROUP_UPDATED,
		domaineventproto.Event_HOLDOUT_GROUP_FEATURE_ADDED,
		domaineventproto.Event_HOLDOUT_GROUP_FEATURE_REMOVED,
		domaineventproto.Event_HOLDOUT_GROUP_STARTED,
		domaineventproto.Event_HOLDOUT_GROUP_ANALYSIS_STARTED,
		domaineventproto.Event_HOLDOUT_GROUP_STOPPED,
		domaineventproto.Event_HOLDOUT_GROUP_ARCHIVED,
		domaineventproto.Event_HOLDOUT_GROUP_DELETED,
	}
	for _, eventType := range types {
		t.Run(eventType.String(), func(t *testing.T) {
			t.Parallel()
			h := newHoldoutExperimentsRefresher(t)
			group := &featureproto.HoldoutGroup{
				Id:            "hg",
				EnvironmentId: "env-1",
				Status:        featureproto.HoldoutGroup_RUNNING,
				GoalIds:       []string{},
				Features:      []*featureproto.HoldoutGroupFeature{{FeatureId: "targeted"}},
			}
			holdoutPut := h.expectHoldoutSnapshot(group)
			h.publisher.EXPECT().Publish(gomock.Any(), gomock.Any()).Return(nil).After(holdoutPut)
			event := holdoutGroupEvent(t, group)
			event.Type = eventType
			require.NoError(t, h.refresher.refresh(context.Background(), event))
		})
	}
}

func TestHoldoutRefreshError(t *testing.T) {
	t.Parallel()
	dropped := errors.New("db")
	otherDropped := errors.New("other")
	repeatable := context.DeadlineExceeded
	otherRepeatable := writeError(errors.New("OOM"))
	patterns := []struct {
		desc           string
		serving        error
		measuredGroups error
		experiments    error
		expected       error
	}{
		{desc: "no error"},
		{desc: "only the serving error", serving: dropped, expected: dropped},
		{desc: "only the measured groups error", measuredGroups: dropped, expected: dropped},
		{desc: "only the experiments error", experiments: dropped, expected: dropped},
		{
			desc:           "the first repeatable error comes first",
			serving:        repeatable,
			measuredGroups: otherRepeatable,
			experiments:    otherRepeatable,
			expected:       repeatable,
		},
		{
			desc:           "a repeatable serving error is kept over errors that are not",
			serving:        repeatable,
			measuredGroups: dropped,
			experiments:    otherDropped,
			expected:       repeatable,
		},
		{
			desc:           "a repeatable measured groups error replaces a serving error that is not",
			serving:        dropped,
			measuredGroups: repeatable,
			expected:       repeatable,
		},
		{
			desc:        "a repeatable experiments error replaces a serving error that is not",
			serving:     dropped,
			experiments: repeatable,
			expected:    repeatable,
		},
		{
			desc:           "a repeatable experiments error replaces a measured groups error that is not",
			measuredGroups: dropped,
			experiments:    repeatable,
			expected:       repeatable,
		},
		{
			desc:           "a repeatable experiments error replaces two errors that are not",
			serving:        dropped,
			measuredGroups: otherDropped,
			experiments:    repeatable,
			expected:       repeatable,
		},
		{
			desc:           "none is repeatable",
			serving:        dropped,
			measuredGroups: otherDropped,
			experiments:    otherDropped,
			expected:       dropped,
		},
		{
			desc:           "none of the measurement errors is repeatable",
			measuredGroups: otherDropped,
			experiments:    dropped,
			expected:       otherDropped,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, p.expected, holdoutRefreshError(p.serving, p.measuredGroups, p.experiments))
		})
	}
}

// newExperimentClientMock is an experiment client whose experiments have no
// iterations unless a test expects otherwise.
func newExperimentClientMock(ctrl *gomock.Controller) *experimentclientmock.MockClient {
	c := experimentclientmock.NewMockClient(ctrl)
	c.EXPECT().ListExperimentIterations(gomock.Any(), gomock.Any()).Return(
		&experimentproto.ListExperimentIterationsResponse{}, nil,
	).AnyTimes()
	return c
}
