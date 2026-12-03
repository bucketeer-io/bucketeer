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
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	accountclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/account/client/mock"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	subscriptionproto "github.com/bucketeer-io/bucketeer/v2/proto/subscription"
)

const healthCheck = "/grpc.health.v1.Health/Check"

var (
	errDenied   = status.Error(codes.PermissionDenied, "handler: denied")
	errNotFound = status.Error(codes.NotFound, "handler: not found")
)

// userCtx is a context after the auth interceptor verified a user's token.
func userCtx(email string) context.Context {
	return context.WithValue(context.Background(), rpc.AccessTokenKey, &token.AccessToken{Email: email})
}

func canceledCtx(ctx context.Context) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	return ctx
}

// serviceCtx is a context after the auth interceptor verified a service
// token, with the metadata the public API gateway relays when maintainer is
// set.
func serviceCtx(maintainer string) context.Context {
	ctx := context.WithValue(context.Background(), rpc.AccessTokenKey, &token.AccessToken{
		Email:          "service@example.com",
		IsServiceToken: true,
		IsSystemAdmin:  true,
	})
	if maintainer == "" {
		return ctx
	}
	return metadata.NewIncomingContext(ctx, metadata.Pairs(
		APIKeyTokenMDKey, rawAPIKey,
		APIKeyMaintainerMDKey, maintainer,
		APIKeyNameMDKey, "key",
	))
}

type loggedEntry struct {
	level   zapcore.Level
	message string
}

func newTestInterceptor(t *testing.T, mode Mode) (*Interceptor, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zapcore.DebugLevel)
	accounts := &fakeAccounts{accounts: testAccounts()}
	authorizer := New(testRules(guardFunc(func(context.Context, *Access) error { return nil })), accounts)
	var enforced []string
	if mode == Enforce {
		enforced = []string{FeatureService}
	}
	return NewInterceptor(authorizer, enforced, zap.New(core)), logs
}

func entries(logs *observer.ObservedLogs) []loggedEntry {
	var out []loggedEntry
	for _, e := range logs.All() {
		out = append(out, loggedEntry{level: e.Level, message: e.Message})
	}
	return out
}

func TestUnaryInterceptor(t *testing.T) {
	t.Parallel()
	req := &featureproto.GetFeatureRequest{EnvironmentId: "env-1"}
	patterns := []struct {
		desc            string
		mode            Mode
		method          string
		ctx             context.Context
		req             interface{}
		handlerErr      error
		expectedHandled bool
		expectedEditor  *eventproto.Editor
		expectedCode    codes.Code
		expectedLogs    []loggedEntry
	}{
		{
			desc: "shadow: both allow", mode: Shadow, method: getFeature, ctx: userCtx("viewer@example.com"), req: req,
			expectedHandled: true,
		},
		{
			desc: "shadow: would deny", mode: Shadow, method: getFeature, ctx: userCtx("member@example.com"), req: req,
			expectedHandled: true,
			expectedLogs:    []loggedEntry{{level: zapcore.WarnLevel, message: "Would deny"}},
		},
		{
			desc: "shadow: would allow", mode: Shadow, method: getFeature, ctx: userCtx("viewer@example.com"), req: req,
			handlerErr: errDenied, expectedHandled: true, expectedCode: codes.PermissionDenied,
			expectedLogs: []loggedEntry{{level: zapcore.WarnLevel, message: "Would allow"}},
		},
		{
			desc: "shadow: both deny", mode: Shadow, method: getFeature, ctx: userCtx("member@example.com"), req: req,
			handlerErr: errDenied, expectedHandled: true, expectedCode: codes.PermissionDenied,
		},
		{
			desc: "shadow: handler error says nothing", mode: Shadow, method: getFeature,
			ctx: userCtx("member@example.com"), req: req,
			handlerErr: errNotFound, expectedHandled: true, expectedCode: codes.NotFound,
		},
		{
			desc: "shadow: no rule", mode: Shadow, method: "/bucketeer.feature.FeatureService/Unknown",
			ctx: userCtx("viewer@example.com"), req: req, expectedHandled: true,
			expectedLogs: []loggedEntry{{level: zapcore.ErrorLevel, message: "No rule for method"}},
		},
		{
			desc: "shadow: rule failed", mode: Shadow, method: invalidRule, ctx: userCtx("viewer@example.com"), req: req,
			expectedHandled: true,
			expectedLogs:    []loggedEntry{{level: zapcore.ErrorLevel, message: "Rule failed"}},
		},
		{
			desc: "shadow: a request the client left is not logged", mode: Shadow, method: getFeature,
			ctx: canceledCtx(userCtx("member@example.com")), req: req, expectedHandled: true,
		},
		{
			desc: "shadow: public", mode: Shadow, method: ping, ctx: context.Background(), req: req,
			expectedHandled: true,
		},
		{
			desc: "shadow: health check is skipped", mode: Shadow, method: healthCheck, ctx: context.Background(), req: req,
			expectedHandled: true,
		},
		{
			desc: "enforce: allow", mode: Enforce, method: getFeature, ctx: userCtx("viewer@example.com"), req: req,
			expectedHandled: true, expectedEditor: memberEditor("viewer@example.com"),
		},
		{
			desc: "enforce: deny", mode: Enforce, method: getFeature, ctx: userCtx("member@example.com"), req: req,
			expectedCode: codes.PermissionDenied,
		},
		{
			desc: "enforce: no token", mode: Enforce, method: getFeature, ctx: context.Background(), req: req,
			expectedCode: codes.Unauthenticated,
		},
		{
			desc: "enforce: service", mode: Enforce, method: getFeature, ctx: serviceCtx(""), req: req,
			expectedHandled: true, expectedEditor: &eventproto.Editor{Email: "service@example.com", IsAdmin: true},
		},
		{
			desc: "enforce: relayed as the maintainer", mode: Enforce, method: getFeature,
			ctx: serviceCtx("member@example.com"), req: req, expectedCode: codes.PermissionDenied,
		},
		{
			desc: "enforce: not a proto message", mode: Enforce, method: getFeature, ctx: userCtx("viewer@example.com"),
			req: "request", expectedCode: codes.Internal,
		},
		{
			desc: "enforce: health check is skipped", mode: Enforce, method: healthCheck, ctx: context.Background(), req: req,
			expectedHandled: true,
		},
		{
			desc: "enforce: a service not listed stays in shadow", mode: Enforce, method: listNotifications,
			ctx: context.Background(), req: req, expectedHandled: true,
			expectedLogs: []loggedEntry{{level: zapcore.WarnLevel, message: "Would deny"}},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			interceptor, logs := newTestInterceptor(t, p.mode)
			handled := false
			var editor *eventproto.Editor
			handler := func(ctx context.Context, req interface{}) (interface{}, error) {
				handled = true
				editor = EditorFrom(ctx)
				return "response", p.handlerErr
			}
			resp, err := interceptor.Unary()(p.ctx, p.req, &grpc.UnaryServerInfo{FullMethod: p.method}, handler)
			interceptor.pending.Wait()
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expectedHandled, handled)
			if p.expectedHandled {
				assert.Equal(t, "response", resp)
			}
			assert.Equal(t, p.expectedEditor, editor)
			assert.Equal(t, p.expectedLogs, entries(logs))
		})
	}
}

func TestShadowDecisionsCounter(t *testing.T) {
	req := &featureproto.GetFeatureRequest{EnvironmentId: "env-1"}
	patterns := []struct {
		desc       string
		method     string
		ctx        context.Context
		handlerErr error
		outcome    string
	}{
		{desc: "agree on allow", method: getFeature, ctx: userCtx("viewer@example.com"), outcome: outcomeAgree},
		{desc: "agree on deny", method: getFeature, ctx: userCtx("member@example.com"), handlerErr: errDenied, outcome: outcomeAgree},
		{desc: "would deny", method: getFeature, ctx: userCtx("member@example.com"), outcome: outcomeWouldDeny},
		{desc: "would allow", method: getFeature, ctx: userCtx("viewer@example.com"), handlerErr: errDenied, outcome: outcomeWouldAllow},
		{desc: "no rule", method: "/bucketeer.feature.FeatureService/Unknown", ctx: userCtx("viewer@example.com"), outcome: outcomeNoRule},
		{desc: "failed", method: invalidRule, ctx: userCtx("viewer@example.com"), outcome: outcomeFailed},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			interceptor, _ := newTestInterceptor(t, Shadow)
			counter := shadowDecisionsCounter.WithLabelValues(p.method, p.outcome)
			before := testutil.ToFloat64(counter)
			handler := func(context.Context, interface{}) (interface{}, error) { return "response", p.handlerErr }
			_, _ = interceptor.Unary()(p.ctx, req, &grpc.UnaryServerInfo{FullMethod: p.method}, handler)
			interceptor.pending.Wait()
			assert.Equal(t, before+1, testutil.ToFloat64(counter))
		})
	}
}

func TestLookupFailureIsAFailedCheck(t *testing.T) {
	interceptor, logs := newTestInterceptor(t, Shadow)
	counter := shadowDecisionsCounter.WithLabelValues(getFeature, outcomeFailed)
	before := testutil.ToFloat64(counter)
	unavailable := status.Error(codes.Unavailable, "environment service")
	interceptor.recordDecision(Caller{Email: "viewer@example.com"}, getFeature, unavailable, nil)
	assert.Equal(t, before+1, testutil.ToFloat64(counter))
	assert.Equal(t, []loggedEntry{{level: zapcore.ErrorLevel, message: "Rule failed"}}, entries(logs))
}

func TestWouldDenyNamesThePermissionAndScope(t *testing.T) {
	t.Parallel()
	interceptor, logs := newTestInterceptor(t, Shadow)
	handler := func(context.Context, interface{}) (interface{}, error) { return "response", nil }
	req := &featureproto.GetFeatureRequest{EnvironmentId: "env-1"}
	_, err := interceptor.Unary()(userCtx("member@example.com"), req, &grpc.UnaryServerInfo{FullMethod: getFeature}, handler)
	interceptor.pending.Wait()
	require.NoError(t, err)
	require.Len(t, logs.All(), 1)
	fields := logs.All()[0].ContextMap()
	assert.Equal(t, "Would deny", logs.All()[0].Message)
	assert.Equal(t, string(FeatureRead), fields["permission"])
	assert.Equal(t, "environment:env-1", fields["scope"])
}

func TestInterceptorRecoversFromPanic(t *testing.T) {
	t.Parallel()
	req := &accountproto.UpdateAccountV2Request{OrganizationId: "org-1", Email: "editor@example.com"}
	patterns := []struct {
		desc            string
		enforced        []string
		expectedHandled bool
		expectedCode    codes.Code
		expectedLogs    []loggedEntry
	}{
		{
			desc: "shadow: the handler runs and the panic is a log line", expectedHandled: true,
			expectedLogs: []loggedEntry{{level: zapcore.ErrorLevel, message: "Rule panicked"}},
		},
		{
			desc: "enforce: the request fails with Internal", enforced: []string{AccountService},
			expectedCode: codes.Internal,
			expectedLogs: []loggedEntry{{level: zapcore.ErrorLevel, message: "Rule panicked"}},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			guard := guardFunc(func(context.Context, *Access) error { panic("guard") })
			authorizer := New(testRules(guard), &fakeAccounts{accounts: testAccounts()})
			interceptor := NewInterceptor(authorizer, p.enforced, zap.New(core))
			handled := false
			handler := func(ctx context.Context, req interface{}) (interface{}, error) {
				handled = true
				return "response", nil
			}
			_, err := interceptor.Unary()(serviceCtx(""), req, &grpc.UnaryServerInfo{FullMethod: updateAccount}, handler)
			interceptor.pending.Wait()
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expectedHandled, handled)
			assert.Equal(t, p.expectedLogs, entries(logs))
		})
	}
}

func TestShadowSampleRate(t *testing.T) {
	t.Parallel()
	req := &featureproto.GetFeatureRequest{EnvironmentId: "env-1"}
	patterns := []struct {
		desc            string
		rate            float64
		random          float64
		enforced        []string
		expectedChecked bool
		expectedCode    codes.Code
		expectedLogs    []loggedEntry
	}{
		{
			desc: "rate 1 checks every request", rate: 1, random: 0.99,
			expectedChecked: true, expectedLogs: []loggedEntry{{level: zapcore.WarnLevel, message: "Would deny"}},
		},
		{
			desc: "rate above 1 is clamped", rate: 2, random: 0.99,
			expectedChecked: true, expectedLogs: []loggedEntry{{level: zapcore.WarnLevel, message: "Would deny"}},
		},
		{
			desc: "rate 0 skips the shadow check", rate: 0, random: 0,
		},
		{
			desc: "sampled request is checked", rate: 0.5, random: 0.4,
			expectedChecked: true, expectedLogs: []loggedEntry{{level: zapcore.WarnLevel, message: "Would deny"}},
		},
		{
			desc: "request outside the sample is not checked", rate: 0.5, random: 0.6,
		},
		{
			desc: "enforced service ignores the rate", rate: 0, random: 0, enforced: []string{FeatureService},
			expectedChecked: true, expectedCode: codes.PermissionDenied,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			core, logs := observer.New(zapcore.DebugLevel)
			accounts := &fakeAccounts{accounts: testAccounts()}
			authorizer := New(testRules(guardFunc(func(context.Context, *Access) error { return nil })), accounts)
			interceptor := NewInterceptor(authorizer, p.enforced, zap.New(core), WithShadowSampleRate(p.rate))
			interceptor.random = func() float64 { return p.random }
			handler := func(ctx context.Context, req interface{}) (interface{}, error) { return "response", nil }
			ctx := userCtx("member@example.com")
			_, err := interceptor.Unary()(ctx, req, &grpc.UnaryServerInfo{FullMethod: getFeature}, handler)
			interceptor.pending.Wait()
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expectedChecked, accounts.calls > 0)
			assert.Equal(t, p.expectedLogs, entries(logs))
		})
	}
}

// stalledAccounts never answers before the context ends.
type stalledAccounts struct{}

func (stalledAccounts) Account(ctx context.Context, _ string, _ ScopeID) (*accountproto.AccountV2, error) {
	<-ctx.Done()
	return nil, status.Error(codes.DeadlineExceeded, ctx.Err().Error())
}

func (stalledAccounts) SystemAdmin(ctx context.Context, _ string) (*accountproto.AccountV2, error) {
	<-ctx.Done()
	return nil, status.Error(codes.DeadlineExceeded, ctx.Err().Error())
}

// TestShadowCheckTimesOut stalls the account lookup under a request deadline
// shorter than the shadow timeout: the handler runs at once with its deadline
// intact, and the check is recorded as failed when its own timeout ends it.
func TestShadowCheckTimesOut(t *testing.T) {
	t.Parallel()
	core, logs := observer.New(zapcore.DebugLevel)
	authorizer := New(testRules(guardFunc(func(context.Context, *Access) error { return nil })), stalledAccounts{})
	interceptor := NewInterceptor(authorizer, nil, zap.New(core))
	interceptor.shadowTimeout = 500 * time.Millisecond
	counter := shadowDecisionsCounter.WithLabelValues(getFeature, outcomeFailed)
	before := testutil.ToFloat64(counter)
	req := &featureproto.GetFeatureRequest{EnvironmentId: "env-1"}
	var handlerCtxErr error
	handler := func(ctx context.Context, req interface{}) (interface{}, error) {
		handlerCtxErr = ctx.Err()
		return "response", nil
	}
	ctx, cancel := context.WithTimeout(userCtx("viewer@example.com"), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	resp, err := interceptor.Unary()(ctx, req, &grpc.UnaryServerInfo{FullMethod: getFeature}, handler)
	elapsed := time.Since(start)
	interceptor.pending.Wait()

	assert.NoError(t, err)
	assert.Equal(t, "response", resp)
	assert.NoError(t, handlerCtxErr)
	assert.Less(t, elapsed, interceptor.shadowTimeout)
	assert.Equal(t, before+1, testutil.ToFloat64(counter))
	assert.Equal(t, []loggedEntry{{level: zapcore.ErrorLevel, message: "Rule failed"}}, entries(logs))
	assert.Equal(t, errShadowTimeout.Error(), logs.All()[0].ContextMap()["error"])
}

// TestShadowSkipsTheLoaderCalls answers the loader's RPCs the way the
// account server would: through the interceptor again, with the loader's
// outgoing metadata and a token the interceptor takes for a user's.
func TestShadowSkipsTheLoaderCalls(t *testing.T) {
	t.Parallel()
	core, logs := observer.New(zapcore.DebugLevel)
	var interceptor *Interceptor
	var calls atomic.Int32
	relay := func(ctx context.Context, method string, handler grpc.UnaryHandler) (interface{}, error) {
		calls.Add(1)
		md, _ := metadata.FromOutgoingContext(ctx)
		inner := metadata.NewIncomingContext(userCtx("service@example.com"), md)
		return interceptor.Unary()(inner, nil, &grpc.UnaryServerInfo{FullMethod: method}, handler)
	}
	accounts := &fakeAccounts{accounts: testAccounts()}
	client := accountclientmock.NewMockClient(gomock.NewController(t))
	client.EXPECT().GetMyOrganizationsByEmail(gomock.Any(), gomock.Any()).DoAndReturn(
		func(
			ctx context.Context, _ *accountproto.GetMyOrganizationsByEmailRequest, _ ...grpc.CallOption,
		) (*accountproto.GetMyOrganizationsResponse, error) {
			resp, err := relay(ctx, "/bucketeer.account.AccountService/GetMyOrganizationsByEmail",
				func(context.Context, interface{}) (interface{}, error) {
					return &accountproto.GetMyOrganizationsResponse{}, nil
				})
			if err != nil {
				return nil, err
			}
			return resp.(*accountproto.GetMyOrganizationsResponse), nil
		}).AnyTimes()
	client.EXPECT().GetAccountV2ByEnvironmentID(gomock.Any(), gomock.Any()).DoAndReturn(
		func(
			ctx context.Context, req *accountproto.GetAccountV2ByEnvironmentIDRequest, _ ...grpc.CallOption,
		) (*accountproto.GetAccountV2ByEnvironmentIDResponse, error) {
			resp, err := relay(ctx, "/bucketeer.account.AccountService/GetAccountV2ByEnvironmentID",
				func(context.Context, interface{}) (interface{}, error) {
					account, err := accounts.Account(ctx, req.Email, ScopeID{Kind: EnvironmentScope, ID: req.EnvironmentId})
					if err != nil {
						return nil, err
					}
					return &accountproto.GetAccountV2ByEnvironmentIDResponse{Account: account}, nil
				})
			if err != nil {
				return nil, err
			}
			return resp.(*accountproto.GetAccountV2ByEnvironmentIDResponse), nil
		}).AnyTimes()
	authorizer := New(testRules(guardFunc(func(context.Context, *Access) error { return nil })), NewAccountLoader(client))
	interceptor = NewInterceptor(authorizer, nil, zap.New(core))
	// getSubscription: no other test of the interceptor counts this method.
	counter := shadowDecisionsCounter.WithLabelValues(getSubscription, outcomeAgree)
	before := testutil.ToFloat64(counter)
	req := &subscriptionproto.GetSubscriptionRequest{EnvironmentId: "env-1"}
	handler := func(context.Context, interface{}) (interface{}, error) { return "response", nil }

	resp, err := interceptor.Unary()(
		userCtx("viewer@example.com"), req, &grpc.UnaryServerInfo{FullMethod: getSubscription}, handler,
	)
	interceptor.pending.Wait()

	assert.NoError(t, err)
	assert.Equal(t, "response", resp)
	// The system admin lookup and the account of the environment, and nothing started by those.
	assert.Equal(t, int32(2), calls.Load())
	assert.Equal(t, before+1, testutil.ToFloat64(counter))
	assert.Empty(t, entries(logs))
}

// fakeStream hands the handler the given messages and then io.EOF.
type fakeStream struct {
	grpc.ServerStream
	ctx  context.Context
	msgs []proto.Message
}

func (s *fakeStream) Context() context.Context { return s.ctx }

func (s *fakeStream) RecvMsg(m interface{}) error {
	if len(s.msgs) == 0 {
		return io.EOF
	}
	proto.Merge(m.(proto.Message), s.msgs[0])
	s.msgs = s.msgs[1:]
	return nil
}

func TestStreamInterceptor(t *testing.T) {
	t.Parallel()
	req := &featureproto.GetFeatureRequest{EnvironmentId: "env-1"}
	patterns := []struct {
		desc           string
		mode           Mode
		method         string
		ctx            context.Context
		msgs           []proto.Message
		handlerErr     error
		expectedRecv   int
		expectedEditor *eventproto.Editor
		expectedCode   codes.Code
		expectedLogs   []loggedEntry
	}{
		{
			desc: "shadow: both allow", mode: Shadow, method: getFeature, ctx: userCtx("viewer@example.com"),
			msgs: []proto.Message{req, req}, expectedRecv: 2,
		},
		{
			desc: "shadow: would deny", mode: Shadow, method: getFeature, ctx: userCtx("member@example.com"),
			msgs: []proto.Message{req}, expectedRecv: 1,
			expectedLogs: []loggedEntry{{level: zapcore.WarnLevel, message: "Would deny"}},
		},
		{
			desc: "shadow: would allow", mode: Shadow, method: getFeature, ctx: userCtx("viewer@example.com"),
			msgs: []proto.Message{req}, handlerErr: errDenied, expectedRecv: 1, expectedCode: codes.PermissionDenied,
			expectedLogs: []loggedEntry{{level: zapcore.WarnLevel, message: "Would allow"}},
		},
		{
			desc: "shadow: no message received", mode: Shadow, method: getFeature, ctx: userCtx("member@example.com"),
			expectedRecv: 0,
		},
		{
			desc: "shadow: health check is skipped", mode: Shadow, method: healthCheck, ctx: context.Background(),
			msgs: []proto.Message{req}, expectedRecv: 1,
		},
		{
			desc: "enforce: allow", mode: Enforce, method: getFeature, ctx: userCtx("viewer@example.com"),
			msgs: []proto.Message{req}, expectedRecv: 1, expectedEditor: memberEditor("viewer@example.com"),
		},
		{
			desc: "enforce: deny", mode: Enforce, method: getFeature, ctx: userCtx("member@example.com"),
			msgs: []proto.Message{req}, handlerErr: errNotFound, expectedRecv: 0, expectedCode: codes.PermissionDenied,
		},
		{
			desc: "enforce: health check is skipped", mode: Enforce, method: healthCheck, ctx: context.Background(),
			msgs: []proto.Message{req}, expectedRecv: 1,
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			interceptor, logs := newTestInterceptor(t, p.mode)
			received := 0
			var editor *eventproto.Editor
			handler := func(_ interface{}, ss grpc.ServerStream) error {
				for {
					if err := ss.RecvMsg(&featureproto.GetFeatureRequest{}); err != nil {
						if errors.Is(err, io.EOF) {
							break
						}
						return err
					}
					received++
					editor = EditorFrom(ss.Context())
				}
				return p.handlerErr
			}
			stream := &fakeStream{ctx: p.ctx, msgs: p.msgs}
			err := interceptor.Stream()(nil, stream, &grpc.StreamServerInfo{FullMethod: p.method}, handler)
			interceptor.pending.Wait()
			assert.Equal(t, p.expectedCode, status.Code(err))
			assert.Equal(t, p.expectedRecv, received)
			assert.Equal(t, p.expectedEditor, editor)
			assert.Equal(t, p.expectedLogs, entries(logs))
		})
	}
}

func TestCallerFromContext(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc     string
		ctx      context.Context
		expected Caller
	}{
		{desc: "no token", ctx: context.Background()},
		{desc: "user", ctx: userCtx("viewer@example.com"), expected: user("viewer@example.com")},
		{desc: "service", ctx: serviceCtx(""), expected: Caller{Email: "service@example.com", Service: LegacyService}},
		{
			desc: "service token without system admin is a user",
			ctx: context.WithValue(context.Background(), rpc.AccessTokenKey, &token.AccessToken{
				Email:          "service@example.com",
				IsServiceToken: true,
			}),
			expected: user("service@example.com"),
		},
		{desc: "relayed", ctx: serviceCtx("viewer@example.com"), expected: relayed("viewer@example.com")},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			assert.Equal(t, p.expected, CallerFromContext(p.ctx))
		})
	}
}

func TestIsGRPCInternal(t *testing.T) {
	t.Parallel()
	assert.True(t, isGRPCInternal(healthCheck))
	assert.False(t, isGRPCInternal(getFeature))
}
