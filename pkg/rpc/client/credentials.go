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

package client

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
	"google.golang.org/grpc/credentials"

	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
)

const (
	serviceTokenExpiryWarning         = 30 * 24 * time.Hour
	serviceTokenExpiryWarningInterval = 24 * time.Hour
)

var (
	registerCredentialsMetricsOnce sync.Once

	serviceTokenExpiryGauge = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "bucketeer",
			Subsystem: "service_token",
			Name:      "expiry_timestamp_seconds",
			Help:      "Unix time at which the service token this process presents expires.",
		}, []string{"service"})
)

type perRPCCredentials struct {
	token      string
	service    string
	expiry     time.Time
	logger     *zap.Logger
	lastWarned atomic.Int64
}

// NewPerRPCCredentials presents the token in the file as the bearer token of every call.
// For a service token issued to a service, it warns through the logger when the token is close to
// expiry and reports the expiry to the registerer.
func NewPerRPCCredentials(tokenPath string, opts ...Option) (credentials.PerRPCCredentials, error) {
	options := defaultOptions
	for _, o := range opts {
		o(&options)
	}
	data, err := os.ReadFile(tokenPath)
	if err != nil {
		return nil, err
	}
	c := &perRPCCredentials{
		token:  strings.TrimSpace(string(data)),
		logger: options.logger,
	}
	claims, err := parseServiceToken(c.token)
	if err != nil {
		c.logger.Warn("Service token expiry is unknown", zap.Error(err))
		return c, nil
	}
	if claims.TokenUse != token.TokenUseService {
		return c, nil
	}
	c.service = claims.Subject
	c.expiry = claims.Expiry
	if options.metrics != nil {
		registerCredentialsMetricsOnce.Do(func() {
			options.metrics.MustRegister(serviceTokenExpiryGauge)
		})
	}
	serviceTokenExpiryGauge.WithLabelValues(c.service).Set(float64(c.expiry.Unix()))
	c.warnIfExpiring(time.Now())
	return c, nil
}

// parseServiceToken reads the claims without verifying the signature; the receiving service verifies it.
func parseServiceToken(raw string) (*token.Claims, error) {
	jws, err := jose.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256})
	if err != nil {
		return nil, err
	}
	claims := &token.Claims{}
	if err := json.Unmarshal(jws.UnsafePayloadWithoutVerification(), claims); err != nil {
		return nil, err
	}
	if claims.Expiry.IsZero() {
		return nil, fmt.Errorf("service token has no expiry")
	}
	return claims, nil
}

func (c *perRPCCredentials) warnIfExpiring(now time.Time) {
	if c.expiry.IsZero() || now.Add(serviceTokenExpiryWarning).Before(c.expiry) {
		return
	}
	last := c.lastWarned.Load()
	if now.Unix()-last < int64(serviceTokenExpiryWarningInterval/time.Second) ||
		!c.lastWarned.CompareAndSwap(last, now.Unix()) {
		return
	}
	msg := "Service token is close to expiry, rotate it"
	if now.After(c.expiry) {
		msg = "Service token has expired, rotate it"
	}
	c.logger.Warn(msg,
		zap.String("service", c.service),
		zap.Time("expiry", c.expiry),
		zap.Duration("remaining", c.expiry.Sub(now)),
	)
}

func (c *perRPCCredentials) GetRequestMetadata(ctx context.Context, uri ...string) (map[string]string, error) {
	c.warnIfExpiring(time.Now())
	return map[string]string{
		"authorization": fmt.Sprintf("bearer %s", c.token),
	}, nil
}

func (c *perRPCCredentials) RequireTransportSecurity() bool {
	return true
}
