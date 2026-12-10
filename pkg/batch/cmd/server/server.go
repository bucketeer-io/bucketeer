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

package server

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"gopkg.in/alecthomas/kingpin.v2"

	acclient "github.com/bucketeer-io/bucketeer/v2/pkg/account/client"
	accstorage "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accountmysql "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mysql"
	accountpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/postgres"
	autoopsclient "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/api"
	btclient "github.com/bucketeer-io/bucketeer/v2/pkg/batch/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/autoarchive"
	cacher "github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/cacher"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/calculator"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/deleter"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/experiment"
	holdoutjob "github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/holdout"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/monthlysummary"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/notification"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/opsevent"
	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/rediscounter"
	scheduledflagchange "github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/scheduledflagchange"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cli"
	coderefstorage "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/storage"
	coderefmysql "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/storage/mysql"
	coderefpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/storage/postgres"
	environmentclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	environmentmysql "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2/mysql"
	environmentpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2/postgres"
	ecclient "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/stan"
	v2ecrs "github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/storage/v2"
	experimentcalcmysql "github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/storage/v2/mysql"
	experimentcalcpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/storage/v2/postgres"
	ftcacher "github.com/bucketeer-io/bucketeer/v2/pkg/feature/cacher"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	featuremysql "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mysql"
	featurepostgres "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/health"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	holdoutmysql "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mysql"
	holdoutpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/postgres"
	insightsstorage "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2"
	insightsmysql "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2/mysql"
	insightspostgres "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/locale"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	opsexecutor "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/batch/executor"
	v2os "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/storage/v2"
	opseventmysql "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/storage/v2/mysql"
	opseventpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/prometheus"
	pushclient "github.com/bucketeer-io/bucketeer/v2/pkg/push/client"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/gateway"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	subscriptionclient "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/client"
	subscriptionsender "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/sender"
	"github.com/bucketeer-io/bucketeer/v2/pkg/subscription/sender/notifier"
	tagstorage "github.com/bucketeer-io/bucketeer/v2/pkg/tag/storage"
	tagmysql "github.com/bucketeer-io/bucketeer/v2/pkg/tag/storage/mysql"
	tagpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/tag/storage/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	batchproto "github.com/bucketeer-io/bucketeer/v2/proto/batch"
)

const (
	command           = "server"
	clientDialTimeout = 30 * time.Second

	// Shutdown timing for graceful termination:
	// During normal operations (rolling updates, scale down), the pod gets the full
	// terminationGracePeriodSeconds (60s). During Spot VM preemption, kubelet enforces
	// a best-effort 15s limit. We optimize for the common case (normal operations).
	// See: https://cloud.google.com/kubernetes-engine/docs/concepts/spot-vms
	propagationDelay      = 15 * time.Second
	serverShutDownTimeout = 30 * time.Second
	grpcStopTimeout       = 5 * time.Second
)

type server struct {
	*kingpin.CmdClause
	// Common
	port                        *int
	grpcGatewayPort             *int
	project                     *string
	certPath                    *string
	keyPath                     *string
	serviceTokenPath            *string
	timezone                    *string
	refreshInterval             *time.Duration
	experimentLockTTL           *time.Duration
	webURL                      *string
	oauthPublicKeyPath          *string
	serviceTokenPublicKeyPath   *string
	serviceTokenNotBefore       *map[string]string
	legacyServiceTokenNotBefore *string
	oauthAudience               *string
	oauthIssuer                 *string
	stanHost                    *string
	stanPort                    *string
	stanModelID                 *string
	operationalDatabaseType     *string
	// MySQL
	mysqlUser        *string
	mysqlPass        *string
	mysqlHost        *string
	mysqlPort        *int
	mysqlDBName      *string
	mysqlDBOpenConns *int
	// PostgreSQL
	postgresUser        *string
	postgresPass        *string
	postgresHost        *string
	postgresPort        *int
	postgresDBName      *string
	postgresSSLMode     *string
	postgresSSLRootCert *string
	postgresSSLCert     *string
	postgresSSLKey      *string
	// gRPC service
	accountService              *string
	environmentService          *string
	experimentService           *string
	autoOpsService              *string
	eventCounterService         *string
	pushService                 *string
	featureService              *string
	subscriptionService         *string
	experimentCalculatorService *string
	batchService                *string
	// Persistent Redis
	persistentRedisServerName            *string
	persistentRedisAddr                  *string
	persistentRedisPoolMaxIdle           *int
	persistentRedisPoolMaxActive         *int
	persistentRedisMode                  *string
	persistentRedisDB                    *int
	persistentRedisTLSEnabled            *bool
	persistentRedisTLSCACert             *string
	persistentRedisTLSCert               *string
	persistentRedisTLSKey                *string
	persistentRedisTLSInsecureSkipVerify *bool
	// Non Persistent Redis
	nonPersistentRedisServerName            *string
	nonPersistentRedisAddr                  *string
	nonPersistentChildRedisAddresses        *[]string
	nonPersistentRedisPoolMaxIdle           *int
	nonPersistentRedisPoolMaxActive         *int
	nonPersistentRedisMode                  *string
	nonPersistentRedisDB                    *int
	nonPersistentRedisTLSEnabled            *bool
	nonPersistentRedisTLSCACert             *string
	nonPersistentRedisTLSCert               *string
	nonPersistentRedisTLSKey                *string
	nonPersistentRedisTLSInsecureSkipVerify *bool
	prometheusURL                           *string
	httpReadTimeout                         *time.Duration
	httpWriteTimeout                        *time.Duration
	httpIdleTimeout                         *time.Duration
}

func RegisterCommand(r cli.CommandRegistry, p cli.ParentCommand) cli.Command {
	cmd := p.Command(command, "Start batch server")
	server := &server{
		CmdClause:        cmd,
		port:             cmd.Flag("port", "Port to bind to.").Default("9090").Int(),
		grpcGatewayPort:  cmd.Flag("grpc-gateway-port", "Port to bind to for gRPC-gateway.").Default("9089").Int(),
		project:          cmd.Flag("project", "Google Cloud project name.").String(),
		certPath:         cmd.Flag("cert", "Path to TLS certificate.").Required().String(),
		keyPath:          cmd.Flag("key", "Path to TLS key.").Required().String(),
		serviceTokenPath: cmd.Flag("service-token", "Path to service token.").Required().String(),
		timezone:         cmd.Flag("timezone", "Time zone").Required().String(),
		refreshInterval: cmd.Flag(
			"refresh-interval",
			"Interval between refreshing target objects.",
		).Default("1m").Duration(),
		webURL: cmd.Flag("web-url", "Web console URL.").Required().String(),
		oauthPublicKeyPath: cmd.Flag(
			"oauth-public-key",
			"Path to public key used to verify oauth token.",
		).Required().String(),
		serviceTokenPublicKeyPath: cmd.Flag(
			"service-token-public-key",
			"Path to the public key used to verify service tokens, one or more PEM blocks. "+
				"The oauth public key is used without it.",
		).String(),
		serviceTokenNotBefore: cmd.Flag(
			"service-token-not-before",
			"Service name and RFC 3339 time, as name=time; service tokens of that service issued before it are rejected.",
		).StringMap(),
		legacyServiceTokenNotBefore: cmd.Flag(
			"legacy-service-token-not-before",
			"RFC 3339 time; service tokens without a service name issued before it are rejected.",
		).String(),
		oauthAudience: cmd.Flag(
			"oauth-audience",
			"The oauth audience registered in the token",
		).Required().String(),
		oauthIssuer: cmd.Flag("oauth-issuer", "The issuer url").Required().String(),
		stanHost:    cmd.Flag("stan-host", "httpstan host.").Default("localhost").String(),
		stanPort:    cmd.Flag("stan-port", "httpstan port.").Default("8080").String(),
		stanModelID: cmd.Flag("stan-model-id", "httpstan modelId.").Required().String(),
		operationalDatabaseType: cmd.Flag("storage-type", "Operational database type (mysql, postgres).").
			Default("mysql").String(),
		mysqlUser:        cmd.Flag("mysql-user", "MySQL user. Required when storage-type=mysql.").String(),
		mysqlPass:        cmd.Flag("mysql-pass", "MySQL password.").String(),
		mysqlHost:        cmd.Flag("mysql-host", "MySQL host. Required when storage-type=mysql.").String(),
		mysqlPort:        cmd.Flag("mysql-port", "MySQL port. Required when storage-type=mysql.").Int(),
		mysqlDBName:      cmd.Flag("mysql-db-name", "MySQL database name. Required when storage-type=mysql.").String(),
		mysqlDBOpenConns: cmd.Flag("mysql-db-open-conns", "MySQL max open connections (default 10).").Int(),
		postgresUser:     cmd.Flag("postgres-user", "PostgreSQL user.").String(),
		postgresPass:     cmd.Flag("postgres-pass", "PostgreSQL password.").String(),
		postgresHost:     cmd.Flag("postgres-host", "PostgreSQL host.").String(),
		postgresPort:     cmd.Flag("postgres-port", "PostgreSQL port.").Int(),
		postgresDBName:   cmd.Flag("postgres-db-name", "PostgreSQL database name.").String(),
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
		accountService: cmd.Flag(
			"account-service",
			"bucketeer-account-service address.",
		).Default("account:9090").String(),
		environmentService: cmd.Flag(
			"environment-service",
			"bucketeer-environment-service address.",
		).Default("environment:9090").String(),
		experimentService: cmd.Flag(
			"experiment-service",
			"bucketeer-experiment-service address.",
		).Default("experiment:9090").String(),
		autoOpsService: cmd.Flag(
			"auto-ops-service",
			"bucketeer-auto-ops-service address.",
		).Default("auto-ops:9090").String(),
		eventCounterService: cmd.Flag(
			"event-counter-service",
			"bucketeer-event-counter-service address.",
		).Default("event-counter-server:9090").String(),
		pushService: cmd.Flag(
			"push-service",
			"bucketeer-push-service address.",
		).Default("push:9090").String(),
		featureService: cmd.Flag(
			"feature-service",
			"bucketeer-feature-service address.",
		).Default("feature:9090").String(),
		subscriptionService: cmd.Flag(
			"subscription-service",
			"bucketeer-subscription-service address.",
		).Default("subscription:9090").String(),
		experimentCalculatorService: cmd.Flag(
			"experiment-calculator-service",
			"bucketeer-experiment-calculator-service address.",
		).Default("experiment-calculator:9090").String(),
		batchService: cmd.Flag(
			"batch-service",
			"bucketeer-batch-service address.",
		).Default("localhost:9001").String(),
		persistentRedisServerName: cmd.Flag(
			"persistent-redis-server-name",
			"Name of the persistent redis.",
		).Required().String(),
		persistentRedisAddr: cmd.Flag(
			"persistent-redis-addr",
			"Address of the persistent redis.",
		).Required().String(),
		persistentRedisPoolMaxIdle: cmd.Flag(
			"persistent-redis-pool-max-idle",
			"Maximum number of idle in the persistent redis connections pool.",
		).Default("5").Int(),
		persistentRedisPoolMaxActive: cmd.Flag(
			"persistent-redis-pool-max-active",
			"Maximum number of connections allocated by the persistent redis connections pool at a given time.",
		).Default("10").Int(),
		persistentRedisMode: cmd.Flag("persistent-redis-mode",
			"Persistent Redis client mode: cluster, standalone, or auto.",
		).Default("auto").String(),
		persistentRedisDB: cmd.Flag("persistent-redis-db",
			"Persistent Redis logical database index to select. Ignored in cluster mode.",
		).Default("0").Int(),
		persistentRedisTLSEnabled: cmd.Flag(
			"persistent-redis-tls-enabled",
			"Enable TLS when connecting to the persistent Redis server.",
		).Default("false").Bool(),
		persistentRedisTLSCACert: cmd.Flag(
			"persistent-redis-tls-ca-cert",
			"Path to the persistent Redis TLS CA certificate file. Uses the system CA pool if unset.",
		).String(),
		persistentRedisTLSCert: cmd.Flag(
			"persistent-redis-tls-cert",
			"Path to the persistent Redis TLS client certificate file (for mutual TLS).",
		).String(),
		persistentRedisTLSKey: cmd.Flag(
			"persistent-redis-tls-key",
			"Path to the persistent Redis TLS client private key file (for mutual TLS).",
		).String(),
		persistentRedisTLSInsecureSkipVerify: cmd.Flag(
			"persistent-redis-tls-insecure-skip-verify",
			"Skip persistent Redis server certificate verification. Not recommended for production.",
		).Default("false").Bool(),
		nonPersistentRedisServerName: cmd.Flag(
			"non-persistent-redis-server-name",
			"Name of the non-persistent redis.",
		).Required().String(),
		nonPersistentRedisAddr: cmd.Flag(
			"non-persistent-redis-addr",
			"Address of the non-persistent redis.",
		).Required().String(),
		nonPersistentRedisPoolMaxIdle: cmd.Flag(
			"non-persistent-redis-pool-max-idle",
			"Maximum number of idle in the non-persistent redis connections pool.",
		).Default("5").Int(),
		nonPersistentRedisPoolMaxActive: cmd.Flag(
			"non-persistent-redis-pool-max-active",
			"Maximum number of connections allocated by the non-persistent redis connections pool at a given time.",
		).Default("10").Int(),
		nonPersistentRedisMode: cmd.Flag("non-persistent-redis-mode",
			"Non-persistent Redis client mode: cluster, standalone, or auto.",
		).Default("auto").String(),
		nonPersistentRedisDB: cmd.Flag("non-persistent-redis-db",
			"Non-persistent Redis logical database index to select. Ignored in cluster mode.",
		).Default("0").Int(),
		nonPersistentRedisTLSEnabled: cmd.Flag(
			"non-persistent-redis-tls-enabled",
			"Enable TLS when connecting to the non-persistent Redis server.",
		).Default("false").Bool(),
		nonPersistentRedisTLSCACert: cmd.Flag(
			"non-persistent-redis-tls-ca-cert",
			"Path to the non-persistent Redis TLS CA certificate file. Uses the system CA pool if unset.",
		).String(),
		nonPersistentRedisTLSCert: cmd.Flag(
			"non-persistent-redis-tls-cert",
			"Path to the non-persistent Redis TLS client certificate file (for mutual TLS).",
		).String(),
		nonPersistentRedisTLSKey: cmd.Flag(
			"non-persistent-redis-tls-key",
			"Path to the non-persistent Redis TLS client private key file (for mutual TLS).",
		).String(),
		nonPersistentRedisTLSInsecureSkipVerify: cmd.Flag(
			"non-persistent-redis-tls-insecure-skip-verify",
			"Skip non-persistent Redis server certificate verification. Not recommended for production.",
		).Default("false").Bool(),
		nonPersistentChildRedisAddresses: cmd.Flag(
			"non-persistent-child-redis-addresses",
			"A list of non-persistent child Redis addresses.",
		).Strings(),
		experimentLockTTL: cmd.Flag("experiment-lock-ttl",
			"The ttl for experiment calculator lock").
			Default("10m").Duration(),
		prometheusURL: cmd.Flag("prometheus-url",
			"Prometheus server URL for querying metrics.").
			Default("").String(),
		httpReadTimeout: cmd.Flag("http-read-timeout",
			"Read timeout for HTTP servers (rpc.Server and gRPC Gateway).").
			Default("30s").Duration(),
		httpWriteTimeout: cmd.Flag("http-write-timeout",
			"Write timeout for HTTP servers (rpc.Server and gRPC Gateway).").
			Default("1h").Duration(),
		httpIdleTimeout: cmd.Flag("http-idle-timeout",
			"Idle timeout for HTTP servers (rpc.Server and gRPC Gateway).").
			Default("60s").Duration(),
	}
	r.RegisterCommand(server)
	return server
}

func (s *server) Run(ctx context.Context, metrics metrics.Metrics, logger *zap.Logger) error {
	*s.serviceTokenPath = s.insertTelepresenceMountRoot(*s.serviceTokenPath)
	*s.keyPath = s.insertTelepresenceMountRoot(*s.keyPath)
	*s.certPath = s.insertTelepresenceMountRoot(*s.certPath)

	registerer := metrics.DefaultRegisterer()
	jobs.RegisterMetrics(registerer)
	ftcacher.RegisterMetrics(registerer)
	cachev3.RegisterMetrics(registerer)

	verifierOpts, err := token.ServiceTokenVerifierOptions(
		*s.serviceTokenPublicKeyPath,
		*s.serviceTokenNotBefore,
		*s.legacyServiceTokenNotBefore,
	)
	if err != nil {
		return err
	}
	verifier, err := token.NewVerifier(*s.oauthPublicKeyPath, *s.oauthIssuer, *s.oauthAudience, verifierOpts...)
	if err != nil {
		return err
	}

	var mysqlClient mysql.Client
	var accountStorage accstorage.AccountStorage
	var featureStorage v2fs.FeatureStorage
	var segmentStorage v2fs.SegmentStorage
	var tagStorage tagstorage.TagStorage
	var envStorage v2es.EnvironmentStorage
	var opsCountStorage v2os.OpsCountStorage
	var codeRefStorage coderefstorage.CodeReferenceStorage
	var experimentResultStorage v2ecrs.ExperimentResultStorage
	var monthlySummaryStorage insightsstorage.MonthlySummaryStorage
	var scheduledFlagChangeStorage v2fs.ScheduledFlagChangeStorage
	var holdoutStorage v2hs.HoldoutStorage
	if *s.operationalDatabaseType == "postgres" {
		if *s.postgresUser == "" || *s.postgresHost == "" || *s.postgresDBName == "" {
			return fmt.Errorf("postgres-user, postgres-host, and postgres-db-name are required when storage-type=postgres")
		}
		postgresClient, err := s.createPostgresClient(ctx, registerer, logger)
		if err != nil {
			return err
		}
		defer postgresClient.Close()
		accountStorage = accountpostgres.NewAccountStorage(postgresClient)
		featureStorage = featurepostgres.NewFeatureStorage(postgresClient)
		segmentStorage = featurepostgres.NewSegmentStorage(postgresClient)
		tagStorage = tagpostgres.NewTagStorage(postgresClient)
		envStorage = environmentpostgres.NewEnvironmentStorage(postgresClient)
		opsCountStorage = opseventpostgres.NewOpsCountStorage(postgresClient)
		codeRefStorage = coderefpostgres.NewCodeReferenceStorage(postgresClient)
		experimentResultStorage = experimentcalcpostgres.NewExperimentResultStorage(postgresClient)
		monthlySummaryStorage = insightspostgres.NewMonthlySummaryStorage(postgresClient)
		scheduledFlagChangeStorage = featurepostgres.NewScheduledFlagChangeStorage(postgresClient)
		holdoutStorage = holdoutpostgres.NewHoldoutStorage(postgresClient)
	} else {
		if *s.mysqlUser == "" || *s.mysqlHost == "" || *s.mysqlPort == 0 || *s.mysqlDBName == "" {
			return fmt.Errorf("mysql-user, mysql-host, mysql-port, and mysql-db-name are required when storage-type=mysql")
		}
		mysqlClient, err = s.createMySQLClient(ctx, registerer, logger)
		if err != nil {
			return err
		}
		accountStorage = accountmysql.NewAccountStorage(mysqlClient)
		featureStorage = featuremysql.NewFeatureStorage(mysqlClient)
		segmentStorage = featuremysql.NewSegmentStorage(mysqlClient)
		tagStorage = tagmysql.NewTagStorage(mysqlClient)
		envStorage = environmentmysql.NewEnvironmentStorage(mysqlClient)
		opsCountStorage = opseventmysql.NewOpsCountStorage(mysqlClient)
		codeRefStorage = coderefmysql.NewCodeReferenceStorage(mysqlClient)
		experimentResultStorage = experimentcalcmysql.NewExperimentResultStorage(mysqlClient)
		monthlySummaryStorage = insightsmysql.NewMonthlySummaryStorage(mysqlClient)
		scheduledFlagChangeStorage = featuremysql.NewScheduledFlagChangeStorage(mysqlClient)
		holdoutStorage = holdoutmysql.NewHoldoutStorage(mysqlClient)
	}

	creds, err := client.NewPerRPCCredentials(*s.serviceTokenPath)
	if err != nil {
		return err
	}

	accountClient, err := acclient.NewClient(*s.accountService, *s.certPath,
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

	eventCounterClient, err := ecclient.NewClient(*s.eventCounterService, *s.certPath,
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

	autoOpsExecutor := opsexecutor.NewAutoOpsExecutor(
		autoOpsClient,
		opsexecutor.WithLogger(logger),
	)

	progressiveRolloutExecutor := opsexecutor.NewProgressiveRolloutExecutor(
		autoOpsClient,
		opsexecutor.WithLogger(logger),
	)

	slackNotifier := notifier.NewSlackNotifier(*s.webURL)

	notificationSender := subscriptionsender.NewSender(
		subscriptionClient,
		[]notifier.Notifier{slackNotifier},
		subscriptionsender.WithMetrics(registerer),
		subscriptionsender.WithLogger(logger),
	)

	location, err := locale.GetLocation(*s.timezone)
	if err != nil {
		return err
	}

	persistentRedisClient, err := redisv3.NewClient(
		*s.persistentRedisAddr,
		redisv3.WithPoolSize(*s.persistentRedisPoolMaxActive),
		redisv3.WithMinIdleConns(*s.persistentRedisPoolMaxIdle),
		redisv3.WithServerName(*s.persistentRedisServerName),
		redisv3.WithRedisMode(redisv3.RedisMode(*s.persistentRedisMode)),
		redisv3.WithDB(*s.persistentRedisDB),
		redisv3.WithTLS(redisv3.TLSConfig{
			Enabled:            *s.persistentRedisTLSEnabled,
			CACert:             *s.persistentRedisTLSCACert,
			Cert:               *s.persistentRedisTLSCert,
			Key:                *s.persistentRedisTLSKey,
			InsecureSkipVerify: *s.persistentRedisTLSInsecureSkipVerify,
		}),
		redisv3.WithMetrics(registerer),
		redisv3.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	nonPersistentRedisTLS := redisv3.TLSConfig{
		Enabled:            *s.nonPersistentRedisTLSEnabled,
		CACert:             *s.nonPersistentRedisTLSCACert,
		Cert:               *s.nonPersistentRedisTLSCert,
		Key:                *s.nonPersistentRedisTLSKey,
		InsecureSkipVerify: *s.nonPersistentRedisTLSInsecureSkipVerify,
	}

	nonPersistentRedisClient, err := redisv3.NewClient(
		*s.nonPersistentRedisAddr,
		redisv3.WithPoolSize(*s.nonPersistentRedisPoolMaxActive),
		redisv3.WithMinIdleConns(*s.nonPersistentRedisPoolMaxIdle),
		redisv3.WithServerName(*s.nonPersistentRedisServerName),
		redisv3.WithRedisMode(redisv3.RedisMode(*s.nonPersistentRedisMode)),
		redisv3.WithDB(*s.nonPersistentRedisDB),
		redisv3.WithTLS(nonPersistentRedisTLS),
		redisv3.WithMetrics(registerer),
		redisv3.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	// This slice contains all Redis instance caches
	nonPersistentRedisCaches := make(
		[]cache.MultiGetCache,
		0,
		len(*s.nonPersistentChildRedisAddresses),
	)
	// Append the main Redis instance
	nonPersistentRedisCaches = append(
		nonPersistentRedisCaches,
		cachev3.NewRedisCache(nonPersistentRedisClient),
	)
	// Initialize all the child Redis clients
	childRedisClients := make([]redisv3.Client, 0, len(*s.nonPersistentChildRedisAddresses))
	for _, address := range *s.nonPersistentChildRedisAddresses {
		// We use the same options used for the main non-persistent Redis, besides the name
		client, err := redisv3.NewClient(
			address,
			redisv3.WithPoolSize(*s.nonPersistentRedisPoolMaxActive),
			redisv3.WithMinIdleConns(*s.nonPersistentRedisPoolMaxIdle),
			redisv3.WithServerName(s.getRedisHostname(address)),
			redisv3.WithRedisMode(redisv3.RedisMode(*s.nonPersistentRedisMode)),
			redisv3.WithDB(*s.nonPersistentRedisDB),
			redisv3.WithTLS(nonPersistentRedisTLS),
			redisv3.WithMetrics(registerer),
			redisv3.WithLogger(logger),
		)
		if err != nil {
			return err
		}
		childRedisClients = append(childRedisClients, client)
		nonPersistentRedisCaches = append(nonPersistentRedisCaches, cachev3.NewRedisCache(client))
	}

	// batchClient
	batchClient, err := btclient.NewClient(*s.batchService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(clientDialTimeout),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}

	var promClient prometheus.Client
	if *s.prometheusURL != "" {
		promClient, err = prometheus.NewClient(*s.prometheusURL, prometheus.WithLogger(logger))
		if err != nil {
			logger.Error("Failed to create Prometheus client",
				zap.String("url", *s.prometheusURL),
				zap.Error(err),
			)
			return err
		}
	}

	service := api.NewBatchService(
		experiment.NewExperimentStatusUpdater(
			environmentClient,
			experimentClient,
			jobs.WithLogger(logger),
		),
		notification.NewExperimentRunningWatcher(
			environmentClient,
			experimentClient,
			notificationSender,
			jobs.WithTimeout(1*time.Minute),
			jobs.WithLogger(logger),
		),
		notification.NewFeatureStaleWatcher(
			environmentClient,
			featureClient,
			notificationSender,
			jobs.WithTimeout(1*time.Minute),
			jobs.WithLogger(logger),
		),
		opsevent.NewDatetimeWatcher(
			environmentClient,
			autoOpsClient,
			autoOpsExecutor,
			ftcacher.NewFeatureFlagCacher(featureStorage, nonPersistentRedisCaches, logger),
			jobs.WithTimeout(5*time.Minute),
			jobs.WithLogger(logger),
		),
		opsevent.NewEventCountWatcher(
			opsCountStorage,
			environmentClient,
			autoOpsClient,
			eventCounterClient,
			featureClient,
			autoOpsExecutor,
			ftcacher.NewFeatureFlagCacher(featureStorage, nonPersistentRedisCaches, logger),
			jobs.WithTimeout(5*time.Minute),
			jobs.WithLogger(logger),
		),
		opsevent.NewProgressiveRolloutWatcher(
			environmentClient,
			autoOpsClient,
			progressiveRolloutExecutor,
			ftcacher.NewFeatureFlagCacher(featureStorage, nonPersistentRedisCaches, logger),
			jobs.WithTimeout(5*time.Minute),
			jobs.WithLogger(logger),
		),
		rediscounter.NewRedisCounterDeleter(
			cachev3.NewRedisCache(persistentRedisClient),
			environmentClient,
			// Keep the default 30-day retention for the hourly ec/uc keys.
			// The shrink to ~25h happens operationally after the daily tier
			// fully covers every supported range.
			nil,
			jobs.WithTimeout(5*time.Minute),
			jobs.WithLogger(logger),
		),
		calculator.NewExperimentCalculate(
			stan.NewStan(*s.stanHost, *s.stanPort, registerer, logger),
			*s.stanModelID,
			environmentClient,
			experimentClient,
			eventCounterClient,
			featureClient,
			experimentResultStorage,
			calculator.NewExperimentLock(nonPersistentRedisClient, *s.experimentLockTTL),
			location,
			jobs.WithTimeout(30*time.Minute),
			jobs.WithLogger(logger),
			jobs.WithMetrics(registerer),
		),
		cacher.NewFeatureFlagCacher(
			featureStorage,
			nonPersistentRedisCaches,
			jobs.WithLogger(logger),
		),
		cacher.NewSegmentUserCacher(
			segmentStorage,
			nonPersistentRedisCaches,
			jobs.WithLogger(logger),
		),
		cacher.NewAPIKeyCacher(
			accountStorage,
			nonPersistentRedisCaches,
			jobs.WithLogger(logger),
		),
		cacher.NewExperimentCacher(
			environmentClient,
			experimentClient,
			nonPersistentRedisCaches,
			jobs.WithLogger(logger),
		),
		cacher.NewAutoOpsRulesCacher(
			environmentClient,
			autoOpsClient,
			// Because the event-perister-ops uses persistent redis
			// We must use the same instance for caching.
			cachev3.NewRedisCache(persistentRedisClient),
			jobs.WithLogger(logger),
		),
		deleter.NewTagDeleter(
			tagStorage,
			featureStorage,
			jobs.WithTimeout(5*time.Minute),
			jobs.WithLogger(logger),
		),
		autoarchive.NewFeatureAutoArchiver(
			envStorage,
			featureStorage,
			codeRefStorage,
			featureClient,
			jobs.WithTimeout(10*time.Minute),
			jobs.WithLogger(logger),
		),
		scheduledflagchange.NewScheduledFlagChangeExecutor(
			scheduledFlagChangeStorage,
			featureClient,
			jobs.WithTimeout(50*time.Second),
			jobs.WithLogger(logger),
		),
		monthlysummary.NewMonthlySummarizer(
			environmentClient,
			cachev3.NewMAUCache(cachev3.NewRedisCache(persistentRedisClient)),
			monthlySummaryStorage,
			promClient,
			jobs.WithLogger(logger),
		),
		rediscounter.NewEvaluationDailyCountBackfiller(
			cachev3.NewRedisCache(persistentRedisClient),
			environmentClient,
			// Just under the 3600s envoy route / curl limits on the manual
			// trigger path, so the job's own deadline is always the one that
			// fires (and leaves the cutover marker untouched).
			jobs.WithTimeout(55*time.Minute),
			jobs.WithLogger(logger),
		),
		holdoutjob.NewHoldoutGroupStatusUpdater(
			environmentClient,
			featureClient,
			jobs.WithLogger(logger),
		),
		cacher.NewHoldoutGroupCacher(
			environmentClient,
			holdoutStorage,
			nonPersistentRedisCaches,
			jobs.WithLogger(logger),
		),
		holdoutjob.NewHoldoutSegmentSnapshotDeleter(
			holdoutStorage,
			jobs.WithTimeout(5*time.Minute),
			jobs.WithLogger(logger),
		),
		logger,
	)

	// Use a dedicated context so we can stop the health checker goroutine cleanly during shutdown
	healthCheckCtx, healthCheckCancel := context.WithCancel(context.Background())
	defer healthCheckCancel()

	healthChecker := health.NewGrpcChecker(
		health.WithTimeout(time.Second),
		health.WithCheck("metrics", metrics.Check),
		health.WithCheck("persistent-redis", persistentRedisClient.Check),
		health.WithCheck("non-persistent-redis", nonPersistentRedisClient.Check),
	)
	go healthChecker.Run(healthCheckCtx)

	server := rpc.NewServer(service, *s.certPath, *s.keyPath,
		"batch-server",
		rpc.WithVerifier(verifier),
		rpc.WithPort(*s.port),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithService(healthChecker),
		rpc.WithHandler("/health", healthChecker), // Liveness probe
		rpc.WithHandler("/ready", healthChecker),  // Readiness probe
		rpc.WithTimeouts(*s.httpReadTimeout, *s.httpWriteTimeout, *s.httpIdleTimeout),
	)
	go server.Run()

	// Setup gRPC Gateway for batch service
	grpcGatewayAddr := fmt.Sprintf(":%d", *s.grpcGatewayPort)
	grpcAddr := fmt.Sprintf("localhost:%d", *s.port)

	// Create a HandlerRegistrar adapter function that matches gateway.HandlerRegistrar signature
	batchHandler := func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
		return batchproto.RegisterBatchServiceHandlerFromEndpoint(ctx, mux, grpcAddr, opts)
	}

	batchGateway, err := gateway.NewGateway(
		grpcGatewayAddr,
		gateway.WithLogger(logger.Named("batch-grpc-gateway")),
		gateway.WithMetrics(registerer),
		gateway.WithCertPath(*s.certPath),
		gateway.WithKeyPath(*s.keyPath),
		gateway.WithHTTPTimeouts(*s.httpReadTimeout, *s.httpWriteTimeout, *s.httpIdleTimeout),
	)
	if err != nil {
		return fmt.Errorf("failed to create batch gateway: %w", err)
	}

	batchCtx, batchCancel := context.WithCancel(context.Background())
	defer batchCancel()
	if err := batchGateway.Start(batchCtx, batchHandler); err != nil {
		return fmt.Errorf("failed to start batch gateway: %w", err)
	}

	defer func() {
		shutdownStartTime := time.Now()

		// Mark as unhealthy so readiness probes fail
		// This ensures Kubernetes readiness probe fails on next check,
		// preventing new traffic from being routed to this pod.
		healthChecker.Stop()

		// Wait for K8s endpoint propagation
		// This prevents "context deadline exceeded" errors during high traffic.
		time.Sleep(propagationDelay)

		// Gracefully stop gRPC Gateway (calls the gRPC server internally)
		batchGateway.Stop(serverShutDownTimeout)

		// Stop gRPC server (only pure gRPC connections remain)
		server.Stop(grpcStopTimeout)

		// Close clients
		// These are fast cleanup operations that can run asynchronously.
		go accountClient.Close()
		go subscriptionClient.Close()
		go experimentClient.Close()
		go environmentClient.Close()
		go eventCounterClient.Close()
		go pushClient.Close()
		go featureClient.Close()
		go autoOpsClient.Close()
		go batchClient.Close()
		if mysqlClient != nil {
			go mysqlClient.Close()
		}
		go persistentRedisClient.Close()
		go nonPersistentRedisClient.Close()
		for _, client := range childRedisClients {
			go client.Close()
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

func (s *server) createMySQLClient(
	ctx context.Context,
	registerer metrics.Registerer,
	logger *zap.Logger,
) (mysql.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	opts := []mysql.Option{
		mysql.WithLogger(logger),
		mysql.WithMetrics(registerer),
	}
	if *s.mysqlDBOpenConns > 0 {
		opts = append(opts, mysql.WithMaxOpenConns(*s.mysqlDBOpenConns))
	}
	return mysql.NewClient(
		ctx,
		*s.mysqlUser, *s.mysqlPass, *s.mysqlHost,
		*s.mysqlPort,
		*s.mysqlDBName,
		opts...,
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

func (s *server) insertTelepresenceMountRoot(path string) string {
	volumeRoot := os.Getenv("TELEPRESENCE_ROOT")
	if volumeRoot == "" {
		return path
	}
	return volumeRoot + path
}

func (s *server) getRedisHostname(redisAddress string) string {
	address := strings.Split(redisAddress, ":")
	if len(address) == 0 {
		return redisAddress
	}
	return address[0]
}
