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

package cmd

import (
	"context"
	"fmt"
	"math"
	"os"
	"sync"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	kingpin "gopkg.in/alecthomas/kingpin.v2"

	accountclient "github.com/bucketeer-io/bucketeer/v2/pkg/account/client"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accountmysql "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mysql"
	accountpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/api"
	"github.com/bucketeer-io/bucketeer/v2/pkg/api/stream"
	auditlogclient "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/client"
	authclient "github.com/bucketeer-io/bucketeer/v2/pkg/auth/client"
	autoopsclient "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cli"
	coderefclient "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/client"
	environmentclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	eventcounterclient "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/health"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/factory"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/puller"
	pushclient "github.com/bucketeer-io/bucketeer/v2/pkg/push/client"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rest"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/gateway"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	subscriptionclient "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/client"
	tagclient "github.com/bucketeer-io/bucketeer/v2/pkg/tag/client"
	teamclient "github.com/bucketeer-io/bucketeer/v2/pkg/team/client"
	uuid "github.com/bucketeer-io/bucketeer/v2/pkg/uuid"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	gwproto "github.com/bucketeer-io/bucketeer/v2/proto/gateway"
)

const (
	command = "server"

	// Shutdown timing for graceful termination:
	// During normal operations (rolling updates, scale down), the pod gets the full
	// terminationGracePeriodSeconds (60s). During Spot VM preemption, kubelet enforces
	// a best-effort 15s limit. We optimize for the common case (normal operations).
	// See: https://cloud.google.com/kubernetes-engine/docs/concepts/spot-vms
	propagationDelay       = 15 * time.Second
	serverShutDownTimeout  = 30 * time.Second
	grpcStopTimeout        = 5 * time.Second
	featuresRefetchTimeout = 5 * time.Second

	// getSegmentUsersMethod is the gRPC method behind /get_segment_users.
	getSegmentUsersMethod = "/bucketeer.gateway.Gateway/GetSegmentUsers"
	// maxGetSegmentUsersRESTResponseBytes is the size of the largest
	// GetSegmentUsers response that /get_segment_users returns. The response
	// holds the users of every segment the SDK needs. 32MiB is about 329,000
	// users with 6-character IDs and about 115,000 with IDs of the maximum
	// length of 100 characters. Encoding the response as JSON takes several
	// times its size in memory for each request, so the limit is lower than
	// the one for reading a segment from the feature service
	// (featureclient.MaxSegmentUsersResponseBytes).
	maxGetSegmentUsersRESTResponseBytes = 32 * 1024 * 1024
)

type server struct {
	*kingpin.CmdClause
	port                              *int
	grpcGatewayPort                   *int
	project                           *string
	operationalDatabaseType           *string
	mysqlUser                         *string
	mysqlPass                         *string
	mysqlHost                         *string
	mysqlPort                         *int
	mysqlDBName                       *string
	postgresUser                      *string
	postgresPass                      *string
	postgresHost                      *string
	postgresPort                      *int
	postgresDBName                    *string
	postgresSSLMode                   *string
	postgresSSLRootCert               *string
	postgresSSLCert                   *string
	postgresSSLKey                    *string
	goalTopic                         *string
	goalTopicProject                  *string
	evaluationTopic                   *string
	evaluationTopicProject            *string
	metricsTopic                      *string
	evaluationDWHTopic                *string
	evaluationOPSTopic                *string
	goalDWHTopic                      *string
	goalOPSTopic                      *string
	publishNumGoroutines              *int
	publishTimeout                    *time.Duration
	metricsWorkers                    *int
	metricsQueueSize                  *int
	featureService                    *string
	accountService                    *string
	codeRefService                    *string
	pushService                       *string
	auditLogService                   *string
	autoOpsService                    *string
	tagService                        *string
	teamService                       *string
	subscriptionService               *string
	experimentService                 *string
	environmentService                *string
	authService                       *string
	eventCounterService               *string
	redisServerName                   *string
	redisAddr                         *string
	redisMode                         *string
	redisDB                           *int
	redisTLSEnabled                   *bool
	redisTLSCACert                    *string
	redisTLSCert                      *string
	redisTLSKey                       *string
	redisTLSInsecureSkipVerify        *bool
	certPath                          *string
	keyPath                           *string
	serviceTokenPath                  *string
	redisPoolMaxIdle                  *int
	redisPoolMaxActive                *int
	oldestEventTimestamp              *time.Duration
	furthestEventTimestamp            *time.Duration
	apiKeyMemoryCacheTTL              *time.Duration
	apiKeyMemoryCacheEvictionInterval *time.Duration
	featuresMemoryCacheTTL            *time.Duration
	segmentUsersMemoryCacheTTL        *time.Duration
	featureFlagDiffGracePeriod        *time.Duration
	// PubSub configurations
	pubSubType                       *string
	pubSubRedisServerName            *string
	pubSubRedisAddr                  *string
	pubSubRedisPoolSize              *int
	pubSubRedisMinIdle               *int
	pubSubRedisPartitionCount        *int
	pubSubRedisStreamMaxLen          *int64
	pubSubRedisMode                  *string
	pubSubRedisDB                    *int
	pubSubRedisTLSEnabled            *bool
	pubSubRedisTLSCACert             *string
	pubSubRedisTLSCert               *string
	pubSubRedisTLSKey                *string
	pubSubRedisTLSInsecureSkipVerify *bool
	cacheInvalidationTopic           *string
	sseHeartbeatInterval             *time.Duration
	sseMaxConnections                *int
	sseReadinessThreshold            *float64
}

func RegisterCommand(r cli.CommandRegistry, p cli.ParentCommand) cli.Command {
	cmd := p.Command(command, "Start the gRPC server")
	server := &server{
		CmdClause:       cmd,
		port:            cmd.Flag("port", "Port to bind to.").Default("9090").Int(),
		grpcGatewayPort: cmd.Flag("grpc-gateway-port", "Port to bind to for gRPC-gateway.").Default("9089").Int(),
		project:         cmd.Flag("project", "GCP Project id to use for PubSub.").Required().String(),
		operationalDatabaseType: cmd.Flag("storage-type", "Operational database type (mysql, postgres).").
			Default("mysql").String(),
		mysqlUser:      cmd.Flag("mysql-user", "MySQL user. Required when storage-type=mysql.").String(),
		mysqlPass:      cmd.Flag("mysql-pass", "MySQL password.").String(),
		mysqlHost:      cmd.Flag("mysql-host", "MySQL host. Required when storage-type=mysql.").String(),
		mysqlPort:      cmd.Flag("mysql-port", "MySQL port. Required when storage-type=mysql.").Int(),
		mysqlDBName:    cmd.Flag("mysql-db-name", "MySQL database name. Required when storage-type=mysql.").String(),
		postgresUser:   cmd.Flag("postgres-user", "PostgreSQL user.").String(),
		postgresPass:   cmd.Flag("postgres-pass", "PostgreSQL password.").String(),
		postgresHost:   cmd.Flag("postgres-host", "PostgreSQL host.").String(),
		postgresPort:   cmd.Flag("postgres-port", "PostgreSQL port.").Int(),
		postgresDBName: cmd.Flag("postgres-db-name", "PostgreSQL database name.").String(),
		postgresSSLMode: cmd.Flag(
			"postgres-ssl-mode",
			"PostgreSQL SSL mode (disable, allow, prefer, require, verify-ca, verify-full).",
		).Default(postgres.SSLModeRequire).String(),
		postgresSSLRootCert: cmd.Flag(
			"postgres-ssl-root-cert",
			"Path to the PostgreSQL SSL root certificate (CA) file.",
		).String(),
		postgresSSLCert: cmd.Flag(
			"postgres-ssl-cert",
			"Path to the PostgreSQL SSL client certificate file.",
		).String(),
		postgresSSLKey: cmd.Flag(
			"postgres-ssl-key",
			"Path to the PostgreSQL SSL client private key file.",
		).String(),
		goalTopic: cmd.Flag("goal-topic", "Topic to use for publishing GoalEvent.").Required().String(),
		goalTopicProject: cmd.Flag(
			"goal-topic-project",
			"GCP Project id to use for PubSub to publish GoalEvent.",
		).String(),
		evaluationTopic: cmd.Flag(
			"evaluation-topic",
			"Topic to use for publishing EvaluationEvent.",
		).Required().String(),
		evaluationTopicProject: cmd.Flag(
			"evaluation-topic-project",
			"GCP Project id to use for PubSub to publish EvaluationEvent.",
		).String(),
		metricsTopic: cmd.Flag("metrics-topic", "Topic to use for publishing MetricsEvent.").String(),
		evaluationDWHTopic: cmd.Flag(
			"evaluation-dwh-topic",
			"Topic to use for publishing EvaluationEvent linked to experiments. Empty disables it.",
		).String(),
		evaluationOPSTopic: cmd.Flag(
			"evaluation-ops-topic",
			"Topic to use for publishing EvaluationEvent linked to auto ops rules. Empty disables it.",
		).String(),
		goalDWHTopic: cmd.Flag(
			"goal-dwh-topic",
			"Topic to use for publishing GoalEvent linked to experiments. Empty disables it.",
		).String(),
		goalOPSTopic: cmd.Flag(
			"goal-ops-topic",
			"Topic to use for publishing GoalEvent linked to auto ops rules. Empty disables it.",
		).String(),
		publishNumGoroutines: cmd.Flag(
			"publish-num-goroutines",
			"The number of goroutines for publishing.",
		).Default("0").Int(),
		publishTimeout: cmd.Flag(
			"publish-timeout",
			"The maximum time to publish a bundle of messages.",
		).Default("1m").Duration(),
		metricsWorkers: cmd.Flag(
			"metrics-workers",
			"Number of background workers processing metrics events.",
		).Default("4").Int(),
		metricsQueueSize: cmd.Flag(
			"metrics-queue-size",
			"Buffered channel capacity for pending metrics event batches.",
		).Default("4096").Int(),
		featureService: cmd.Flag(
			"feature-service",
			"bucketeer-feature-service address.",
		).Default("feature:9090").String(),
		accountService: cmd.Flag(
			"account-service",
			"bucketeer-account-service address.",
		).Default("account:9090").String(),
		pushService: cmd.Flag(
			"push-service",
			"bucketeer-push-service address.",
		).Default("push:9090").String(),
		codeRefService: cmd.Flag(
			"code-ref-service",
			"bucketeer-code-ref-service address.",
		).Default("code-ref:9090").String(),
		auditLogService: cmd.Flag(
			"audit-log-service",
			"bucketeer-audit-log-service address.",
		).Default("audit-log:9090").String(),
		autoOpsService: cmd.Flag(
			"auto-ops-service",
			"bucketeer-auto-ops-service address.",
		).Default("auto-ops:9090").String(),
		tagService: cmd.Flag(
			"tag-service",
			"bucketeer-tag-service address.",
		).Default("tag:9090").String(),
		teamService: cmd.Flag(
			"team-service",
			"bucketeer-team-service address.",
		).Default("team:9090").String(),
		subscriptionService: cmd.Flag(
			"subscription-service",
			"bucketeer-subscription-service address.",
		).Default("subscription:9090").String(),
		experimentService: cmd.Flag(
			"experiment-service",
			"bucketeer-experiment-service address.",
		).Default("experiment:9090").String(),
		environmentService: cmd.Flag(
			"environment-service",
			"bucketeer-environment-service address.",
		).Default("environment:9090").String(),
		eventCounterService: cmd.Flag(
			"event-counter-service",
			"bucketeer-event-counter-service address.",
		).Default("event-counter:9090").String(),
		authService: cmd.Flag(
			"auth-service",
			"bucketeer-auth-service address.",
		).Default("auth:9090").String(),
		redisServerName: cmd.Flag("redis-server-name", "Name of the redis.").Required().String(),
		redisAddr:       cmd.Flag("redis-addr", "Address of the redis.").Required().String(),
		redisMode: cmd.Flag("redis-mode",
			"Redis client mode: cluster, standalone, or auto.",
		).Default("auto").String(),
		redisDB: cmd.Flag("redis-db",
			"Redis logical database index to select. Ignored in cluster mode.",
		).Default("0").Int(),
		redisTLSEnabled: cmd.Flag(
			"redis-tls-enabled",
			"Enable TLS when connecting to Redis (e.g. AWS ElastiCache/MemoryDB with in-transit encryption).",
		).Default("false").Bool(),
		redisTLSCACert: cmd.Flag(
			"redis-tls-ca-cert",
			"Path to the Redis TLS CA certificate file. Uses the system CA pool if unset.",
		).String(),
		redisTLSCert: cmd.Flag(
			"redis-tls-cert",
			"Path to the Redis TLS client certificate file (for mutual TLS).",
		).String(),
		redisTLSKey: cmd.Flag(
			"redis-tls-key",
			"Path to the Redis TLS client private key file (for mutual TLS).",
		).String(),
		redisTLSInsecureSkipVerify: cmd.Flag(
			"redis-tls-insecure-skip-verify",
			"Skip Redis server certificate verification. Not recommended for production.",
		).Default("false").Bool(),
		certPath:         cmd.Flag("cert", "Path to TLS certificate.").Required().String(),
		keyPath:          cmd.Flag("key", "Path to TLS key.").Required().String(),
		serviceTokenPath: cmd.Flag("service-token", "Path to service token.").Required().String(),
		redisPoolMaxIdle: cmd.Flag(
			"redis-pool-max-idle",
			"Maximum number of idle connections in the pool.",
		).Default("5").Int(),
		redisPoolMaxActive: cmd.Flag(
			"redis-pool-max-active",
			"Maximum number of connections allocated by the pool at a given time.",
		).Default("10").Int(),
		oldestEventTimestamp: cmd.Flag(
			"oldest-event-timestamp",
			"The duration of oldest event timestamp from processing time to allow.",
		).Default("744h").Duration(),
		furthestEventTimestamp: cmd.Flag(
			"furthest-event-timestamp",
			"The duration of furthest event timestamp from processing time to allow.",
		).Default("1h").Duration(),
		apiKeyMemoryCacheTTL: cmd.Flag(
			"api-key-memory-cache-ttl",
			"TTL for the in-memory API key cache.",
		).Default("1m").Duration(),
		apiKeyMemoryCacheEvictionInterval: cmd.Flag(
			"api-key-memory-cache-eviction-interval",
			"Eviction interval for the in-memory API key cache.",
		).Default("30s").Duration(),
		featuresMemoryCacheTTL: cmd.Flag(
			"features-memory-cache-ttl",
			"TTL for the in-memory features cache.",
		).Default("1m").Duration(),
		segmentUsersMemoryCacheTTL: cmd.Flag(
			"segment-users-memory-cache-ttl",
			"TTL for the in-memory segment users cache.",
		).Default("1m").Duration(),
		featureFlagDiffGracePeriod: cmd.Flag(
			"feature-flag-diff-grace-period",
			"Grace window applied to the diff filters for GetFeatureFlags "+
				"(UpdatedAt >= RequestedAt - grace) and GetEvaluations "+
				"(UpdatedAt > evaluatedAt - grace). Defends against the partial-diff "+
				"trap caused by L2 cache propagation lag under rapid back-to-back flag "+
				"updates. Increase if pods continue to observe stale flags; decrease to "+
				"reduce diff response size.",
		).Default("10m").Duration(),
		// PubSub configurations
		pubSubType: cmd.Flag("pubsub-type",
			"Type of PubSub to use (google or redis-stream).",
		).Default("google").String(),
		pubSubRedisServerName: cmd.Flag("pubsub-redis-server-name",
			"Name of the Redis server for PubSub.",
		).Default("non-persistent-redis").String(),
		pubSubRedisAddr: cmd.Flag("pubsub-redis-addr",
			"Address of the Redis server for PubSub.",
		).Default("localhost:6379").String(),
		pubSubRedisPoolSize: cmd.Flag("pubsub-redis-pool-size",
			"Maximum number of connections for Redis PubSub.",
		).Default("10").Int(),
		pubSubRedisMinIdle: cmd.Flag("pubsub-redis-min-idle",
			"Minimum number of idle connections for Redis PubSub.",
		).Default("5").Int(),
		pubSubRedisPartitionCount: cmd.Flag("pubsub-redis-partition-count",
			"Number of partitions for Redis Streams PubSub.",
		).Default("16").Int(),
		pubSubRedisStreamMaxLen: cmd.Flag("pubsub-redis-stream-max-len",
			"Approximate max entries kept per Redis Stream partition (XADD MAXLEN ~). "+
				"Also the max backlog a lagging consumer can have before losing messages. 0 disables trimming.",
		).Default("10000").Int64(),
		pubSubRedisMode: cmd.Flag("pubsub-redis-mode",
			"PubSub Redis client mode: cluster, standalone, or auto.",
		).Default("auto").String(),
		pubSubRedisDB: cmd.Flag("pubsub-redis-db",
			"Redis logical database index to select for PubSub. Ignored in cluster mode.",
		).Default("0").Int(),
		pubSubRedisTLSEnabled: cmd.Flag(
			"pubsub-redis-tls-enabled",
			"Enable TLS when connecting to the PubSub Redis server.",
		).Default("false").Bool(),
		pubSubRedisTLSCACert: cmd.Flag(
			"pubsub-redis-tls-ca-cert",
			"Path to the PubSub Redis TLS CA certificate file. Uses the system CA pool if unset.",
		).String(),
		pubSubRedisTLSCert: cmd.Flag(
			"pubsub-redis-tls-cert",
			"Path to the PubSub Redis TLS client certificate file (for mutual TLS).",
		).String(),
		pubSubRedisTLSKey: cmd.Flag(
			"pubsub-redis-tls-key",
			"Path to the PubSub Redis TLS client private key file (for mutual TLS).",
		).String(),
		pubSubRedisTLSInsecureSkipVerify: cmd.Flag(
			"pubsub-redis-tls-insecure-skip-verify",
			"Skip PubSub Redis server certificate verification. Not recommended for production.",
		).Default("false").Bool(),
		cacheInvalidationTopic: cmd.Flag("cache-invalidation-topic",
			"PubSub topic on which the subscriber announces L2 cache refreshes. "+
				"When set, this pod evicts its L1 (in-memory) cache entries on each "+
				"announcement, reloads them from the warm L2 cache, and notifies "+
				"active SSE streams.",
		).Default("cache-invalidation").String(),
		sseHeartbeatInterval: cmd.Flag("sse-heartbeat-interval",
			"Interval between SSE heartbeat comments on the stream_evaluations "+
				"endpoint. Must be shorter than the idle timeout of any reverse "+
				"proxy or load balancer in front of the gateway.",
		).Default("25s").Duration(),
		sseMaxConnections: cmd.Flag("sse-max-connections",
			"Maximum number of concurrent SSE connections per pod.",
		).Default("10000").Int(),
		sseReadinessThreshold: cmd.Flag("sse-readiness-threshold",
			"Fraction of sse-max-connections at which the readiness probe starts failing (0.0-1.0).",
		).Default("0.95").Float64(),
	}
	r.RegisterCommand(server)
	return server
}

func (s *server) Run(ctx context.Context, metrics metrics.Metrics, logger *zap.Logger) error {
	registerer := metrics.DefaultRegisterer()

	// Create PubSub client using the factory
	pubSubType := factory.PubSubType(*s.pubSubType)
	factoryOpts := []factory.Option{
		factory.WithPubSubType(pubSubType),
		factory.WithMetrics(registerer),
		factory.WithLogger(logger),
	}

	// Add provider-specific options
	switch pubSubType {
	case factory.Google:
		factoryOpts = append(factoryOpts, factory.WithProjectID(*s.project))
	case factory.RedisStream:
		redisClient, err := redisv3.NewClient(
			*s.pubSubRedisAddr,
			redisv3.WithPoolSize(*s.pubSubRedisPoolSize),
			redisv3.WithMinIdleConns(*s.pubSubRedisMinIdle),
			redisv3.WithServerName(*s.pubSubRedisServerName),
			redisv3.WithRedisMode(redisv3.RedisMode(*s.pubSubRedisMode)),
			redisv3.WithDB(*s.pubSubRedisDB),
			redisv3.WithTLS(redisv3.TLSConfig{
				Enabled:            *s.pubSubRedisTLSEnabled,
				CACert:             *s.pubSubRedisTLSCACert,
				Cert:               *s.pubSubRedisTLSCert,
				Key:                *s.pubSubRedisTLSKey,
				InsecureSkipVerify: *s.pubSubRedisTLSInsecureSkipVerify,
			}),
			redisv3.WithMetrics(registerer),
			redisv3.WithLogger(logger),
		)
		if err != nil {
			return err
		}
		factoryOpts = append(factoryOpts, factory.WithRedisClient(redisClient))
		factoryOpts = append(factoryOpts, factory.WithPartitionCount(*s.pubSubRedisPartitionCount))
		factoryOpts = append(factoryOpts, factory.WithStreamMaxLen(*s.pubSubRedisStreamMaxLen))
	}

	pubsubCtx, pubsubCancel := context.WithCancel(context.Background())
	defer pubsubCancel()
	pubsubClient, err := factory.NewClient(pubsubCtx, factoryOpts...)
	if err != nil {
		return err
	}

	var goalTopicProject string
	if *s.goalTopicProject == "" {
		goalTopicProject = *s.project
	} else {
		goalTopicProject = *s.goalTopicProject
	}
	goalPublisher, err := pubsubClient.CreatePublisherInProject(*s.goalTopic, goalTopicProject)
	if err != nil {
		return err
	}

	var evaluationTopicProject string
	if *s.evaluationTopicProject == "" {
		evaluationTopicProject = *s.project
	} else {
		evaluationTopicProject = *s.evaluationTopicProject
	}
	evaluationPublisher, err := pubsubClient.CreatePublisherInProject(
		*s.evaluationTopic,
		evaluationTopicProject,
	)
	if err != nil {
		return nil
	}

	// FIXME: This condition won't be necessary once user feature is fully released.
	var metricsPublisher publisher.Publisher
	if *s.metricsTopic != "" {
		metricsPublisher, err = pubsubClient.CreatePublisherInProject(*s.metricsTopic, *s.project)
		if err != nil {
			return err
		}
	}

	createLinkedPublisher := func(topic, project string) (publisher.Publisher, error) {
		if topic == "" {
			return nil, nil
		}
		return pubsubClient.CreatePublisherInProject(topic, project)
	}
	var linkedTopics api.LinkedEventTopics
	if linkedTopics.EvaluationDWH, err = createLinkedPublisher(*s.evaluationDWHTopic, evaluationTopicProject); err != nil {
		return err
	}
	if linkedTopics.EvaluationOPS, err = createLinkedPublisher(*s.evaluationOPSTopic, evaluationTopicProject); err != nil {
		return err
	}
	if linkedTopics.GoalDWH, err = createLinkedPublisher(*s.goalDWHTopic, goalTopicProject); err != nil {
		return err
	}
	if linkedTopics.GoalOPS, err = createLinkedPublisher(*s.goalOPSTopic, goalTopicProject); err != nil {
		return err
	}

	creds, err := client.NewPerRPCCredentials(*s.serviceTokenPath)
	if err != nil {
		return err
	}

	featureClient, err := featureclient.NewClient(*s.featureService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	accountClient, err := accountclient.NewClient(*s.accountService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	pushClient, err := pushclient.NewClient(*s.pushService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	codeRefClient, err := coderefclient.NewClient(*s.codeRefService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	auditLogClient, err := auditlogclient.NewClient(*s.auditLogService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	autoOpsClient, err := autoopsclient.NewClient(*s.autoOpsService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	tagClient, err := tagclient.NewClient(*s.tagService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	teamClient, err := teamclient.NewClient(*s.teamService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	subscriptionClient, err := subscriptionclient.NewClient(*s.subscriptionService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	experimentClient, err := experimentclient.NewClient(*s.experimentService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	eventCounterClient, err := eventcounterclient.NewClient(*s.eventCounterService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	environmentClient, err := environmentclient.NewClient(*s.environmentService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	authClient, err := authclient.NewClient(*s.authService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(30*time.Second),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	redisV3Client, err := redisv3.NewClient(
		*s.redisAddr,
		redisv3.WithPoolSize(*s.redisPoolMaxActive),
		redisv3.WithMinIdleConns(*s.redisPoolMaxIdle),
		redisv3.WithServerName(*s.redisServerName),
		redisv3.WithRedisMode(redisv3.RedisMode(*s.redisMode)),
		redisv3.WithDB(*s.redisDB),
		redisv3.WithTLS(redisv3.TLSConfig{
			Enabled:            *s.redisTLSEnabled,
			CACert:             *s.redisTLSCACert,
			Cert:               *s.redisTLSCert,
			Key:                *s.redisTLSKey,
			InsecureSkipVerify: *s.redisTLSInsecureSkipVerify,
		}),
		redisv3.WithMetrics(registerer),
		redisv3.WithLogger(logger),
	)
	if err != nil {
		return err
	}
	redisV3Cache := cachev3.NewRedisCache(redisV3Client)

	inMemoryCache := cachev3.NewInMemoryCache(
		cachev3.WithEvictionInterval(*s.apiKeyMemoryCacheEvictionInterval),
	)

	// L1→L2 cascade: after CI evicts L1, this repopulates it for subsequent evaluations.
	featuresL1Cache := cachev3.NewFeaturesCache(inMemoryCache, *s.featuresMemoryCacheTTL)
	featuresL2Cache := cachev3.NewFeaturesCache(redisV3Cache, 0)
	streamDispatcher := stream.NewDispatcher(
		*s.sseMaxConnections,
		func(envID string) ([]*featureproto.Feature, error) {
			fs, err := featuresL1Cache.Get(envID)
			if err == nil {
				return fs.Features, nil
			}
			fs, err = featuresL2Cache.Get(envID)
			if err != nil {
				return nil, err
			}
			if putErr := featuresL1Cache.Put(fs, envID); putErr != nil {
				logger.Warn("Failed to repopulate L1 features cache",
					zap.String("environmentId", envID),
					zap.Error(putErr),
				)
			}
			return fs.Features, nil
		},
		logger,
		// Used when both cache layers lag behind an event, e.g. after a stale batch cacher write.
		stream.WithFeaturesRefetcher(func(envID string) ([]*featureproto.Feature, error) {
			ctx, cancel := context.WithTimeout(context.Background(), featuresRefetchTimeout)
			defer cancel()
			fs, err := api.ListFeatures(ctx, featureClient, envID)
			if err != nil {
				return nil, err
			}
			if putErr := featuresL1Cache.Put(&featureproto.Features{Features: fs}, envID); putErr != nil {
				logger.Warn("Failed to repopulate L1 features cache",
					zap.String("environmentId", envID),
					zap.Error(putErr),
				)
			}
			return fs, nil
		}),
	)
	invalidatorCtx, invalidatorCancel := context.WithCancel(context.Background())
	var invalidatorCleanup func()
	var stopInvalidatorOnce sync.Once
	stopInvalidator := func() {
		stopInvalidatorOnce.Do(func() {
			invalidatorCancel()
			if invalidatorCleanup != nil {
				invalidatorCleanup()
				invalidatorCleanup = nil
			}
		})
	}
	defer stopInvalidator()
	// Subscribe to the cache-invalidation topic, which is published by the
	// subscriber service after it refreshes L2. This pod uses only the
	// configured cache-invalidation topic for that purpose.
	linkedEventPublisher := api.NewLinkedEventPublisher(
		linkedTopics,
		redisV3Cache,
		experimentClient,
		autoOpsClient,
		logger,
	)

	if *s.cacheInvalidationTopic != "" {
		cleanup, err := s.startCacheInvalidator(
			invalidatorCtx,
			pubsubClient,
			streamDispatcher,
			inMemoryCache,
			linkedEventPublisher,
			*s.cacheInvalidationTopic,
			logger,
		)
		if err != nil {
			return err
		}
		invalidatorCleanup = cleanup
	}

	var mysqlClient mysql.Client
	var postgresClient postgres.Client
	var accountStorage v2as.AccountStorage
	if *s.operationalDatabaseType == "postgres" {
		if *s.postgresUser == "" || *s.postgresHost == "" || *s.postgresDBName == "" {
			return fmt.Errorf("postgres-user, postgres-host, and postgres-db-name are required when storage-type=postgres")
		}
		postgresClient, err = s.createPostgresClient(ctx, registerer, logger)
		if err != nil {
			return err
		}
		accountStorage = accountpostgres.NewAccountStorage(postgresClient)
	} else {
		if *s.mysqlUser == "" || *s.mysqlHost == "" || *s.mysqlPort == 0 || *s.mysqlDBName == "" {
			return fmt.Errorf("mysql-user, mysql-host, mysql-port, and mysql-db-name are required when storage-type=mysql")
		}
		mysqlClient, err = s.createMySQLClient(ctx, registerer, logger)
		if err != nil {
			return err
		}
		accountStorage = accountmysql.NewAccountStorage(mysqlClient)
	}

	service := api.NewGrpcGatewayService(
		ctx,
		featureClient,
		accountClient,
		pushClient,
		codeRefClient,
		auditLogClient,
		autoOpsClient,
		tagClient,
		teamClient,
		subscriptionClient,
		experimentClient,
		eventCounterClient,
		environmentClient,
		authClient,
		accountStorage,
		goalPublisher,
		evaluationPublisher,
		redisV3Cache,
		api.WithInMemoryCache(inMemoryCache),
		api.WithAPIKeyMemoryCacheTTL(*s.apiKeyMemoryCacheTTL),
		api.WithAPIKeyMemoryCacheEvictionInterval(*s.apiKeyMemoryCacheEvictionInterval),
		api.WithFeaturesMemoryCacheTTL(*s.featuresMemoryCacheTTL),
		api.WithSegmentUsersMemoryCacheTTL(*s.segmentUsersMemoryCacheTTL),
		api.WithFeatureFlagDiffGracePeriod(*s.featureFlagDiffGracePeriod),
		api.WithOldestEventTimestamp(*s.oldestEventTimestamp),
		api.WithFurthestEventTimestamp(*s.furthestEventTimestamp),
		api.WithLinkedEventPublisher(linkedEventPublisher),
		api.WithMetrics(registerer),
		api.WithMetricsWorkers(*s.metricsWorkers),
		api.WithMetricsQueueSize(*s.metricsQueueSize),
		api.WithLogger(logger),
	)

	// We don't check the Redis health status because if the check fails,
	// the Kubernetes will restart the container and it might cause internal errors.
	// Use a dedicated context so we can stop the health checker goroutine cleanly during shutdown
	healthCheckCtx, healthCheckCancel := context.WithCancel(context.Background())
	defer healthCheckCancel()

	threshold := *s.sseReadinessThreshold
	if threshold < 0 || threshold > 1 || math.IsNaN(threshold) {
		return fmt.Errorf("sse-readiness-threshold must be between 0.0 and 1.0, got %v", threshold)
	}
	sseReadinessLimit := int(math.Ceil(float64(*s.sseMaxConnections) * threshold))
	sseReadinessCheck := func() bool {
		current := streamDispatcher.ActiveConns()
		return current < sseReadinessLimit
	}
	healthChecker := health.NewGrpcChecker(
		health.WithTimeout(5*time.Second),
		health.WithCheck("metrics", metrics.Check),
		health.WithReadinessCheck("sse-connections", sseReadinessCheck),
	)
	go healthChecker.Run(healthCheckCtx)

	server := rpc.NewServer(service, *s.certPath, *s.keyPath,
		"api-gateway",
		rpc.WithPort(*s.port),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithService(healthChecker),
		rpc.WithHandler("/health", healthChecker), // Liveness probe
		rpc.WithHandler("/ready", healthChecker),  // Readiness probe
	)
	go server.Run()

	// Set up gRPC Gateway for API service
	grpcGatewayAddr := fmt.Sprintf(":%d", *s.grpcGatewayPort)
	grpcAddr := fmt.Sprintf("localhost:%d", *s.port)

	// Create a HandlerRegistrar adapter function that matches gateway.HandlerRegistrar signature
	gatewayHandler := func(ctx context.Context,
		mux *runtime.ServeMux,
		opts []grpc.DialOption,
	) error {
		return gwproto.RegisterGatewayHandlerFromEndpoint(ctx, mux, grpcAddr, opts)
	}

	apiGateway, err := gateway.NewGateway(
		grpcGatewayAddr,
		gateway.WithLogger(logger.Named("api-grpc-gateway")),
		gateway.WithMetrics(registerer),
		gateway.WithCertPath(*s.certPath),
		gateway.WithKeyPath(*s.keyPath),
		gateway.WithMethodMaxResponseBytes(getSegmentUsersMethod, maxGetSegmentUsersRESTResponseBytes),
	)
	if err != nil {
		return fmt.Errorf("failed to create API gateway: %w", err)
	}

	serverCtx, serverCtxCancel := context.WithCancel(context.Background())
	defer serverCtxCancel()
	if err := apiGateway.Start(serverCtx, gatewayHandler); err != nil {
		return fmt.Errorf("failed to start API gateway: %w", err)
	}

	restHealthChecker := health.NewRestChecker(
		api.Version, api.Service,
		health.WithTimeout(5*time.Second),
		health.WithCheck("metrics", metrics.Check),
		health.WithReadinessCheck("sse-connections", sseReadinessCheck),
	)
	go restHealthChecker.Run(healthCheckCtx)

	gatewayService := api.NewGatewayService(
		featureClient,
		accountClient,
		pushClient,
		goalPublisher,
		evaluationPublisher,
		metricsPublisher,
		accountStorage,
		redisV3Cache,
		streamDispatcher,
		*s.sseHeartbeatInterval,
		api.WithInMemoryCache(inMemoryCache),
		api.WithAPIKeyMemoryCacheTTL(*s.apiKeyMemoryCacheTTL),
		api.WithAPIKeyMemoryCacheEvictionInterval(*s.apiKeyMemoryCacheEvictionInterval),
		api.WithFeaturesMemoryCacheTTL(*s.featuresMemoryCacheTTL),
		api.WithSegmentUsersMemoryCacheTTL(*s.segmentUsersMemoryCacheTTL),
		api.WithFeatureFlagDiffGracePeriod(*s.featureFlagDiffGracePeriod),
		api.WithOldestEventTimestamp(*s.oldestEventTimestamp),
		api.WithFurthestEventTimestamp(*s.furthestEventTimestamp),
		api.WithLinkedEventPublisher(linkedEventPublisher),
		api.WithMetrics(registerer),
		api.WithLogger(logger),
	)

	httpServer := rest.NewServer(
		*s.certPath, *s.keyPath,
		rest.WithLogger(logger),
		rest.WithService(gatewayService),
		rest.WithService(restHealthChecker),
		rest.WithMetrics(registerer),
	)
	go httpServer.Run()

	defer func() {
		shutdownStartTime := time.Now()

		// Mark as unhealthy so readiness probes fail
		// This ensures Kubernetes readiness probe fails on next check,
		// preventing new traffic from being routed to this pod.
		healthChecker.Stop()
		restHealthChecker.Stop()

		// Stop the domain puller and delete the per-pod Pub/Sub subscription (or
		// Redis consumer groups) now, before the propagation sleep and long HTTP/gRPC
		// drain. Otherwise the subscription keeps receiving topic messages while no
		// consumer runs, and oldest_unacked_message_age ramps until ExpirationPolicy.
		// L1 cache TTL covers brief lack of invalidations during drain.
		stopInvalidator()

		// Wait for K8s endpoint propagation
		// This prevents "context deadline exceeded" errors during high traffic.
		time.Sleep(propagationDelay)

		// Close all active SSE connections so httpServer.Shutdown returns promptly.
		streamDispatcher.Shutdown()

		// Shutdown order matters due to dependencies:
		// 1. apiGateway/httpServer make gRPC calls to the backend server
		// 2. We MUST drain them BEFORE stopping the backend sever
		// 3. Otherwise their handlers hang waiting for a dead backend
		// We run apiGateway and httpServer in parallel since they don't depend on each other
		var wg sync.WaitGroup

		wg.Add(1)
		go func() {
			defer wg.Done()
			apiGateway.Stop(serverShutDownTimeout)
		}()

		wg.Add(1)
		go func() {
			defer wg.Done()
			httpServer.Stop(serverShutDownTimeout)
		}()

		// Wait for HTTP/REST traffic to fully drain
		wg.Wait()

		// Now it's safe to stop the gRPC server (no more HTTP→gRPC calls)
		server.Stop(grpcStopTimeout)
		if metricsPool, ok := service.(interface{ ShutdownMetricsPool() }); ok {
			metricsPool.ShutdownMetricsPool()
		}

		// Close clients
		// These are fast cleanup operations that can run asynchronously.
		go goalPublisher.Stop()
		go evaluationPublisher.Stop()
		for _, p := range []publisher.Publisher{
			linkedTopics.EvaluationDWH, linkedTopics.EvaluationOPS, linkedTopics.GoalDWH, linkedTopics.GoalOPS,
		} {
			if p != nil {
				go p.Stop()
			}
		}
		if metricsPublisher != nil {
			go metricsPublisher.Stop()
		}
		go featureClient.Close()
		go accountClient.Close()
		go pushClient.Close()
		go codeRefClient.Close()
		go auditLogClient.Close()
		go autoOpsClient.Close()
		go tagClient.Close()
		go teamClient.Close()
		go subscriptionClient.Close()
		go experimentClient.Close()
		go eventCounterClient.Close()
		go environmentClient.Close()
		go authClient.Close()
		go redisV3Client.Close()
		if mysqlClient != nil {
			go mysqlClient.Close()
		}
		if postgresClient != nil {
			go postgresClient.Close()
		}

		// Log total shutdown duration
		logger.Info("Graceful shutdown sequence completed",
			zap.Duration("total_elapsed", time.Since(shutdownStartTime)),
			zap.Duration("propagation_delay", propagationDelay),
			zap.Duration("server_shutdown_timeout", serverShutDownTimeout),
			zap.Duration("grpc_stop_timeout", grpcStopTimeout),
		)
	}()

	<-ctx.Done()
	return nil
}

// startCacheInvalidator subscribes to the cache-invalidation announcement
// topic and evicts L1 in-memory cache entries when feature flags, segments,
// or API keys are updated. After each eviction it forwards the event to the
// StreamDispatcher so active SSE connections compute patches from fresh data.
// Each pod uses a unique consumer group (based on hostname) so every pod
// receives every event.
//
// The L2 (Redis) cache is *not* evicted here — by the time the
// announcement arrives, the subscriber service has already refreshed L2
// from MySQL. Subsequent API requests therefore reload from a warm L2
// instead of fanning out to MySQL through the singleflight safety net,
// which eliminates the cache-miss thundering herd that previously
// followed every flag/segment/api-key change.
//
// It returns a cleanup function that deletes the pub/sub subscription or
// pub/sub consumer group on graceful shutdown.
func (s *server) startCacheInvalidator(
	ctx context.Context,
	pubsubClient factory.Client,
	dispatcher *stream.Dispatcher,
	inMemoryCache *cachev3.InMemoryCache,
	linkedEventPublisher *api.LinkedEventPublisher,
	topic string,
	logger *zap.Logger,
) (func(), error) {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		id, uuidErr := uuid.NewUUID()
		if uuidErr != nil {
			logger.Error("Failed to get hostname and generate UUID",
				zap.NamedError("uuidErr", uuidErr),
				zap.NamedError("hostnameErr", err),
			)
			return nil, fmt.Errorf("failed to generate unique subscription name: %w", uuidErr)
		}
		hostname = id.String()
		logger.Warn("Failed to get hostname, using generated ID",
			zap.String("generatedId", hostname),
			zap.NamedError("hostnameErr", err),
		)
	}
	subscription := fmt.Sprintf("api-cache-invalidator-%s", hostname)
	invalidationPuller, err := pubsubClient.CreatePuller(subscription, topic,
		puller.PullerOption{ExpirationPolicy: 24 * time.Hour},
	)
	if err != nil {
		logger.Error("Failed to create cache invalidation puller",
			zap.String("topic", topic),
			zap.Error(err),
		)
		return nil, err
	}
	rateLimitedPuller := puller.NewRateLimitedPuller(invalidationPuller, 1000)
	invalidator := api.NewCacheInvalidator(
		cachev3.NewFeaturesCache(inMemoryCache, 0),
		cachev3.NewSegmentUsersCache(inMemoryCache, 0),
		cachev3.NewEnvironmentAPIKeyCache(inMemoryCache, 0),
		cachev3.NewHoldoutGroupCache(inMemoryCache, 0),
		linkedEventPublisher,
		dispatcher,
		logger,
	)
	go func() {
		if err := rateLimitedPuller.Run(ctx); err != nil {
			// During graceful shutdown, cleanup() deletes the per-pod
			// subscription before the puller's in-flight StreamingPull
			// has noticed the context cancellation. Google Pub/Sub
			// returns NotFound on the open stream rather than Canceled,
			// so the puller's Run() exits with an error even though
			// nothing went wrong. Detect "we asked for this" via
			// ctx.Err() and downgrade to Debug so it doesn't trip
			// alerts on every pod rollover.
			if ctx.Err() != nil {
				logger.Debug("Cache invalidation puller stopped during shutdown",
					zap.Error(err),
				)
				return
			}
			logger.Error("Cache invalidation puller stopped", zap.Error(err))
		}
	}()
	go func() {
		if err := invalidator.Run(ctx, rateLimitedPuller.MessageCh()); err != nil {
			if ctx.Err() != nil {
				logger.Debug("Cache invalidator stopped during shutdown",
					zap.Error(err),
				)
				return
			}
			logger.Error("Cache invalidator stopped", zap.Error(err))
		}
	}()
	logger.Debug("Cache invalidator started",
		zap.String("hostname", hostname),
		zap.String("subscription", subscription),
		zap.String("topic", topic),
	)
	cleanup := func() {
		err := pubsubClient.DeleteSubscription(subscription, topic)
		if err != nil && status.Code(err) == codes.NotFound {
			// Subscription may already be removed (TTL, GCP GC). Idempotent cleanup.
			logger.Debug("Cache invalidator subscription already gone",
				zap.String("subscription", subscription),
				zap.String("topic", topic),
			)
			return
		}
		if err != nil {
			logger.Warn(
				"Failed to delete cache invalidator subscription; "+
					"manual cleanup or backend-specific TTL may be required",
				zap.String("subscription", subscription),
				zap.String("topic", topic),
				zap.Error(err),
			)
			return
		}
		logger.Debug("Deleted cache invalidator subscription",
			zap.String("subscription", subscription),
		)
	}
	return cleanup, nil
}

func (s *server) createMySQLClient(
	ctx context.Context,
	registerer metrics.Registerer,
	logger *zap.Logger,
) (mysql.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return mysql.NewClient(
		ctx,
		*s.mysqlUser, *s.mysqlPass, *s.mysqlHost,
		*s.mysqlPort,
		*s.mysqlDBName,
		mysql.WithLogger(logger),
		mysql.WithMetrics(registerer),
	)
}

func (s *server) createPostgresClient(
	ctx context.Context,
	registerer metrics.Registerer,
	logger *zap.Logger,
) (postgres.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return postgres.NewClient(
		ctx,
		*s.postgresUser, *s.postgresPass, *s.postgresHost,
		*s.postgresPort,
		*s.postgresDBName,
		postgres.WithSSL(postgres.SSLConfig{
			Mode:     *s.postgresSSLMode,
			RootCert: *s.postgresSSLRootCert,
			Cert:     *s.postgresSSLCert,
			Key:      *s.postgresSSLKey,
		}),
		postgres.WithLogger(logger),
		postgres.WithMetrics(registerer),
	)
}
