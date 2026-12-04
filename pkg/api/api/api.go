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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/singleflight"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/wrapperspb"

	evaluation "github.com/bucketeer-io/bucketeer/v2/evaluation/go"
	accountclient "github.com/bucketeer-io/bucketeer/v2/pkg/account/client"
	accstorage "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/stream"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	featuredomain "github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	pushclient "github.com/bucketeer-io/bucketeer/v2/pkg/push/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rest"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/client"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	userproto "github.com/bucketeer-io/bucketeer/v2/proto/user"
)

type gatewayService struct {
	featureClient               featureclient.Client
	accountClient               accountclient.Client
	accountStorage              accstorage.AccountStorage
	pushClient                  pushclient.Client
	goalPublisher               publisher.Publisher
	evaluationPublisher         publisher.Publisher
	metricsPublisher            publisher.Publisher
	segmentUsersCache           cachev3.SegmentUsersCache
	segmentUsersRedisCache      cachev3.SegmentUsersCache
	featuresCache               cachev3.FeaturesCache
	featuresRedisCache          cachev3.FeaturesCache
	holdoutGroupCache           cachev3.HoldoutGroupCache
	holdoutGroupRedisCache      cachev3.HoldoutGroupCache
	environmentAPIKeyCache      cachev3.EnvironmentAPIKeyCache
	environmentAPIKeyRedisCache cachev3.EnvironmentAPIKeyCache
	flightgroup                 singleflight.Group
	streamDispatcher            *stream.Dispatcher
	streamEvalHandler           *stream.EvaluationsHandler
	opts                        *options
	logger                      *zap.Logger
}

func NewGatewayService(
	featureClient featureclient.Client,
	accountClient accountclient.Client,
	pushClient pushclient.Client,
	gp publisher.Publisher,
	ep publisher.Publisher,
	mp publisher.Publisher,
	accountStorage accstorage.AccountStorage,
	redisV3Cache cache.MultiGetCache,
	dispatcher *stream.Dispatcher,
	sseHeartbeatInterval time.Duration,
	opts ...Option,
) *gatewayService {
	options := defaultOptions
	for _, opt := range opts {
		opt(&options)
	}
	if options.metrics != nil {
		registerMetrics(options.metrics)
	}
	inMemoryCache := options.inMemoryCache
	if inMemoryCache == nil {
		inMemoryCache = cachev3.NewInMemoryCache(
			cachev3.WithEvictionInterval(options.apiKeyMemoryCacheEvictionInterval),
		)
	}
	s := &gatewayService{
		featureClient:               featureClient,
		accountClient:               accountClient,
		accountStorage:              accountStorage,
		pushClient:                  pushClient,
		goalPublisher:               gp,
		evaluationPublisher:         ep,
		metricsPublisher:            mp,
		featuresCache:               cachev3.NewFeaturesCache(inMemoryCache, options.featuresMemoryCacheTTL),
		featuresRedisCache:          cachev3.NewFeaturesCache(redisV3Cache, 0),
		holdoutGroupCache:           cachev3.NewHoldoutGroupCache(inMemoryCache, options.featuresMemoryCacheTTL),
		holdoutGroupRedisCache:      cachev3.NewHoldoutGroupCache(redisV3Cache, 0),
		segmentUsersCache:           cachev3.NewSegmentUsersCache(inMemoryCache, options.segmentUsersMemoryCacheTTL),
		segmentUsersRedisCache:      cachev3.NewSegmentUsersCache(redisV3Cache, 0),
		environmentAPIKeyCache:      cachev3.NewEnvironmentAPIKeyCache(inMemoryCache, options.apiKeyMemoryCacheTTL),
		environmentAPIKeyRedisCache: cachev3.NewEnvironmentAPIKeyCache(redisV3Cache, 0),
		streamDispatcher:            dispatcher,
		opts:                        &options,
		logger:                      options.logger.Named("api"),
	}
	s.streamEvalHandler = stream.NewEvaluationsHandler(
		dispatcher,
		sseHeartbeatInterval,
		s.evaluateFeaturesForStream,
		s.checkRequest,
		requestTotal,
		options.logger,
	)
	return s
}

const (
	Version              = "/v1"
	Service              = "/gateway"
	pingAPI              = "/ping"
	evaluationsAPI       = "/evaluations"
	evaluationAPI        = "/evaluation"
	streamEvaluationsAPI = "/stream_evaluations"
	eventAPI             = "/events"
	authorizationKey     = "authorization"
)

var (
	errContextCanceled    = rest.NewErrStatus(http.StatusBadRequest, "gateway: context canceled")
	errMissingAPIKey      = rest.NewErrStatus(http.StatusUnauthorized, "gateway: missing APIKey")
	errInvalidAPIKey      = rest.NewErrStatus(http.StatusUnauthorized, "gateway: invalid APIKey")
	errInternal           = rest.NewErrStatus(http.StatusInternalServerError, "gateway: internal")
	errInvalidHttpMethod  = rest.NewErrStatus(http.StatusMethodNotAllowed, "gateway: invalid http method")
	errTagRequired        = rest.NewErrStatus(http.StatusBadRequest, "gateway: tag is required")
	errUserRequired       = rest.NewErrStatus(http.StatusBadRequest, "gateway: user is required")
	errUserIDRequired     = rest.NewErrStatus(http.StatusBadRequest, "gateway: user id is required")
	errBadRole            = rest.NewErrStatus(http.StatusUnauthorized, "gateway: bad role")
	errDisabledAPIKey     = rest.NewErrStatus(http.StatusUnauthorized, "gateway: disabled APIKey")
	errFeatureNotFound    = rest.NewErrStatus(http.StatusNotFound, "gateway: feature not found")
	errFeatureIDRequired  = rest.NewErrStatus(http.StatusBadRequest, "gateway: feature id is required")
	errMissingEventID     = rest.NewErrStatus(http.StatusBadRequest, "gateway: missing event id")
	errMissingEvents      = rest.NewErrStatus(http.StatusBadRequest, "gateway: missing events")
	errBodyRequired       = rest.NewErrStatus(http.StatusBadRequest, "gateway: body is required")
	errEvaluationNotFound = rest.NewErrStatus(http.StatusNotFound, "gateway: evaluation not found")
)

var (
	errInvalidType = errors.New("gateway: invalid message type")
)

func (s *gatewayService) Register(mux *http.ServeMux) {
	s.regist(mux, pingAPI, s.ping)
	s.regist(mux, evaluationsAPI, s.getEvaluations)
	s.regist(mux, evaluationAPI, s.getEvaluation)
	s.regist(mux, eventAPI, s.registerEvents)
	s.regist(mux, streamEvaluationsAPI, s.streamEvalHandler.Handle)
}

func (*gatewayService) regist(mux *http.ServeMux, path string, handler func(http.ResponseWriter, *http.Request)) {
	mux.HandleFunc(fmt.Sprintf("%s%s%s", Version, Service, path), handler)
}

type pingResponse struct {
	Time int64 `json:"time,omitempty"`
}

type getEvaluationsRequest struct {
	Tag               string              `json:"tag,omitempty"`
	User              *userproto.User     `json:"user,omitempty"`
	UserEvaluationsID string              `json:"user_evaluations_id,omitempty"`
	SourceID          eventproto.SourceId `json:"source_id,omitempty"`
}

type getEvaluationsResponse struct {
	Evaluations       *featureproto.UserEvaluations `json:"evaluations,omitempty"`
	UserEvaluationsID string                        `json:"user_evaluations_id,omitempty"`
}

type getEvaluationRequest struct {
	Tag            string              `json:"tag,omitempty"`
	User           *userproto.User     `json:"user,omitempty"`
	FeatureID      string              `json:"feature_id,omitempty"`
	SourceId       eventproto.SourceId `json:"source_id,omitempty"`
	FeatureVersion *int32              `json:"feature_version,omitempty"`
}

type registerEventsRequest struct {
	Events []event `json:"events,omitempty"`
}

type registerEventsResponse struct {
	Errors map[string]*registerEventsResponseError `json:"errors,omitempty"`
}

type registerEventsResponseError struct {
	Retriable bool   `json:"retriable"` // omitempty is not used intentionally
	Message   string `json:"message,omitempty"`
}

type getEvaluationResponse struct {
	Evaluation *featureproto.Evaluation `json:"evaluations,omitempty"`
}

type event struct {
	ID            string          `json:"id,omitempty"`
	Event         json.RawMessage `json:"event,omitempty"`
	EnvironmentId string          `json:"environment_id,omitempty"`
	Type          EventType       `json:"type,omitempty"`
}

type metricsEvent struct {
	Timestamp  int64                  `json:"timestamp,omitempty"`
	Event      json.RawMessage        `json:"event,omitempty"`
	SdkVersion string                 `json:"sdk_version,omitempty"`
	Type       metricsDetailEventType `json:"type,omitempty"`
}

type latencyMetricsEvent struct {
	ApiId    eventproto.ApiId  `json:"api_id,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Duration time.Duration     `json:"duration,omitempty"`
}

type sizeMetricsEvent struct {
	ApiId    eventproto.ApiId  `json:"api_id,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	SizeByte int32             `json:"size_byte,omitempty"`
}

type timeoutErrorMetricsEvent struct {
	ApiId  eventproto.ApiId  `json:"api_id,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

type internalErrorMetricsEvent struct {
	ApiId  eventproto.ApiId  `json:"api_id,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

type networkErrorMetricsEvent struct {
	ApiId  eventproto.ApiId  `json:"api_id,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

type internalSdkErrorMetricsEvent struct {
	ApiId  eventproto.ApiId  `json:"api_id,omitempty"`
	Labels map[string]string `json:"labels,omitempty"`
}

func (s *gatewayService) ping(w http.ResponseWriter, req *http.Request) {
	rest.ReturnSuccessResponse(
		w,
		&pingResponse{
			Time: time.Now().Unix(),
		},
	)
}

func (s *gatewayService) getEvaluations(w http.ResponseWriter, req *http.Request) {
	envAPIKey, reqBody, err := s.checkGetEvaluationsRequest(req)
	if err != nil {
		rest.ReturnFailureResponse(w, err)
		return
	}
	requestTotal.WithLabelValues(
		envAPIKey.Environment.OrganizationId, envAPIKey.ProjectId, envAPIKey.ProjectUrlCode,
		envAPIKey.Environment.Id, envAPIKey.Environment.UrlCode, methodGetEvaluations, reqBody.SourceID.String()).Inc()

	f, err, _ := s.flightgroup.Do(
		envAPIKey.Environment.Id,
		func() (interface{}, error) {
			return s.getFeatures(req.Context(), envAPIKey.Environment.Id)
		},
	)
	if err != nil {
		rest.ReturnFailureResponse(w, err)
		return
	}
	features := s.filterOutArchivedFeatures(f.([]*featureproto.Feature))
	if len(features) == 0 {
		rest.ReturnSuccessResponse(
			w,
			&getEvaluationsResponse{
				Evaluations:       s.emptyUserEvaluations(),
				UserEvaluationsID: "no_evaluations",
			},
		)
		return
	}
	group := s.liveHoldoutGroup(req.Context(), envAPIKey.Environment.Id)
	countHoldoutEvaluation(group, reqBody.SourceID.String())
	ueid := evaluation.UserEvaluationsID(reqBody.User.Id, reqBody.User.Data, features, holdoutGroups(group)...)
	if reqBody.UserEvaluationsID == ueid {
		rest.ReturnSuccessResponse(
			w,
			&getEvaluationsResponse{
				Evaluations:       s.emptyUserEvaluations(),
				UserEvaluationsID: ueid,
			},
		)
		return
	}
	evaluations, err := s.evaluateFeatures(
		req.Context(),
		reqBody.User,
		features,
		envAPIKey.Environment.Id,
		reqBody.Tag,
		group,
	)
	if err != nil {
		s.logger.Error(
			"Failed to evaluate features",
			log.FieldsFromIncomingContext(req.Context()).AddFields(
				zap.Error(err),
				zap.String("environmentID", envAPIKey.Environment.Id),
				zap.String("userId", reqBody.User.Id),
			)...,
		)
		rest.ReturnFailureResponse(w, err)
		return
	}
	rest.ReturnSuccessResponse(
		w,
		&getEvaluationsResponse{
			Evaluations:       evaluations,
			UserEvaluationsID: ueid,
		},
	)
}

func (s *gatewayService) getEvaluation(w http.ResponseWriter, req *http.Request) {
	envAPIKey, reqBody, err := s.checkGetEvaluationRequest(req)
	if err != nil {
		rest.ReturnFailureResponse(w, err)
		return
	}
	requestTotal.WithLabelValues(
		envAPIKey.Environment.OrganizationId, envAPIKey.ProjectId, envAPIKey.ProjectUrlCode,
		envAPIKey.Environment.Id, envAPIKey.Environment.UrlCode, methodGetEvaluation, reqBody.SourceId.String()).Inc()

	f, err, _ := s.flightgroup.Do(
		envAPIKey.Environment.Id,
		func() (interface{}, error) {
			return s.getFeatures(req.Context(), envAPIKey.Environment.Id)
		},
	)
	if err != nil {
		rest.ReturnFailureResponse(w, err)
		return
	}
	fs := s.filterOutArchivedFeatures(f.([]*featureproto.Feature))
	group := s.liveHoldoutGroup(req.Context(), envAPIKey.Environment.Id)
	var features []*featureproto.Feature
	if reqBody.FeatureVersion == nil {
		features, err = s.getTargetFeatures(fs, reqBody.FeatureID)
	} else {
		features, err = getVersionedEvaluationFeatures(
			req.Context(), s.featureClient, fs, envAPIKey.Environment.Id, reqBody.FeatureID, *reqBody.FeatureVersion,
		)
		if err != nil {
			switch status.Code(err) {
			case codes.NotFound:
				err = errFeatureNotFound
			case codes.Canceled, codes.DeadlineExceeded:
				err = errContextCanceled
			default:
				s.logger.Error("Failed to get feature version", log.FieldsFromIncomingContext(req.Context()).AddFields(
					zap.Error(err),
					zap.String("environmentID", envAPIKey.Environment.Id),
					zap.String("featureId", reqBody.FeatureID),
					zap.Int32("featureVersion", *reqBody.FeatureVersion),
				)...)
				err = errInternal
			}
		}
	}
	if err != nil {
		rest.ReturnFailureResponse(w, err)
		return
	}
	evaluations, err := s.evaluateFeatures(
		req.Context(),
		reqBody.User,
		features,
		envAPIKey.Environment.Id,
		reqBody.Tag,
		group,
	)
	if err != nil {
		s.logger.Error(
			"Failed to evaluate features",
			log.FieldsFromIncomingContext(req.Context()).AddFields(
				zap.Error(err),
				zap.String("environmentID", envAPIKey.Environment.Id),
				zap.String("userId", reqBody.User.Id),
				zap.String("featureId", reqBody.FeatureID),
			)...,
		)
		rest.ReturnFailureResponse(w, errInternal)
		return
	}
	eval, err := s.findEvaluation(evaluations.Evaluations, reqBody.FeatureID)
	if err != nil {
		rest.ReturnFailureResponse(w, err)
		return
	}
	rest.ReturnSuccessResponse(
		w,
		&getEvaluationResponse{
			Evaluation: eval,
		},
	)
}

func (s *gatewayService) evaluateFeaturesForStream(
	ctx context.Context,
	user *userproto.User,
	environmentID, tag string,
	prevUEID string,
	evaluatedAt int64,
	checkUserAttributes bool,
	snapshot []*featureproto.Feature,
) (ueid string, evals *featureproto.UserEvaluations, err error) {
	shared := snapshot
	if shared == nil {
		f, e, _ := s.flightgroup.Do(environmentID, func() (interface{}, error) {
			return s.getFeatures(ctx, environmentID)
		})
		if e != nil {
			return "", nil, e
		}
		shared = f.([]*featureproto.Feature)
	}
	if len(shared) == 0 {
		return "", s.emptyUserEvaluations(), nil
	}
	group := s.liveHoldoutGroup(ctx, environmentID)
	grace := int64(0)
	if s.opts != nil {
		grace = int64(s.opts.featureFlagDiffGracePeriod / time.Second)
	}
	// singleflight and dispatched snapshots share the same slice across callers.
	// Copy to avoid data races from in-place sort in UserEvaluationsID.
	features := make([]*featureproto.Feature, len(shared))
	copy(features, shared)

	evaluator := evaluation.NewEvaluator(
		evaluation.WithSecondsForAdjustment(grace),
	)

	// The same process of getting segment users as grpcGatewayService.getSegmentUsersMap()
	mapIDs := make(map[string]struct{})
	for _, feat := range features {
		for _, id := range evaluator.ListSegmentIDs(feat) {
			mapIDs[id] = struct{}{}
		}
	}
	if group != nil {
		for _, id := range evaluation.HoldoutSegmentIDs([]*featureproto.HoldoutGroup{group}) {
			mapIDs[id] = struct{}{}
		}
	}
	segmentUsersMap, segmentsMap, err := s.listSegmentUsers(ctx, user.Id, mapIDs, environmentID)
	if err != nil {
		if !isCallerContextErr(err) {
			s.logger.Error(
				"Failed to list segments",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentID", environmentID),
				)...,
			)
		}
		return "", nil, err
	}

	// The stream request cannot signal a user attribute change, so rule-based
	// flags are re-evaluated on every reconnect initial put.
	evaluations, err := evaluator.EvaluateFeaturesByEvaluatedAt(
		features, user, segmentUsersMap, segmentsMap,
		prevUEID, evaluatedAt, checkUserAttributes, tag, holdoutGroups(group)...,
	)
	if err != nil {
		return "", nil, err
	}
	ueid = evaluation.UserEvaluationsID(user.Id, user.Data, features, holdoutGroups(group)...)
	return ueid, evaluations, nil
}

func getVersionedEvaluationFeatures(
	ctx context.Context,
	client featureclient.Client,
	currentFeatures []*featureproto.Feature,
	environmentID, featureID string,
	version int32,
) ([]*featureproto.Feature, error) {
	resp, err := client.GetFeature(ctx, &featureproto.GetFeatureRequest{
		EnvironmentId:  environmentID,
		Id:             featureID,
		FeatureVersion: wrapperspb.Int32(version),
	})
	var feature *featureproto.Feature
	switch status.Code(err) {
	case codes.OK:
		feature = resp.GetFeature()
	case codes.NotFound:
		// The current flag can be visible before its audit entry is written.
		for _, current := range currentFeatures {
			if current.Id == featureID && current.Version == version {
				feature = current
				break
			}
		}
	default:
		return nil, err
	}
	if feature == nil || feature.Archived || feature.Deleted {
		return nil, ErrFeatureNotFound
	}
	// Resolve dependencies from the current flags.
	return evaluation.NewEvaluator().GetPrerequisiteDownwards([]*featureproto.Feature{feature}, currentFeatures)
}

func (s *gatewayService) getTargetFeatures(fs []*featureproto.Feature, id string) ([]*featureproto.Feature, error) {
	feature, err := s.findFeature(fs, id)
	if err != nil {
		return nil, err
	}
	if len(feature.Prerequisites) > 0 {
		// If we select only the prerequisite feature flags, we have to get them recursively.
		// Thus, we evaluate all features here to avoid complex logic.
		return fs, nil
	}
	return []*featureproto.Feature{feature}, nil
}

func (*gatewayService) findFeature(fs []*featureproto.Feature, id string) (*featureproto.Feature, error) {
	for _, f := range fs {
		if f.Id == id {
			return f, nil
		}
	}
	return nil, errFeatureNotFound
}

func (*gatewayService) findEvaluation(
	evals []*featureproto.Evaluation,
	id string,
) (*featureproto.Evaluation, error) {
	for _, e := range evals {
		if e.FeatureId == id {
			return e, nil
		}
	}
	return nil, errEvaluationNotFound
}

func (s *gatewayService) checkGetEvaluationsRequest(
	req *http.Request,
) (*accountproto.EnvironmentAPIKey, getEvaluationsRequest, error) {
	if req.Method != http.MethodPost {
		return nil, getEvaluationsRequest{}, errInvalidHttpMethod
	}
	var body getEvaluationsRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		s.logger.Error(
			"Failed to decode request body",
			log.FieldsFromIncomingContext(req.Context()).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, getEvaluationsRequest{}, errInternal
	}
	envAPIKey, err := s.checkRequest(req.Context(), req)
	if err != nil {
		s.logger.Error("Failed to check GetEvaluations request",
			zap.Error(err),
			zap.String("tag", body.Tag),
			zap.String("userId", body.User.GetId()),
			zap.Any("sourceId", body.SourceID),
		)
		return nil, getEvaluationsRequest{}, err
	}
	if err := s.validateGetEvaluationsRequest(&body); err != nil {
		s.logger.Error("Failed to validate GetEvaluations request",
			zap.Error(err),
			zap.String("tag", body.Tag),
			zap.String("userId", body.User.GetId()),
			zap.Any("sourceId", body.SourceID),
		)
		return nil, getEvaluationsRequest{}, err
	}
	return envAPIKey, body, nil
}

func (s *gatewayService) checkGetEvaluationRequest(
	req *http.Request,
) (*accountproto.EnvironmentAPIKey, getEvaluationRequest, error) {
	if req.Method != http.MethodPost {
		return nil, getEvaluationRequest{}, errInvalidHttpMethod
	}
	var body getEvaluationRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		s.logger.Error(
			"Failed to decode request body",
			log.FieldsFromIncomingContext(req.Context()).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, getEvaluationRequest{}, errInternal
	}
	envAPIKey, err := s.checkRequest(req.Context(), req)
	if err != nil {
		s.logger.Error("Failed to check GetEvaluation request",
			zap.Error(err),
			zap.String("tag", body.Tag),
			zap.String("userId", body.User.GetId()),
			zap.Any("sourceId", body.SourceId),
			zap.String("featureId", body.FeatureID),
		)
		return nil, getEvaluationRequest{}, err
	}
	if err := s.validateGetEvaluationRequest(&body); err != nil {
		s.logger.Error("Failed to validate GetEvaluation request",
			zap.Error(err),
			zap.String("tag", body.Tag),
			zap.String("userId", body.User.GetId()),
			zap.Any("sourceId", body.SourceId),
			zap.String("featureId", body.FeatureID),
		)
		return nil, getEvaluationRequest{}, err
	}
	return envAPIKey, body, nil
}

func (*gatewayService) validateGetEvaluationsRequest(body *getEvaluationsRequest) error {
	if body.Tag == "" {
		return errTagRequired
	}
	if body.User == nil {
		return errUserRequired
	}
	if body.User.Id == "" {
		return errUserIDRequired
	}
	return nil
}

func (*gatewayService) validateGetEvaluationRequest(body *getEvaluationRequest) error {
	if body.Tag == "" {
		return errTagRequired
	}
	if body.User == nil {
		return errUserRequired
	}
	if body.User.Id == "" {
		return errUserIDRequired
	}
	if body.FeatureID == "" {
		return errFeatureIDRequired
	}
	return nil
}

func (s *gatewayService) checkRequest(
	ctx context.Context,
	req *http.Request,
) (*accountproto.EnvironmentAPIKey, error) {
	if isContextCanceled(ctx) {
		s.logger.Warn(
			"Request was canceled",
			log.FieldsFromIncomingContext(ctx)...,
		)
		return nil, errContextCanceled
	}
	envAPIKey, err := s.findEnvironmentAPIKey(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := s.checkEnvironmentAPIKey(envAPIKey, accountproto.APIKey_SDK_CLIENT); err != nil {
		return nil, err
	}
	return envAPIKey, nil
}

func (*gatewayService) checkEnvironmentAPIKey(
	environmentAPIKey *accountproto.EnvironmentAPIKey,
	role accountproto.APIKey_Role,
) error {
	if environmentAPIKey.ApiKey.Role != role {
		return errBadRole
	}
	if environmentAPIKey.EnvironmentDisabled {
		return errDisabledAPIKey
	}
	if environmentAPIKey.ApiKey.Disabled {
		return errDisabledAPIKey
	}
	return nil
}

func (s *gatewayService) findEnvironmentAPIKey(
	ctx context.Context,
	req *http.Request,
) (*accountproto.EnvironmentAPIKey, error) {
	apikey := req.Header.Get(authorizationKey)
	if apikey == "" {
		return nil, errMissingAPIKey
	}
	// L1: in-memory cache
	envAPIKey, err := getEnvironmentAPIKeyFromCache(
		apikey,
		s.environmentAPIKeyCache,
		callerGatewayService,
		cacheLayerInMemory,
	)
	if err == nil {
		return envAPIKey, nil
	}
	// L2: Redis cache (kept warm by batch cacher)
	envAPIKey, err = getEnvironmentAPIKeyFromCache(
		apikey,
		s.environmentAPIKeyRedisCache,
		callerGatewayService,
		cacheLayerExternal,
	)
	if err == nil {
		putEnvironmentAPIKeyCache(ctx, apikey, envAPIKey, s.environmentAPIKeyCache, s.logger)
		return envAPIKey, nil
	}
	// L3: direct DB query
	s.logger.Warn(
		"API key not found in cache",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
			zap.String("apiKey", obfuscateString(apikey, obfuscateAPIKeyLength)),
		)...,
	)
	k, err, _ := s.flightgroup.Do(
		apikey,
		func() (interface{}, error) {
			// Since the Get and List APIs for the API keys are obfuscated,
			// we need to directly query the database.
			domainEnvAPIKey, err := s.accountStorage.GetEnvironmentAPIKey(ctx, apikey)
			if err != nil {
				if errors.Is(err, accstorage.ErrAPIKeyNotFound) {
					return nil, errInvalidAPIKey
				}
				s.logger.Error(
					"Failed to get environment APIKey from storage",
					log.FieldsFromIncomingContext(ctx).AddFields(zap.Error(err))...,
				)
				return nil, errInternal
			}
			return domainEnvAPIKey.EnvironmentAPIKey, nil
		},
	)
	if err != nil {
		return nil, err
	}
	envAPIKey = k.(*accountproto.EnvironmentAPIKey)
	putEnvironmentAPIKeyCache(ctx, apikey, envAPIKey, s.environmentAPIKeyCache, s.logger)
	return envAPIKey, nil
}

func (s *gatewayService) evaluateFeatures(
	ctx context.Context,
	user *userproto.User,
	features []*featureproto.Feature,
	environmentId, tag string,
	group *featureproto.HoldoutGroup,
) (*featureproto.UserEvaluations, error) {
	evaluator := evaluation.NewEvaluator()
	mapIDs := make(map[string]struct{})
	for _, f := range features {
		for _, id := range evaluator.ListSegmentIDs(f) {
			mapIDs[id] = struct{}{}
		}
	}
	if group != nil {
		for _, id := range evaluation.HoldoutSegmentIDs([]*featureproto.HoldoutGroup{group}) {
			mapIDs[id] = struct{}{}
		}
	}
	mapSegmentUsers, mapSegments, err := s.listSegmentUsers(ctx, user.Id, mapIDs, environmentId)
	if err != nil {
		s.logger.Error(
			"Failed to list segments",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentID", environmentId),
			)...,
		)
		return nil, err
	}
	userEvaluations, err := evaluator.EvaluateFeatures(
		features, user, mapSegmentUsers, mapSegments, tag, holdoutGroups(group)...,
	)
	if err != nil {
		s.logger.Error(
			"Failed to evaluate",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentID", environmentId),
			)...,
		)
		return nil, errInternal
	}
	return userEvaluations, nil
}

func (s *gatewayService) listSegmentUsers(
	ctx context.Context,
	userID string,
	mapSegmentIDs map[string]struct{},
	environmentId string,
) (map[string][]*featureproto.SegmentUser, map[string]*featureproto.Segment, error) {
	if len(mapSegmentIDs) == 0 {
		return nil, nil, nil
	}
	users := make(map[string][]*featureproto.SegmentUser)
	segments := make(map[string]*featureproto.Segment)
	for segmentID := range mapSegmentIDs {
		s, err, _ := s.flightgroup.Do(s.segmentFlightID(environmentId, segmentID), func() (interface{}, error) {
			return s.getSegmentUsers(ctx, segmentID, environmentId)
		})
		if err != nil {
			return nil, nil, err
		}
		segmentUsers := s.(*featureproto.SegmentUsers)
		users[segmentID] = segmentUsers.Users
		segments[segmentID] = &featureproto.Segment{
			Id:        segmentID,
			Rules:     segmentUsers.Rules,
			UpdatedAt: segmentUsers.UpdatedAt,
		}
	}
	return users, segments, nil
}

func (s *gatewayService) segmentFlightID(environmentId, segmentID string) string {
	return fmt.Sprintf("%s:%s", environmentId, segmentID)
}

func (s *gatewayService) getSegmentUsers(
	ctx context.Context,
	segmentID, environmentId string,
) (*featureproto.SegmentUsers, error) {
	// L1: in-memory cache
	segment, err := s.segmentUsersCache.Get(segmentID, environmentId)
	if err == nil {
		restCacheCounter.WithLabelValues(callerGatewayService, typeSegmentUsers, cacheLayerInMemory, codeHit).Inc()
		return segment, nil
	}
	restCacheCounter.WithLabelValues(callerGatewayService, typeSegmentUsers, cacheLayerInMemory, codeMiss).Inc()
	// L2: Redis cache (kept warm by batch cacher)
	segment, err = s.segmentUsersRedisCache.Get(segmentID, environmentId)
	if err == nil {
		restCacheCounter.WithLabelValues(callerGatewayService, typeSegmentUsers, cacheLayerExternal, codeHit).Inc()
		putSegmentUsersCache(ctx, segment, environmentId, s.segmentUsersCache, s.logger)
		return segment, nil
	}
	restCacheCounter.WithLabelValues(callerGatewayService, typeSegmentUsers, cacheLayerExternal, codeMiss).Inc()
	// L3: feature service (DB)
	s.logger.Warn(
		"No cached data for SegmentUsers",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
			zap.String("environmentID", environmentId),
			zap.String("segmentId", segmentID),
		)...,
	)
	req := &featureproto.ListSegmentUsersRequest{
		SegmentId:     segmentID,
		EnvironmentId: environmentId,
	}
	res, err := s.featureClient.ListSegmentUsers(ctx, req, featureclient.WithMaxSegmentUsersResponse())
	if err != nil {
		s.logger.Error(
			"Failed to retrieve segment users from storage",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentID", environmentId),
				zap.String("segmentId", segmentID),
			)...,
		)
		return nil, errInternal
	}
	reqGet := &featureproto.GetSegmentRequest{
		Id:            segmentID,
		EnvironmentId: environmentId,
	}
	respGet, err := s.featureClient.GetSegment(ctx, reqGet)
	if err != nil {
		if status.Code(err) == codes.NotFound {
			// Stale reference: the segment was deleted while a flag still
			// references it. Evaluate with the user list only (no rules),
			// matching the behavior before rules were delivered.
			s.logger.Warn(
				"Segment not found, evaluating without rules",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("environmentID", environmentId),
					zap.String("segmentId", segmentID),
				)...,
			)
			// UpdatedAt is stamped with the current time so the entry passes
			// the GetSegmentUsers diff filter and long-running server SDKs
			// converge to the users-only definition on their next poll,
			// instead of keeping the stale pre-deletion copy (the batch
			// cacher excludes deleted segments and never rewrites it).
			segmentUsers := &featureproto.SegmentUsers{
				SegmentId: segmentID,
				Users:     res.Users,
				UpdatedAt: time.Now().Unix(),
			}
			putSegmentUsersCache(ctx, segmentUsers, environmentId, s.segmentUsersCache, s.logger)
			return segmentUsers, nil
		}
		s.logger.Error(
			"Failed to retrieve segment from storage",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentID", environmentId),
				zap.String("segmentId", segmentID),
			)...,
		)
		return nil, errInternal
	}
	segmentUsers := &featureproto.SegmentUsers{
		SegmentId: segmentID,
		Users:     res.Users,
		Rules:     respGet.Segment.Rules,
		UpdatedAt: respGet.Segment.UpdatedAt,
	}
	putSegmentUsersCache(ctx, segmentUsers, environmentId, s.segmentUsersCache, s.logger)
	return segmentUsers, nil
}

func (s *gatewayService) getFeatures(
	ctx context.Context,
	environmentId string,
) ([]*featureproto.Feature, error) {
	// L1: in-memory cache
	fs, err := s.featuresCache.Get(environmentId)
	if err == nil {
		restCacheCounter.WithLabelValues(callerGatewayService, typeFeatures, cacheLayerInMemory, codeHit).Inc()
		return fs.Features, nil
	}
	restCacheCounter.WithLabelValues(callerGatewayService, typeFeatures, cacheLayerInMemory, codeMiss).Inc()
	// L2: Redis cache (kept warm by batch cacher)
	fs, err = s.featuresRedisCache.Get(environmentId)
	if err == nil {
		restCacheCounter.WithLabelValues(callerGatewayService, typeFeatures, cacheLayerExternal, codeHit).Inc()
		putFeaturesCache(ctx, fs, environmentId, s.featuresCache, s.logger)
		return fs.Features, nil
	}
	restCacheCounter.WithLabelValues(callerGatewayService, typeFeatures, cacheLayerExternal, codeMiss).Inc()
	// L3: feature service (DB)
	s.logger.Warn(
		"No cached data for Features",
		log.FieldsFromIncomingContext(ctx).AddFields(
			zap.Error(err),
			zap.String("environmentID", environmentId),
		)...,
	)
	features, err := s.listFeatures(ctx, environmentId)
	if err != nil {
		s.logger.Error(
			"Failed to retrieve features from storage",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentID", environmentId),
			)...,
		)
		return nil, errInternal
	}
	return features, nil
}

func (s *gatewayService) listFeatures(
	ctx context.Context,
	environmentId string,
) ([]*featureproto.Feature, error) {
	return ListFeatures(ctx, s.featureClient, environmentId)
}

// ListFeatures loads the environment's evaluable features from the feature service.
func ListFeatures(
	ctx context.Context,
	featureClient featureclient.Client,
	environmentId string,
) ([]*featureproto.Feature, error) {
	features := []*featureproto.Feature{}
	cursor := ""
	for {
		resp, err := featureClient.ListFeatures(ctx, &featureproto.ListFeaturesRequest{
			PageSize:      listRequestSize,
			Cursor:        cursor,
			EnvironmentId: environmentId,
		})
		if err != nil {
			return nil, err
		}
		for _, f := range resp.Features {
			ff := featuredomain.Feature{Feature: f}
			if ff.IsDisabledAndOffVariationEmpty() {
				continue
			}
			// To keep the cache size small, we exclude feature flags archived more than thirty days ago.
			if ff.IsArchivedBeforeLastThirtyDays() {
				continue
			}
			features = append(features, f)
		}
		featureSize := len(resp.Features)
		if featureSize == 0 || featureSize < listRequestSize {
			return features, nil
		}
		cursor = resp.Cursor
	}
}

func (s *gatewayService) registerEvents(w http.ResponseWriter, req *http.Request) {
	envAPIKey, reqBody, err := s.checkRegisterEvents(req)
	if err != nil {
		rest.ReturnFailureResponse(w, err)
		return
	}
	requestTotal.WithLabelValues(
		envAPIKey.Environment.OrganizationId, envAPIKey.ProjectId, envAPIKey.ProjectUrlCode,
		envAPIKey.Environment.Id, envAPIKey.Environment.UrlCode, methodRegisterEvents, "").Inc()
	errs := make(map[string]*registerEventsResponseError)
	goalMessages := make([]publisher.Message, 0)
	evaluationMessages := make([]publisher.Message, 0)
	metricsMessages := make([]publisher.Message, 0)
	publish := func(p publisher.Publisher, messages []publisher.Message, typ string) {
		multiErrs := p.PublishMulti(req.Context(), messages)
		var repeatableErrors, nonRepeateableErrors float64
		for id, err := range multiErrs {
			retriable := err != publisher.ErrBadMessage
			if retriable {
				repeatableErrors++
			} else {
				nonRepeateableErrors++
			}
			if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				s.logger.Error(
					"Failed to publish event",
					log.FieldsFromIncomingContext(req.Context()).AddFields(
						zap.Error(err),
						zap.String("environmentID", envAPIKey.Environment.Id),
						zap.String("id", id),
					)...,
				)
			}
			errs[id] = &registerEventsResponseError{
				Retriable: retriable,
				Message:   "Failed to publish event",
			}
		}
		restEventCounter.WithLabelValues(callerGatewayService, typ, codeNonRepeatableError).Add(nonRepeateableErrors)
		restEventCounter.WithLabelValues(callerGatewayService, typ, codeRepeatableError).Add(repeatableErrors)
		restEventCounter.WithLabelValues(callerGatewayService, typ, codeOK).Add(float64(len(messages) - len(multiErrs)))
	}
	for _, event := range reqBody.Events {
		event.EnvironmentId = envAPIKey.Environment.Id
		if event.ID == "" {
			rest.ReturnFailureResponse(w, errMissingEventID)
			return
		}
		switch event.Type {
		case GoalEventType:
			goal, errCode, err := s.getGoalEvent(req.Context(), event)
			if err != nil {
				restEventCounter.WithLabelValues(callerGatewayService, typeMetrics, errCode).Inc()
				errs[event.ID] = &registerEventsResponseError{
					Retriable: false,
					Message:   err.Error(),
				}
				continue
			}
			goalAny, err := anypb.New(goal)
			if err != nil {
				restEventCounter.WithLabelValues(callerGatewayService, typeGoal, codeMarshalAnyFailed).Inc()
				errs[event.ID] = &registerEventsResponseError{
					Retriable: false,
					Message:   err.Error(),
				}
				continue
			}
			goalMessages = append(goalMessages, &eventproto.Event{
				Id:            event.ID,
				Event:         goalAny,
				EnvironmentId: event.EnvironmentId,
			})
		case EvaluationEventType:
			eval, errCode, err := s.getEvaluationEvent(req.Context(), event)
			if err != nil {
				restEventCounter.WithLabelValues(callerGatewayService, typeMetrics, errCode).Inc()
				errs[event.ID] = &registerEventsResponseError{
					Retriable: false,
					Message:   err.Error(),
				}
				continue
			}
			evalAny, err := anypb.New(eval)
			if err != nil {
				restEventCounter.WithLabelValues(callerGatewayService, typeEvaluation, codeMarshalAnyFailed).Inc()
				errs[event.ID] = &registerEventsResponseError{
					Retriable: false,
					Message:   err.Error(),
				}
				continue
			}
			evaluationMessages = append(evaluationMessages, &eventproto.Event{
				Id:            event.ID,
				Event:         evalAny,
				EnvironmentId: event.EnvironmentId,
			})
		case MetricsEventType:
			metrics, errCode, err := s.getMetricsEvent(req.Context(), event)
			if err != nil {
				restEventCounter.WithLabelValues(callerGatewayService, typeMetrics, errCode).Inc()
				errs[event.ID] = &registerEventsResponseError{
					Retriable: false,
					Message:   err.Error(),
				}
				continue
			}
			metricsAny, err := anypb.New(metrics)
			if err != nil {
				restEventCounter.WithLabelValues(callerGatewayService, typeMetrics, codeMarshalAnyFailed).Inc()
				errs[event.ID] = &registerEventsResponseError{
					Retriable: false,
					Message:   err.Error(),
				}
				continue
			}
			metricsMessages = append(metricsMessages, &eventproto.Event{
				Id:            event.ID,
				Event:         metricsAny,
				EnvironmentId: event.EnvironmentId,
			})
		default:
			errs[event.ID] = &registerEventsResponseError{
				Retriable: false,
				Message:   errInvalidType.Error(),
			}
			restEventCounter.WithLabelValues(callerGatewayService, typeUnknown, codeInvalidType).Inc()
			continue
		}
	}
	if p := s.opts.linkedEventPublisher; p != nil {
		failed := p.Publish(req.Context(), envAPIKey.Environment.Id, goalMessages, evaluationMessages)
		for id, err := range failed {
			errs[id] = &registerEventsResponseError{
				Retriable: !errors.Is(err, publisher.ErrBadMessage),
				Message:   "Failed to publish event",
			}
		}
		goalMessages = excludeFailed(goalMessages, failed)
		evaluationMessages = excludeFailed(evaluationMessages, failed)
	}
	publish(s.goalPublisher, goalMessages, typeGoal)
	publish(s.evaluationPublisher, evaluationMessages, typeEvaluation)
	publish(s.metricsPublisher, metricsMessages, typeMetrics)
	if len(errs) > 0 {
		if s.containsInvalidTimestampError(errs) {
			restEventCounter.WithLabelValues(callerGatewayService, typeRegisterEvent, codeInvalidTimestampRequest).Inc()
		}
	} else {
		restEventCounter.WithLabelValues(callerGatewayService, typeRegisterEvent, codeOK).Inc()
	}
	rest.ReturnSuccessResponse(
		w,
		registerEventsResponse{Errors: errs},
	)
}

/* Because we got the following error, `nolint` is added. After solving it, we'll remove it.

pkg/gateway/api/api.go:829:47: cannot use ev
(variable of type *"github.com/bucketeer-io/bucketeer/v2/proto/event/client".GoalEvent)
as protoreflect.ProtoMessage value in argument to protojson.Unmarshal:
missing method ProtoReflect (typecheck)
`if err := protojson.Unmarshal(event.Event, ev); err != nil {`
*/
//nolint:typecheck
func (s *gatewayService) getGoalEvent(ctx context.Context, event event) (*eventproto.GoalEvent, string, error) {
	ev := &eventproto.GoalEvent{}
	if err := protojson.Unmarshal(event.Event, ev); err != nil {
		s.logger.Error(
			"Failed to extract goal event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("id", event.ID),
			)...,
		)
		return nil, codeUnmarshalFailed, errUnmarshalFailed
	}
	errorCode, err := s.validateGoalEvent(ctx, event.ID, ev.Timestamp)
	if err != nil {
		return nil, errorCode, err
	}
	return ev, "", nil
}

/* Because we got the following error, `nolint` is added. After solving it, we'll remove it.

pkg/gateway/api/api.go:829:47: cannot use ev
(variable of type *"github.com/bucketeer-io/bucketeer/v2/proto/event/client".GoalEvent)
as protoreflect.ProtoMessage value in argument to protojson.Unmarshal:
missing method ProtoReflect (typecheck)
`if err := protojson.Unmarshal(event.Event, ev); err != nil {`
*/
//nolint:typecheck
func (s *gatewayService) getEvaluationEvent(
	ctx context.Context,
	event event,
) (*eventproto.EvaluationEvent, string, error) {
	ev := &eventproto.EvaluationEvent{}
	if err := protojson.Unmarshal(event.Event, ev); err != nil {
		s.logger.Error(
			"Failed to extract evaluation event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("id", event.ID),
			)...,
		)
		return nil, codeUnmarshalFailed, errUnmarshalFailed
	}
	errorCode, err := s.validateEvaluationEvent(ctx, event.ID, ev.Timestamp)
	if err != nil {
		return nil, errorCode, err
	}
	return ev, "", nil
}

/* Because we got the following error, `nolint` is added. After solving it, we'll remove it.

pkg/gateway/api/api.go:829:47: cannot use ev
(variable of type *"github.com/bucketeer-io/bucketeer/v2/proto/event/client".GoalEvent)
as protoreflect.ProtoMessage value in argument to protojson.Unmarshal:
missing method ProtoReflect (typecheck)
`if err := protojson.Unmarshal(event.Event, ev); err != nil {`
*/
//nolint:typecheck
func (s *gatewayService) getMetricsEvent(
	ctx context.Context,
	event event,
) (*eventproto.MetricsEvent, string, error) {
	metricsEvt := &metricsEvent{}
	if err := json.Unmarshal(event.Event, metricsEvt); err != nil {
		s.logger.Error(
			"Failed to extract metrics event",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("id", event.ID),
			)...,
		)
		return nil, codeUnmarshalFailed, errUnmarshalFailed
	}
	errorCode, err := s.validateMetricsEvent(ctx, event.ID)
	if err != nil {
		return nil, errorCode, err
	}
	var eventAny *anypb.Any
	switch metricsEvt.Type {
	case latencyMetricsEventType:
		latency := &latencyMetricsEvent{}
		if err := json.Unmarshal(metricsEvt.Event, latency); err != nil {
			s.logger.Error(
				"Failed to extract latencyMetrics event",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("id", event.ID),
				)...,
			)
			return nil, codeUnmarshalFailed, errUnmarshalFailed
		}
		apiID := getApiID(latency.ApiId)
		eventAny, err = anypb.New(&eventproto.LatencyMetricsEvent{
			ApiId:    apiID,
			Labels:   latency.Labels,
			Duration: durationpb.New(latency.Duration),
		})
		if err != nil {
			return nil, codeMarshalAnyFailed, err
		}
	case sizeMetricsEventType:
		size := &sizeMetricsEvent{}
		if err := json.Unmarshal(metricsEvt.Event, size); err != nil {
			s.logger.Error(
				"Failed to extract sizeMetrics event",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("id", event.ID),
				)...,
			)
			return nil, codeUnmarshalFailed, errUnmarshalFailed
		}
		apiID := getApiID(size.ApiId)
		eventAny, err = anypb.New(&eventproto.SizeMetricsEvent{
			ApiId:    apiID,
			Labels:   size.Labels,
			SizeByte: size.SizeByte,
		})
		if err != nil {
			return nil, codeMarshalAnyFailed, err
		}
	case timeoutErrorMetricsEventType:
		timeout := &timeoutErrorMetricsEvent{}
		if err := json.Unmarshal(event.Event, timeout); err != nil {
			s.logger.Error(
				"Failed to extract timeoutErrorMetrics event",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("id", event.ID),
				)...,
			)
			return nil, codeUnmarshalFailed, errUnmarshalFailed
		}
		eventAny, err = anypb.New(&eventproto.TimeoutErrorMetricsEvent{
			ApiId:  timeout.ApiId,
			Labels: timeout.Labels,
		})
		if err != nil {
			return nil, codeMarshalAnyFailed, err
		}
	case internalErrorMetricsEventType:
		internal := &internalErrorMetricsEvent{}
		if err := json.Unmarshal(event.Event, internal); err != nil {
			s.logger.Error(
				"Failed to extract internalErrorMetrics event",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("id", event.ID),
				)...,
			)
			return nil, codeUnmarshalFailed, errUnmarshalFailed
		}
		eventAny, err = anypb.New(&eventproto.InternalErrorMetricsEvent{
			ApiId:  internal.ApiId,
			Labels: internal.Labels,
		})
		if err != nil {
			return nil, codeMarshalAnyFailed, err
		}
	case networkErrorMetricsEventType:
		network := &networkErrorMetricsEvent{}
		if err := json.Unmarshal(event.Event, network); err != nil {
			s.logger.Error(
				"Failed to extract networkErrorMetrics event",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("id", event.ID),
				)...,
			)
			return nil, codeUnmarshalFailed, errUnmarshalFailed
		}
		eventAny, err = anypb.New(&eventproto.NetworkErrorMetricsEvent{
			ApiId:  network.ApiId,
			Labels: network.Labels,
		})
		if err != nil {
			return nil, codeMarshalAnyFailed, err
		}
	case internalSdkErrorMetricsEventType:
		internalSdk := &internalSdkErrorMetricsEvent{}
		if err := json.Unmarshal(event.Event, internalSdk); err != nil {
			s.logger.Error(
				"Failed to extract internalSdkErrorMetrics event",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
					zap.String("id", event.ID),
				)...,
			)
			return nil, codeUnmarshalFailed, errUnmarshalFailed
		}
		eventAny, err = anypb.New(&eventproto.InternalErrorMetricsEvent{
			ApiId:  internalSdk.ApiId,
			Labels: internalSdk.Labels,
		})
		if err != nil {
			return nil, codeMarshalAnyFailed, err
		}
	default:
		return nil, codeInvalidType, errInvalidType
	}

	return &eventproto.MetricsEvent{
		Timestamp:  metricsEvt.Timestamp,
		Event:      eventAny,
		SdkVersion: metricsEvt.SdkVersion,
	}, "", nil
}

// TODO: Remove this assignment after updating current SDK
func getApiID(apiID eventproto.ApiId) eventproto.ApiId {
	if apiID == eventproto.ApiId_UNKNOWN_API {
		return eventproto.ApiId_GET_EVALUATION
	}
	return apiID
}

func (s *gatewayService) checkRegisterEvents(
	req *http.Request,
) (*accountproto.EnvironmentAPIKey, registerEventsRequest, error) {
	if req.Method != http.MethodPost {
		return nil, registerEventsRequest{}, errInvalidHttpMethod
	}
	var body registerEventsRequest
	if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
		if err == io.EOF {
			return nil, registerEventsRequest{}, errBodyRequired
		}
		s.logger.Error(
			"Failed to decode request body",
			log.FieldsFromIncomingContext(req.Context()).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, registerEventsRequest{}, errInternal
	}
	envAPIKey, err := s.checkRequest(req.Context(), req)
	if err != nil {
		s.logger.Error("Failed to check RegisterEvents request",
			zap.Error(err),
			zap.Any("events", body.Events),
		)
		return nil, registerEventsRequest{}, err
	}
	if len(body.Events) == 0 {
		s.logger.Error("Failed to validate RegisterEvents request. Missing events.",
			zap.Error(err),
			zap.Any("events", body.Events),
		)
		return nil, registerEventsRequest{}, errMissingEvents
	}
	return envAPIKey, body, nil
}

func (s *gatewayService) containsInvalidTimestampError(errs map[string]*registerEventsResponseError) bool {
	for _, v := range errs {
		if v.Message == errInvalidTimestamp.Error() {
			return true
		}
	}
	return false
}

func (s *gatewayService) filterOutArchivedFeatures(fs []*featureproto.Feature) []*featureproto.Feature {
	result := make([]*featureproto.Feature, 0)
	for _, f := range fs {
		if f.Archived {
			continue
		}
		result = append(result, f)
	}
	return result
}

func (s *gatewayService) emptyUserEvaluations() *featureproto.UserEvaluations {
	return &featureproto.UserEvaluations{
		Id:                 "no_evaluations",
		Evaluations:        []*featureproto.Evaluation{},
		CreatedAt:          time.Now().Unix(),
		ArchivedFeatureIds: []string{},
		ForceUpdate:        false,
	}
}
