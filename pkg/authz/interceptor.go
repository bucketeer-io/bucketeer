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
	"fmt"
	"math/rand"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	eventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
)

// Mode is what the interceptor does with the decision for a service.
type Mode int

const (
	// Shadow runs the handler as before and logs where the decision differs from its own check.
	Shadow Mode = iota
	// Enforce rejects the request on a denial and hands the editor to the handler through WithEditor.
	Enforce
)

// defaultShadowTimeout bounds a shadow check, so that a stalled account or
// environment service does not keep it running for good.
const defaultShadowTimeout = time.Second

// errShadowTimeout is the result of a shadow check that did not finish in time.
var errShadowTimeout = status.Error(codes.DeadlineExceeded, "authz: shadow check timed out")

// Interceptor authorizes every RPC of a server with Table 2: it enforces the
// decision for the services listed in enforced and shadows the others.
type Interceptor struct {
	authorizer    *Authorizer
	enforced      map[string]bool
	sampleRate    float64
	random        func() float64
	shadowTimeout time.Duration
	logger        *zap.Logger
	// pending counts the shadow checks still running, for tests to wait for.
	pending sync.WaitGroup
}

type InterceptorOption func(*Interceptor)

// WithShadowSampleRate checks this fraction of the shadowed requests, 0 to 1;
// 0 turns the shadow check off. Enforced services are always checked.
func WithShadowSampleRate(rate float64) InterceptorOption {
	return func(i *Interceptor) {
		i.sampleRate = min(max(rate, 0), 1)
	}
}

func NewInterceptor(
	authorizer *Authorizer,
	enforced []string,
	logger *zap.Logger,
	opts ...InterceptorOption,
) *Interceptor {
	set := make(map[string]bool, len(enforced))
	for _, service := range enforced {
		set[service] = true
	}
	i := &Interceptor{
		authorizer:    authorizer,
		enforced:      set,
		sampleRate:    1,
		random:        rand.Float64,
		shadowTimeout: defaultShadowTimeout,
		logger:        logger.Named("authz"),
	}
	for _, opt := range opts {
		opt(i)
	}
	return i
}

// sampled reports whether a shadowed request is checked.
func (i *Interceptor) sampled() bool {
	return i.sampleRate >= 1 || (i.sampleRate > 0 && i.random() < i.sampleRate)
}

// mode is Enforce for the methods of an enforced service.
func (i *Interceptor) mode(method string) Mode {
	if i.enforced[serviceOf(method)] {
		return Enforce
	}
	return Shadow
}

// serviceOf returns the proto service of a full method name "/package.Service/Method".
func serviceOf(method string) string {
	service, _, _ := strings.Cut(strings.TrimPrefix(method, "/"), "/")
	return service
}

// CallerFromContext builds the caller from the verified access token; empty for an anonymous request.
func CallerFromContext(ctx context.Context) Caller {
	t, ok := rpc.GetAccessToken(ctx)
	if !ok || t == nil {
		return Caller{}
	}
	caller := Caller{Email: t.Email}
	if t.IsServiceToken && t.IsSystemAdmin {
		// Service tokens carry no name yet (RFC 0050 step 2).
		caller.Service = LegacyService
	}
	return caller.Relayed(ctx)
}

// Unary returns the interceptor for unary RPCs.
func (i *Interceptor) Unary() grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req interface{},
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (interface{}, error) {
		if isGRPCInternal(info.FullMethod) {
			return handler(ctx, req)
		}
		mode := i.mode(info.FullMethod)
		if mode == Shadow && (fromLoader(ctx) || !i.sampled()) {
			return handler(ctx, req)
		}
		caller := CallerFromContext(ctx)
		if mode == Enforce {
			editor, err := i.authorize(ctx, caller, info.FullMethod, req)
			if err != nil {
				return nil, err
			}
			return handler(WithEditor(ctx, editor), req)
		}
		record := i.shadow(ctx, caller, info.FullMethod, req)
		resp, err := handler(ctx, req)
		record(err)
		return resp, err
	}
}

// Stream returns the interceptor for streaming RPCs; the decision is made on the first message received.
func (i *Interceptor) Stream() grpc.StreamServerInterceptor {
	return func(
		srv interface{},
		ss grpc.ServerStream,
		info *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		if isGRPCInternal(info.FullMethod) {
			return handler(srv, ss)
		}
		mode := i.mode(info.FullMethod)
		if mode == Shadow && (fromLoader(ss.Context()) || !i.sampled()) {
			return handler(srv, ss)
		}
		stream := &authorizedStream{ServerStream: ss, interceptor: i, method: info.FullMethod}
		err := handler(srv, stream)
		if stream.denied != nil {
			return stream.denied
		}
		if stream.record != nil {
			stream.record(err)
		}
		return err
	}
}

type authorizedStream struct {
	grpc.ServerStream
	interceptor *Interceptor
	method      string
	ctx         context.Context
	caller      Caller
	checked     bool
	// record reports the handler's result to the shadow check, once made.
	record func(handlerErr error)
	denied error
}

func (s *authorizedStream) Context() context.Context {
	if s.ctx != nil {
		return s.ctx
	}
	return s.ServerStream.Context()
}

func (s *authorizedStream) RecvMsg(m interface{}) error {
	if err := s.ServerStream.RecvMsg(m); err != nil {
		return err
	}
	if s.checked {
		return nil
	}
	s.checked = true
	ctx := s.ServerStream.Context()
	s.caller = CallerFromContext(ctx)
	if s.interceptor.mode(s.method) != Enforce {
		s.record = s.interceptor.shadow(ctx, s.caller, s.method, m)
		return nil
	}
	editor, err := s.interceptor.authorize(ctx, s.caller, s.method, m)
	if err != nil {
		s.denied = err
		return err
	}
	s.ctx = WithEditor(ctx, editor)
	return nil
}

// errRulePanicked is the cause of the ErrInternal a panic in a rule is answered with.
var errRulePanicked = errors.New("rule panicked")

// authorize decides the request; a panic in a rule is logged and answered
// with ErrInternal, so that it cannot take the whole server down.
func (i *Interceptor) authorize(
	ctx context.Context,
	caller Caller,
	method string,
	req interface{},
) (editor *eventproto.Editor, err error) {
	defer func() {
		if r := recover(); r != nil {
			i.logger.Error("Rule panicked",
				zap.String("method", method),
				zap.Any("panic", r),
				zap.String("stack", string(debug.Stack())),
			)
			editor, err = nil, &internalError{cause: fmt.Errorf("%w: %v", errRulePanicked, r)}
		}
	}()
	msg, ok := req.(proto.Message)
	if !ok {
		return nil, ErrInternal
	}
	return i.authorizer.Authorize(ctx, caller, method, msg)
}

// shadow checks the request beside the handler, off the response path, with
// its own deadline in place of the request's: a slow account or environment
// service neither delays the handler nor uses up its time. The returned
// function takes the handler's result, and the decision is recorded once
// both are in. The result of a request whose client left is not recorded:
// its errors say the client left, not what the rule decided.
func (i *Interceptor) shadow(ctx context.Context, caller Caller, method string, req interface{}) func(error) {
	// The handler may change the request while the check reads it.
	if msg, ok := req.(proto.Message); ok {
		req = proto.Clone(msg)
	}
	handled := make(chan error, 1)
	i.pending.Go(func() {
		authzErr := i.check(context.WithoutCancel(ctx), caller, method, req)
		if handlerErr, ok := <-handled; ok {
			i.recordDecision(caller, method, authzErr, handlerErr)
		}
	})
	return func(handlerErr error) {
		if ctx.Err() != nil {
			close(handled)
			return
		}
		handled <- handlerErr
	}
}

// check runs the authorizer under the shadow timeout; a check that runs out
// of time is a failed check.
func (i *Interceptor) check(ctx context.Context, caller Caller, method string, req interface{}) error {
	ctx, cancel := context.WithTimeout(ctx, i.shadowTimeout)
	defer cancel()
	_, err := i.authorize(ctx, caller, method, req)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errShadowTimeout
	}
	return err
}

// decided says whether the authorizer reached a decision; a failure of the
// account or environment service on the way is a failed check, not a denial.
func decided(err error) bool {
	switch status.Code(err) {
	case codes.OK, codes.PermissionDenied, codes.Unauthenticated, codes.InvalidArgument, codes.NotFound:
		return true
	}
	return false
}

// recordDecision counts a shadow decision by its outcome and logs one that
// disagrees with the handler's success, Unauthenticated or PermissionDenied.
func (i *Interceptor) recordDecision(caller Caller, method string, authzErr, handlerErr error) {
	outcome := func(o string) { shadowDecisionsCounter.WithLabelValues(method, o).Inc() }
	fields := []zap.Field{
		zap.String("method", method),
		zap.String("email", caller.Email),
		zap.String("service", caller.Service),
		zap.Bool("publicAPI", caller.PublicAPI != nil),
	}
	if errors.Is(authzErr, ErrNoRule) {
		outcome(outcomeNoRule)
		i.logger.Error("No rule for method", fields...)
		return
	}
	authzDenied := authzErr != nil
	if authzDenied {
		fields = append(fields, zap.Error(authzErr))
		var d *denial
		if errors.As(authzErr, &d) {
			fields = append(fields, zap.String("permission", string(d.permission)), zap.Stringer("scope", d.scope))
		}
		if !decided(authzErr) {
			outcome(outcomeFailed)
			// A panic was already logged with its stack.
			if !errors.Is(authzErr, errRulePanicked) {
				i.logger.Error("Rule failed", fields...)
			}
			return
		}
	}
	switch status.Code(handlerErr) {
	case codes.OK:
		if !authzDenied {
			outcome(outcomeAgree)
			return
		}
		outcome(outcomeWouldDeny)
		i.logger.Warn("Would deny", fields...)
	case codes.Unauthenticated, codes.PermissionDenied:
		if authzDenied {
			outcome(outcomeAgree)
			return
		}
		outcome(outcomeWouldAllow)
		i.logger.Warn("Would allow", append(fields, zap.Error(handlerErr))...)
	}
}

// fromLoader is true for an RPC the authorizer's own loader made; shadowing it would start another.
func fromLoader(ctx context.Context) bool {
	md, ok := metadata.FromIncomingContext(ctx)
	return ok && len(md.Get(loaderMark)) > 0
}

// isGRPCInternal is true for the methods gRPC itself serves, such as the health check.
func isGRPCInternal(method string) bool {
	return strings.HasPrefix(method, "/grpc.")
}
