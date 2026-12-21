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
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"sync"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"go.uber.org/zap"
	"google.golang.org/grpc"
	"gopkg.in/alecthomas/kingpin.v2"
	"gopkg.in/yaml.v2"

	accountapi "github.com/bucketeer-io/bucketeer/v2/pkg/account/api"
	accountclient "github.com/bucketeer-io/bucketeer/v2/pkg/account/client"
	v2as "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	accountmysql "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/mysql"
	accountpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2/postgres"
	aichatapi "github.com/bucketeer-io/bucketeer/v2/pkg/aichat/api"
	aichatllm "github.com/bucketeer-io/bucketeer/v2/pkg/aichat/llm"
	aichatrag "github.com/bucketeer-io/bucketeer/v2/pkg/aichat/rag"
	aichatratelimit "github.com/bucketeer-io/bucketeer/v2/pkg/aichat/ratelimit"
	auditlogapi "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/api"
	v2als "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/storage/v2"
	auditlogmysql "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/storage/v2/mysql"
	auditlogpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/auditlog/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/auth"
	authapi "github.com/bucketeer-io/bucketeer/v2/pkg/auth/api"
	authclient "github.com/bucketeer-io/bucketeer/v2/pkg/auth/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/authz"
	autoopsapi "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/api"
	autoopsclient "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/client"
	v2aos "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2"
	autoopsmysql "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2/mysql"
	autoopspostgres "github.com/bucketeer-io/bucketeer/v2/pkg/autoops/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/cli"
	coderefapi "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/api"
	coderefstorage "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/storage"
	coderefmysql "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/storage/mysql"
	coderefpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/coderef/storage/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/encryption"
	environmentapi "github.com/bucketeer-io/bucketeer/v2/pkg/environment/api"
	environmentclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2"
	environmentmysql "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2/mysql"
	environmentpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/environment/storage/v2/postgres"
	eventcounterapi "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/api"
	dwhdatabase "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	dwhbigquery "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database/bigquery"
	dwhmysql "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database/mysql"
	dwhpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database/postgres"
	v2er "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/operational_database"
	eventcountermysql "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/operational_database/mysql"
	eventcounterpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/operational_database/postgres"
	experimentapi "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/api"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	experimentstopper "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/stopper"
	v2exs "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	experimentmysql "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/mysql"
	experimentpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2/postgres"
	featureapi "github.com/bucketeer-io/bucketeer/v2/pkg/feature/api"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	featuremysql "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/mysql"
	featurepostgres "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/health"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	holdoutmysql "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mysql"
	holdoutpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/postgres"
	insightsapi "github.com/bucketeer-io/bucketeer/v2/pkg/insights/api"
	insightsstorage "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2"
	insightsmysql "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2/mysql"
	insightspostgres "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/locale"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	notificationapi "github.com/bucketeer-io/bucketeer/v2/pkg/notification/api"
	notificationstorage "github.com/bucketeer-io/bucketeer/v2/pkg/notification/storage"
	notificationmysql "github.com/bucketeer-io/bucketeer/v2/pkg/notification/storage/mysql"
	notificationpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/notification/storage/postgres"
	v2os "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/storage/v2"
	opseventmysql "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/storage/v2/mysql"
	opseventpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/opsevent/storage/v2/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/prometheus"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/factory"
	"github.com/bucketeer-io/bucketeer/v2/pkg/pubsub/publisher"
	pushapi "github.com/bucketeer-io/bucketeer/v2/pkg/push/api"
	v2ps "github.com/bucketeer-io/bucketeer/v2/pkg/push/storage/v2"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rest"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/rpc/client"
	gatewayapi "github.com/bucketeer-io/bucketeer/v2/pkg/rpc/gateway"
	bqquerier "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/bigquery/querier"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/database"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	subscriptionapi "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/api"
	v2ns "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/storage/v2"
	subscriptionmysql "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/storage/v2/mysql"
	subscriptionpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/subscription/storage/v2/postgres"
	tagapi "github.com/bucketeer-io/bucketeer/v2/pkg/tag/api"
	tagstorage "github.com/bucketeer-io/bucketeer/v2/pkg/tag/storage"
	tagmysql "github.com/bucketeer-io/bucketeer/v2/pkg/tag/storage/mysql"
	tagpostgres "github.com/bucketeer-io/bucketeer/v2/pkg/tag/storage/postgres"
	teamapi "github.com/bucketeer-io/bucketeer/v2/pkg/team/api"
	teamstorage "github.com/bucketeer-io/bucketeer/v2/pkg/team/storage"
	teammysql "github.com/bucketeer-io/bucketeer/v2/pkg/team/storage/mysql"
	teampostgres "github.com/bucketeer-io/bucketeer/v2/pkg/team/storage/postgres"
	"github.com/bucketeer-io/bucketeer/v2/pkg/token"
	accountproto "github.com/bucketeer-io/bucketeer/v2/proto/account"
	aichatproto "github.com/bucketeer-io/bucketeer/v2/proto/aichat"
	auditlogproto "github.com/bucketeer-io/bucketeer/v2/proto/auditlog"
	authproto "github.com/bucketeer-io/bucketeer/v2/proto/auth"
	autoopsproto "github.com/bucketeer-io/bucketeer/v2/proto/autoops"
	coderefproto "github.com/bucketeer-io/bucketeer/v2/proto/coderef"
	environmentproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
	eventcounterproto "github.com/bucketeer-io/bucketeer/v2/proto/eventcounter"
	experimentproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
	insightsproto "github.com/bucketeer-io/bucketeer/v2/proto/insights"
	notificationproto "github.com/bucketeer-io/bucketeer/v2/proto/notification"
	pushproto "github.com/bucketeer-io/bucketeer/v2/proto/push"
	subscriptionproto "github.com/bucketeer-io/bucketeer/v2/proto/subscription"
	tagproto "github.com/bucketeer-io/bucketeer/v2/proto/tag"
	teamproto "github.com/bucketeer-io/bucketeer/v2/proto/team"
)

const (
	command                       = "server"
	gcp                           = "gcp"
	featureFlagTriggerWebhookPath = "webhook/triggers"
	healthCheckTimeout            = 1 * time.Second
	clientDialTimeout             = 30 * time.Second

	// Shutdown timing for graceful termination:
	// During normal operations (rolling updates, scale down), the pod gets the full
	// terminationGracePeriodSeconds (60s). During Spot VM preemption, kubelet enforces
	// a best-effort 15s limit. We optimize for the common case (normal operations).
	// See: https://cloud.google.com/kubernetes-engine/docs/concepts/spot-vms
	propagationDelay      = 15 * time.Second
	serverShutDownTimeout = 30 * time.Second
	grpcStopTimeout       = 5 * time.Second
)

// GracefulStopper defines the interface for components that support graceful shutdown.
type GracefulStopper interface {
	Stop(timeout time.Duration)
}

type server struct {
	*kingpin.CmdClause
	port                                    *int
	project                                 *string
	isDemoSiteEnabled                       *bool
	isDataDeletionEnabled                   *bool
	isAuditLogDeletionEnabled               *bool
	timezone                                *string
	authzShadowSampleRate                   *float64
	certPath                                *string
	keyPath                                 *string
	serviceTokenPath                        *string
	operationalDatabaseType                 *string
	mysqlUser                               *string
	mysqlPass                               *string
	mysqlHost                               *string
	mysqlPort                               *int
	mysqlDBName                             *string
	postgresUser                            *string
	postgresPass                            *string
	postgresHost                            *string
	postgresPort                            *int
	postgresDBName                          *string
	postgresSSLMode                         *string
	postgresSSLRootCert                     *string
	postgresSSLCert                         *string
	postgresSSLKey                          *string
	persistentRedisServerName               *string
	persistentRedisAddr                     *string
	persistentRedisPoolMaxIdle              *int
	persistentRedisPoolMaxActive            *int
	persistentRedisMode                     *string
	persistentRedisDB                       *int
	persistentRedisTLSEnabled               *bool
	persistentRedisTLSCACert                *string
	persistentRedisTLSCert                  *string
	persistentRedisTLSKey                   *string
	persistentRedisTLSInsecureSkipVerify    *bool
	nonPersistentRedisServerName            *string
	nonPersistentRedisAddr                  *string
	nonPersistentRedisPoolMaxIdle           *int
	nonPersistentRedisPoolMaxActive         *int
	nonPersistentRedisMode                  *string
	nonPersistentRedisDB                    *int
	nonPersistentRedisTLSEnabled            *bool
	nonPersistentRedisTLSCACert             *string
	nonPersistentRedisTLSCert               *string
	nonPersistentRedisTLSKey                *string
	nonPersistentRedisTLSInsecureSkipVerify *bool
	bigQueryDataSet                         *string
	bigQueryDataLocation                    *string
	domainTopic                             *string
	bulkSegmentUsersReceivedTopic           *string
	accountServicePort                      *int
	authServicePort                         *int
	auditLogServicePort                     *int
	autoOpsServicePort                      *int
	environmentServicePort                  *int
	eventCounterServicePort                 *int
	experimentServicePort                   *int
	featureServicePort                      *int
	subscriptionServicePort                 *int
	pushServicePort                         *int
	dashboardServicePort                    *int
	tagServicePort                          *int
	codeReferenceServicePort                *int
	teamServicePort                         *int
	insightsServicePort                     *int
	notificationServicePort                 *int
	prometheusURL                           *string
	webGrpcGatewayPort                      *int
	accountService                          *string
	authService                             *string
	environmentService                      *string
	experimentService                       *string
	featureService                          *string
	autoOpsService                          *string
	codeReferenceService                    *string
	accessTokenTTL                          *time.Duration
	refreshTokenTTL                         *time.Duration
	maxSignInAge                            *time.Duration
	emailFilter                             *string
	oauthConfigPath                         *string
	oauthPublicKeyPath                      *string
	oauthPrivateKeyPath                     *string
	webhookBaseURL                          *string
	webhookKMSResourceName                  *string
	encryptionType                          *string
	encryptionKeyID                         *string
	encryptionKeyPath                       *string
	cloudService                            *string
	webConsoleEnvJSPath                     *string
	pubSubType                              *string
	pubSubRedisServerName                   *string
	pubSubRedisAddr                         *string
	pubSubRedisPoolSize                     *int
	pubSubRedisMinIdle                      *int
	pubSubRedisPartitionCount               *int
	pubSubRedisStreamMaxLen                 *int64
	pubSubRedisMode                         *string
	pubSubRedisDB                           *int
	pubSubRedisTLSEnabled                   *bool
	pubSubRedisTLSCACert                    *string
	pubSubRedisTLSCert                      *string
	pubSubRedisTLSKey                       *string
	pubSubRedisTLSInsecureSkipVerify        *bool
	dataWarehouseType                       *string
	dataWarehouseConfigPath                 *string
	// AI Chat configuration
	openAIAPIKey      *string
	openAIBaseURL     *string
	aichatModel       *string
	aichatGitHubToken *string
	aichatMaxTokens   *int
	aichatServicePort *int
}

type DataWarehouseConfig struct {
	Type      string                      `yaml:"type"`
	BatchSize int                         `yaml:"batchSize"`
	Timezone  string                      `yaml:"timezone"`
	BigQuery  DataWarehouseBigQueryConfig `yaml:"bigquery"`
	MySQL     DataWarehouseMySQLConfig    `yaml:"mysql"`
	Postgres  DataWarehousePostgresConfig `yaml:"postgres"`
}

type DataWarehouseBigQueryConfig struct {
	Project  string `yaml:"project"`
	Dataset  string `yaml:"dataset"`
	Location string `yaml:"location"`
}

type DataWarehouseMySQLConfig struct {
	UseMainConnection bool   `yaml:"useMainConnection"`
	Host              string `yaml:"host"`
	Port              int    `yaml:"port"`
	User              string `yaml:"user"`
	Password          string `yaml:"password"`
	Database          string `yaml:"database"`
}

type DataWarehousePostgresConfig struct {
	Host        string `yaml:"host"`
	Port        int    `yaml:"port"`
	User        string `yaml:"user"`
	Password    string `yaml:"password"`
	Database    string `yaml:"database"`
	SSLMode     string `yaml:"sslMode"`
	SSLRootCert string `yaml:"sslRootCert"`
	SSLCert     string `yaml:"sslCert"`
	SSLKey      string `yaml:"sslKey"`
}

func RegisterCommand(r cli.CommandRegistry, p cli.ParentCommand) cli.Command {
	cmd := p.Command(command, "Start the server")
	server := &server{
		CmdClause: cmd,
		port:      cmd.Flag("port", "Port to bind to.").Default("9090").Int(),
		project:   cmd.Flag("project", "Google Cloud project name.").Required().String(),
		isDemoSiteEnabled: cmd.Flag(
			"demo-site-enabled",
			"Is demo site enabled").Default("false").Bool(),
		isDataDeletionEnabled: cmd.Flag(
			"data-deletion-enabled",
			"Unlock the organization and environment data deletion APIs").Default("false").Bool(),
		isAuditLogDeletionEnabled: cmd.Flag(
			"audit-log-deletion-enabled",
			"Let the data deletion APIs delete audit logs too. Keep it off in production.").Default("false").Bool(),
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
		bigQueryDataSet:      cmd.Flag("bigquery-data-set", "BigQuery DataSet Name").String(),
		bigQueryDataLocation: cmd.Flag("bigquery-data-location", "BigQuery DataSet Location").String(),
		domainTopic: cmd.Flag(
			"domain-topic",
			"PubSub topic to publish domain events.",
		).Required().String(),
		bulkSegmentUsersReceivedTopic: cmd.Flag(
			"bulk-segment-users-received-topic",
			"PubSub topic to publish bulk segment users received events.",
		).Required().String(),
		accountServicePort: cmd.Flag(
			"account-service-port",
			"Port to bind to account service.",
		).Default("9091").Int(),
		authServicePort: cmd.Flag(
			"auth-service-port",
			"Port to bind to auth service.",
		).Default("9092").Int(),
		auditLogServicePort: cmd.Flag(
			"audit-log-service-port",
			"Port to bind to audit log service.",
		).Default("9093").Int(),
		autoOpsServicePort: cmd.Flag(
			"auto-ops-service-port",
			"Port to bind to auto ops service.",
		).Default("9094").Int(),
		environmentServicePort: cmd.Flag(
			"environment-service-port",
			"Port to bind to environment service.",
		).Default("9095").Int(),
		eventCounterServicePort: cmd.Flag(
			"event-counter-service-port",
			"Port to bind to event counter service.",
		).Default("9096").Int(),
		experimentServicePort: cmd.Flag(
			"experiment-service-port",
			"Port to bind to experiment service.",
		).Default("9097").Int(),
		featureServicePort: cmd.Flag(
			"feature-service-port",
			"Port to bind to feature service.",
		).Default("9098").Int(),
		subscriptionServicePort: cmd.Flag(
			"subscription-service-port",
			"Port to bind to subscription service.",
		).Default("9100").Int(),
		pushServicePort: cmd.Flag(
			"push-service-port",
			"Port to bind to push service.",
		).Default("9101").Int(),
		dashboardServicePort: cmd.Flag(
			"dashboard-service-port",
			"Port to bind to dashboard service.",
		).Default("9103").Int(),
		tagServicePort: cmd.Flag(
			"tag-service-port",
			"Port to bind to tag service.",
		).Default("9104").Int(),
		codeReferenceServicePort: cmd.Flag(
			"code-reference-service-port",
			"Port to bind to code reference service.",
		).Default("9105").Int(),
		teamServicePort: cmd.Flag(
			"team-service-port",
			"Port to bind to team service.",
		).Default("9107").Int(),
		insightsServicePort: cmd.Flag(
			"insights-service-port",
			"Port to bind to insights service.",
		).Default("9108").Int(),
		notificationServicePort: cmd.Flag(
			"notification-service-port",
			"Port to bind to notification service.",
		).Default("9110").Int(),
		prometheusURL: cmd.Flag(
			"prometheus-url",
			"URL of the Prometheus server. If empty, time-series APIs are disabled.",
		).Default("").String(),
		webGrpcGatewayPort: cmd.Flag(
			"web-grpc-gateway-port",
			"Port to bind to web gRPC gateway.",
		).Default("9089").Int(),
		accountService: cmd.Flag(
			"account-service",
			"bucketeer-account-service address.",
		).Default("localhost:9001").String(),
		authService: cmd.Flag(
			"auth-service",
			"bucketeer-auth-service address.",
		).Default("localhost:9001").String(),
		environmentService: cmd.Flag(
			"environment-service",
			"bucketeer-environment-service address.",
		).Default("localhost:9001").String(),
		experimentService: cmd.Flag(
			"experiment-service",
			"bucketeer-experiment-service address.",
		).Default("localhost:9001").String(),
		featureService: cmd.Flag(
			"feature-service",
			"bucketeer-feature-service address.",
		).Default("localhost:9001").String(),
		autoOpsService: cmd.Flag(
			"autoops-service",
			"bucketeer-autoops-service address.",
		).Default("localhost:9001").String(),
		codeReferenceService: cmd.Flag(
			"code-reference-service",
			"bucketeer-code-reference-service address.",
		).Default("localhost:9001").String(),
		dataWarehouseType: cmd.Flag(
			"data-warehouse-type",
			"Data warehouse type (bigquery, mysql, postgres).",
		).Default("bigquery").String(),
		dataWarehouseConfigPath: cmd.Flag(
			"data-warehouse-config-path",
			"Path to data warehouse configuration file.",
		).String(),
		timezone: cmd.Flag("timezone", "Time zone").Required().String(),
		authzShadowSampleRate: cmd.Flag(
			"authz-shadow-sample-rate",
			"Fraction of the requests, 0 to 1, checked by the authz interceptor in shadow mode; 0 turns the check off.",
		).Default("1").Float64(),
		certPath:         cmd.Flag("cert", "Path to TLS certificate.").Required().String(),
		keyPath:          cmd.Flag("key", "Path to TLS key.").Required().String(),
		serviceTokenPath: cmd.Flag("service-token", "Path to service token.").Required().String(),
		oauthPublicKeyPath: cmd.Flag(
			"oauth-public-key",
			"Path to public key used to verify oauth token.",
		).Required().String(),
		accessTokenTTL: cmd.Flag(
			"access-token-ttl",
			"TTL for access token.",
		).Default("10m").Duration(),
		refreshTokenTTL: cmd.Flag(
			"refresh-token-ttl",
			"TTL for refresh token.",
		).Default("168h").Duration(),
		maxSignInAge: cmd.Flag(
			"max-sign-in-age",
			"How long after signing in a session can still be refreshed.",
		).Default("720h").Duration(),
		emailFilter:     cmd.Flag("email-filter", "Regexp pattern for filtering email.").String(),
		oauthConfigPath: cmd.Flag("oauth-config-path", "Path to oauth config.").Required().String(),
		oauthPrivateKeyPath: cmd.Flag(
			"oauth-private-key",
			"Path to private key for signing oauth token.",
		).Required().String(),
		webhookBaseURL: cmd.Flag("webhook-base-url", "the base url for incoming webhooks.").Required().String(),
		// Deprecated: the flag was never read. It is still accepted so that
		// deployments passing it keep starting; configure encryption-type instead.
		webhookKMSResourceName: cmd.Flag(
			"webhook-kms-resource-name",
			"Deprecated and ignored. Use encryption-type instead.",
		).Hidden().String(),
		encryptionType: cmd.Flag(
			"encryption-type",
			"Encryption of stored secrets such as FCM service accounts and Slack webhook URLs (none, aead-local).",
		).Default(encryption.TypeNone).String(),
		encryptionKeyID: cmd.Flag(
			"encryption-key-id",
			"Identifier recorded in every encrypted value so that keys can be rotated. "+
				"Required when encryption-type is aead-local.",
		).String(),
		encryptionKeyPath: cmd.Flag(
			"encryption-key-path",
			"Path to the file holding the base64-encoded 32-byte key. Required when encryption-type is aead-local.",
		).String(),
		cloudService:        cmd.Flag("cloud-service", "Cloud Service info").Default(gcp).String(),
		webConsoleEnvJSPath: cmd.Flag("web-console-env-js-path", "console env js path").Required().String(),
		// PubSub configuration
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
		// AI Chat configuration (optional — disabled when openai-api-key is empty)
		openAIAPIKey: cmd.Flag(
			"openai-api-key",
			"OpenAI API key for AI Chat feature. Leave empty to disable AI Chat.",
		).Default("").String(),
		openAIBaseURL: cmd.Flag(
			"openai-base-url",
			"Base URL for the OpenAI-compatible API endpoint. Leave empty for default OpenAI endpoint.",
		).Default("").String(),
		aichatModel: cmd.Flag(
			"aichat-model",
			"LLM model name for AI Chat.",
		).Default("").String(),
		aichatGitHubToken: cmd.Flag(
			"aichat-github-token",
			"GitHub token for AI Chat RAG documentation search. Optional but increases rate limit.",
		).Default("").String(),
		aichatMaxTokens: cmd.Flag(
			"aichat-max-tokens",
			"Maximum tokens for AI Chat responses.",
		).Default("1000").Int(),
		aichatServicePort: cmd.Flag(
			"aichat-service-port",
			"Port to bind to AI Chat service.",
		).Default("9109").Int(),
	}
	r.RegisterCommand(server)
	return server
}

func (s *server) Run(ctx context.Context, metrics metrics.Metrics, logger *zap.Logger) error {
	registerer := metrics.DefaultRegisterer()
	authz.RegisterMetrics(registerer)

	// dataWarehouse config
	dataWarehouseConfig, err := s.readDataWarehouseConfig(logger)
	if err != nil {
		logger.Error("Failed to read dataWarehouse config", zap.Error(err))
		return err
	}

	// oauth config
	oAuthConfig, err := s.readOAuthConfig(logger)
	if err != nil {
		logger.Error("Failed to read OAuth config", zap.Error(err))
		return err
	}

	// verifier
	// TODO: refactor to support multiple issuers
	verifier, err := token.NewVerifier(
		*s.oauthPublicKeyPath,
		oAuthConfig.Issuer,
		oAuthConfig.Audience,
	)
	if err != nil {
		return err
	}

	restHealthChecker := health.NewRestChecker(
		"", "",
		health.WithTimeout(healthCheckTimeout),
		health.WithCheck("metrics", metrics.Check),
	)

	// Use a dedicated context so we can stop the health checker goroutine cleanly during shutdown
	healthCheckCtx, healthCheckCancel := context.WithCancel(context.Background())
	defer healthCheckCancel()

	go restHealthChecker.Run(healthCheckCtx)
	// healthcheckService
	healthcheckServer := rest.NewServer(
		*s.certPath, *s.keyPath,
		rest.WithLogger(logger),
		rest.WithService(restHealthChecker),
		rest.WithMetrics(registerer),
	)
	go healthcheckServer.Run()

	// Encryption of secrets stored at rest (FCM service accounts and Slack
	// webhook URLs). The storages below are wrapped so that the rest of the
	// application keeps working with plaintext values.
	if *s.webhookKMSResourceName != "" {
		logger.Warn("The webhook-kms-resource-name flag is deprecated and ignored; use encryption-type instead")
	}
	fieldEncryptor, err := encryption.New(ctx, encryption.Config{
		Type:    *s.encryptionType,
		KeyID:   *s.encryptionKeyID,
		KeyPath: *s.encryptionKeyPath,
	})
	if err != nil {
		logger.Error("Failed to configure encryption of stored secrets", zap.Error(err))
		return err
	}
	if *s.encryptionType == encryption.TypeNone {
		logger.Warn("Stored secrets are not encrypted at rest because encryption-type is none")
	}

	var dbClient database.Client
	var mysqlClient mysql.Client
	var pushStorage v2ps.PushStorage
	var featureStorage v2fs.FeatureStorage
	var segmentStorage v2fs.SegmentStorage
	var segmentUserStorage v2fs.SegmentUserStorage
	var tagStorage tagstorage.TagStorage
	var flagTriggerStorage v2fs.FlagTriggerStorage
	var auditLogStorage v2als.AuditLogStorage
	var postgresClient postgres.Client
	var accountStorage v2as.AccountStorage
	var projectStorage v2es.ProjectStorage
	var orgStorage v2es.OrganizationStorage
	var environmentStorage v2es.EnvironmentStorage
	var opsCountStorage v2os.OpsCountStorage
	var codeRefStorage coderefstorage.CodeReferenceStorage
	var autoOpsStorage v2aos.AutoOpsRuleStorage
	var prStorage v2aos.ProgressiveRolloutStorage
	var experimentStorage v2exs.ExperimentStorage
	var goalStorage v2exs.GoalStorage
	var experimentResultStorage v2er.ExperimentResultStorage
	var monthlySummaryStorage insightsstorage.MonthlySummaryStorage
	var subscriptionStorage v2ns.SubscriptionStorage
	var adminSubscriptionStorage v2ns.AdminSubscriptionStorage
	var teamStorage teamstorage.TeamStorage
	var notificationStorage notificationstorage.NotificationStorage
	var scheduledFlagChangeStorage v2fs.ScheduledFlagChangeStorage
	var holdoutStorage v2hs.HoldoutStorage
	if *s.operationalDatabaseType == "postgres" {
		if *s.postgresUser == "" || *s.postgresHost == "" || *s.postgresDBName == "" {
			return fmt.Errorf("postgres-user, postgres-host, and postgres-db-name are required when storage-type=postgres")
		}
		postgresClient, err = s.createPostgresClient(ctx, registerer, logger)
		if err != nil {
			return err
		}
		dbClient = database.NewPostgresStorageClient(postgresClient)
		pushStorage = v2ps.NewPostgresPushStorage(postgresClient)
		featureStorage = featurepostgres.NewFeatureStorage(postgresClient)
		segmentStorage = featurepostgres.NewSegmentStorage(postgresClient)
		segmentUserStorage = featurepostgres.NewSegmentUserStorage(postgresClient)
		tagStorage = tagpostgres.NewTagStorage(postgresClient)
		flagTriggerStorage = featurepostgres.NewFlagTriggerStorage(postgresClient)
		auditLogStorage = auditlogpostgres.NewAuditLogStorage(postgresClient)
		accountStorage = accountpostgres.NewAccountStorage(postgresClient)
		projectStorage = environmentpostgres.NewProjectStorage(postgresClient)
		orgStorage = environmentpostgres.NewOrganizationStorage(postgresClient)
		environmentStorage = environmentpostgres.NewEnvironmentStorage(postgresClient)
		opsCountStorage = opseventpostgres.NewOpsCountStorage(postgresClient)
		codeRefStorage = coderefpostgres.NewCodeReferenceStorage(postgresClient)
		autoOpsStorage = autoopspostgres.NewAutoOpsRuleStorage(postgresClient)
		prStorage = autoopspostgres.NewProgressiveRolloutStorage(postgresClient)
		experimentStorage = experimentpostgres.NewExperimentStorage(postgresClient)
		goalStorage = experimentpostgres.NewGoalStorage(postgresClient)
		experimentResultStorage = eventcounterpostgres.NewExperimentResultStorage(postgresClient)
		monthlySummaryStorage = insightspostgres.NewMonthlySummaryStorage(postgresClient)
		subscriptionStorage = subscriptionpostgres.NewSubscriptionStorage(postgresClient)
		adminSubscriptionStorage = subscriptionpostgres.NewAdminSubscriptionStorage(postgresClient)
		teamStorage = teampostgres.NewTeamStorage(postgresClient)
		notificationStorage = notificationpostgres.NewNotificationStorage(postgresClient)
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
		dbClient = database.NewMySQLStorageClient(mysqlClient)
		pushStorage = v2ps.NewMySQLPushStorage(mysqlClient)
		featureStorage = featuremysql.NewFeatureStorage(mysqlClient)
		segmentStorage = featuremysql.NewSegmentStorage(mysqlClient)
		segmentUserStorage = featuremysql.NewSegmentUserStorage(mysqlClient)
		tagStorage = tagmysql.NewTagStorage(mysqlClient)
		flagTriggerStorage = featuremysql.NewFlagTriggerStorage(mysqlClient)
		auditLogStorage = auditlogmysql.NewAuditLogStorage(mysqlClient)
		accountStorage = accountmysql.NewAccountStorage(mysqlClient)
		projectStorage = environmentmysql.NewProjectStorage(mysqlClient)
		orgStorage = environmentmysql.NewOrganizationStorage(mysqlClient)
		environmentStorage = environmentmysql.NewEnvironmentStorage(mysqlClient)
		codeRefStorage = coderefmysql.NewCodeReferenceStorage(mysqlClient)
		opsCountStorage = opseventmysql.NewOpsCountStorage(mysqlClient)
		autoOpsStorage = autoopsmysql.NewAutoOpsRuleStorage(mysqlClient)
		prStorage = autoopsmysql.NewProgressiveRolloutStorage(mysqlClient)
		experimentResultStorage = eventcountermysql.NewExperimentResultStorage(mysqlClient)
		experimentStorage = experimentmysql.NewExperimentStorage(mysqlClient)
		goalStorage = experimentmysql.NewGoalStorage(mysqlClient)
		monthlySummaryStorage = insightsmysql.NewMonthlySummaryStorage(mysqlClient)
		subscriptionStorage = subscriptionmysql.NewSubscriptionStorage(mysqlClient)
		adminSubscriptionStorage = subscriptionmysql.NewAdminSubscriptionStorage(mysqlClient)
		teamStorage = teammysql.NewTeamStorage(mysqlClient)
		notificationStorage = notificationmysql.NewNotificationStorage(mysqlClient)
		scheduledFlagChangeStorage = featuremysql.NewScheduledFlagChangeStorage(mysqlClient)
		holdoutStorage = holdoutmysql.NewHoldoutStorage(mysqlClient)
	}
	pushStorage = v2ps.NewEncryptedPushStorage(pushStorage, fieldEncryptor)
	subscriptionStorage = v2ns.NewEncryptedSubscriptionStorage(subscriptionStorage, fieldEncryptor)
	adminSubscriptionStorage = v2ns.NewEncryptedAdminSubscriptionStorage(adminSubscriptionStorage, fieldEncryptor)

	// persistentRedisClient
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
	persistentRedisV3Cache := cachev3.NewRedisCache(persistentRedisClient)
	// nonPersistentRedisClient
	nonPersistentRedisClient, err := redisv3.NewClient(
		*s.nonPersistentRedisAddr,
		redisv3.WithPoolSize(*s.nonPersistentRedisPoolMaxActive),
		redisv3.WithMinIdleConns(*s.nonPersistentRedisPoolMaxIdle),
		redisv3.WithServerName(*s.nonPersistentRedisServerName),
		redisv3.WithRedisMode(redisv3.RedisMode(*s.nonPersistentRedisMode)),
		redisv3.WithDB(*s.nonPersistentRedisDB),
		redisv3.WithTLS(redisv3.TLSConfig{
			Enabled:            *s.nonPersistentRedisTLSEnabled,
			CACert:             *s.nonPersistentRedisTLSCACert,
			Cert:               *s.nonPersistentRedisTLSCert,
			Key:                *s.nonPersistentRedisTLSKey,
			InsecureSkipVerify: *s.nonPersistentRedisTLSInsecureSkipVerify,
		}),
		redisv3.WithMetrics(registerer),
		redisv3.WithLogger(logger),
	)
	if err != nil {
		return err
	}
	nonPersistentRedisV3Cache := cachev3.NewRedisCache(nonPersistentRedisClient)
	// bigQueryQuerier
	var bigQueryQuerier bqquerier.Client
	if dataWarehouseConfig.Type == "bigquery" {
		bigQueryQuerier, err = s.createBigQueryQuerier(
			ctx, *s.project, dataWarehouseConfig.BigQuery.Location, registerer, logger,
		)
		if err != nil {
			logger.Error("Failed to create BigQuery client",
				zap.Error(err),
				zap.String("project", *s.project),
				zap.String("location", dataWarehouseConfig.BigQuery.Location),
				zap.String("data-set", dataWarehouseConfig.BigQuery.Dataset),
			)
			return err
		}
	}
	// bigQueryDataSet
	bigQueryDataSet := dataWarehouseConfig.BigQuery.Dataset
	// location
	location, err := locale.GetLocation(*s.timezone)
	if err != nil {
		return err
	}

	pubsubCtx, pubsubCancel := context.WithCancel(context.Background())
	defer pubsubCancel()
	// domainTopicPublisher
	domainTopicPublisher, err := s.createPublisher(pubsubCtx, *s.domainTopic, registerer, logger)
	if err != nil {
		return err
	}
	// segmentUsersPublisher
	segmentUsersPublisher, err := s.createPublisher(pubsubCtx, *s.bulkSegmentUsersReceivedTopic, registerer, logger)
	if err != nil {
		return err
	}
	// credential for grpc
	creds, err := client.NewPerRPCCredentials(*s.serviceTokenPath)
	if err != nil {
		return err
	}
	// accountClient
	accountClient, err := accountclient.NewClient(*s.accountService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(clientDialTimeout),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger))
	if err != nil {
		return err
	}
	// authClient
	authClient, err := authclient.NewClient(*s.authService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(clientDialTimeout),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}
	// environmentClient
	environmentClient, err := environmentclient.NewClient(*s.environmentService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(clientDialTimeout),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}
	// experimentClient
	experimentClient, err := experimentclient.NewClient(*s.experimentService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(clientDialTimeout),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}
	// featureClient
	featureClient, err := featureclient.NewClient(*s.featureService, *s.certPath,
		client.WithPerRPCCredentials(creds),
		client.WithDialTimeout(clientDialTimeout),
		client.WithBlock(),
		client.WithMetrics(registerer),
		client.WithLogger(logger),
	)
	if err != nil {
		return err
	}
	// autoOpsClient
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
	// authz interceptor: enforced for the services whose handlers no longer check, shadow for the others.
	authorizer := authz.New(authz.WebRules, authz.NewAccountLoader(accountStorage),
		authz.WithLookups(authz.NewLookups(projectStorage)))
	authzInterceptor := authz.NewInterceptor(authorizer, authz.EnforcedWebServices, logger,
		authz.WithShadowSampleRate(*s.authzShadowSampleRate))
	// authService
	authService, err := s.createAuthService(
		ctx,
		dbClient,
		accountClient,
		accountStorage,
		orgStorage,
		projectStorage,
		environmentStorage,
		verifier,
		oAuthConfig,
		logger,
	)
	if err != nil {
		return err
	}
	authServer := rpc.NewServer(authService, *s.certPath, *s.keyPath,
		"auth-server",
		rpc.WithPort(*s.authServicePort),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go authServer.Run()

	// accountService
	accountService := accountapi.NewAccountService(
		environmentClient,
		dbClient,
		accountStorage,
		tagStorage,
		teamStorage,
		auditLogStorage,
		domainTopicPublisher,
		accountapi.WithLogger(logger),
	)
	accountServer := rpc.NewServer(accountService, *s.certPath, *s.keyPath,
		"account-server",
		rpc.WithPort(*s.accountServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go accountServer.Run()

	// auditLogService
	auditLogService := auditlogapi.NewAuditLogService(
		accountClient,
		accountStorage,
		auditLogStorage,
		auditlogapi.WithLogger(logger),
	)
	auditLogServer := rpc.NewServer(auditLogService, *s.certPath, *s.keyPath,
		"audit-log-server",
		rpc.WithPort(*s.auditLogServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go auditLogServer.Run()

	// The auto ops service and the feature service stop the experiments of a
	// flag that an auto operation or a flag trigger changed.
	experimentstopper.RegisterMetrics(registerer)

	// autoOpsService
	autoOpsService := autoopsapi.NewAutoOpsService(
		dbClient,
		autoOpsStorage,
		prStorage,
		opsCountStorage,
		featureStorage,
		experimentStorage,
		featureClient,
		experimentClient,
		accountClient,
		authClient,
		domainTopicPublisher,
		autoopsapi.WithLogger(logger),
	)
	autoOpsServer := rpc.NewServer(autoOpsService, *s.certPath, *s.keyPath,
		"auto-ops-server",
		rpc.WithPort(*s.autoOpsServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go autoOpsServer.Run()

	// environmentService
	environmentService, err := s.createEnvironmentService(
		dbClient,
		accountClient,
		projectStorage,
		orgStorage,
		environmentStorage,
		accountStorage,
		teamStorage,
		featureStorage,
		nonPersistentRedisV3Cache,
		persistentRedisV3Cache,
		domainTopicPublisher,
		oAuthConfig,
		verifier,
		oAuthConfig,
		logger,
	)
	if err != nil {
		return err
	}
	environmentServer := rpc.NewServer(environmentService, *s.certPath, *s.keyPath,
		"environment-server",
		rpc.WithPort(*s.environmentServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go environmentServer.Run()

	// eventCounter data-warehouse storage. Always opens a dedicated DWH pool
	// (separate from mysqlClient / postgresClient) so the closer is non-nil
	// for the MySQL/Postgres backends and must be closed on shutdown.
	eventDWHStorage, dwhCloser, err := s.createDWHEventStorage(
		ctx, dataWarehouseConfig, bigQueryQuerier, bigQueryDataSet, registerer, logger,
	)
	if err != nil {
		return err
	}
	// eventCounterService
	eventCounterService := eventcounterapi.NewEventCounterService(
		eventDWHStorage,
		experimentResultStorage,
		experimentClient,
		featureClient,
		accountClient,
		registerer,
		persistentRedisV3Cache,
		location,
		logger,
	)
	eventCounterServer := rpc.NewServer(eventCounterService, *s.certPath, *s.keyPath,
		"event-counter-server",
		rpc.WithPort(*s.eventCounterServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
		// Longer timeouts for web server due to complex BigQuery operations and admin console analytics
		rpc.WithTimeouts(120*time.Second, 120*time.Second, 180*time.Second),
	)
	go eventCounterServer.Run()

	// experimentService
	experimentService := experimentapi.NewExperimentService(
		featureClient,
		accountClient,
		autoOpsClient,
		dbClient,
		experimentStorage,
		goalStorage,
		featureStorage,
		autoOpsStorage,
		domainTopicPublisher,
		experimentapi.WithLogger(logger),
	)
	experimentServer := rpc.NewServer(experimentService, *s.certPath, *s.keyPath,
		"experiment-server",
		rpc.WithPort(*s.experimentServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go experimentServer.Run()

	// featureService
	featureService, err := s.createFeatureService(
		dbClient,
		featureStorage,
		segmentStorage,
		segmentUserStorage,
		tagStorage,
		flagTriggerStorage,
		scheduledFlagChangeStorage,
		holdoutStorage,
		experimentStorage,
		accountClient,
		experimentClient,
		autoOpsClient,
		environmentClient,
		nonPersistentRedisV3Cache,
		persistentRedisV3Cache,
		segmentUsersPublisher,
		domainTopicPublisher,
		logger,
	)
	if err != nil {
		return err
	}
	featureServer := rpc.NewServer(featureService, *s.certPath, *s.keyPath,
		"feature-server",
		rpc.WithPort(*s.featureServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go featureServer.Run()

	// subscriptionService
	subscriptionService := subscriptionapi.NewSubscriptionService(
		dbClient,
		adminSubscriptionStorage,
		subscriptionStorage,
		accountClient,
		domainTopicPublisher,
		subscriptionapi.WithLogger(logger),
	)
	subscriptionServer := rpc.NewServer(subscriptionService, *s.certPath, *s.keyPath,
		"subscription-server",
		rpc.WithPort(*s.subscriptionServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go subscriptionServer.Run()

	// pushService
	pushService := pushapi.NewPushService(
		dbClient,
		pushStorage,
		featureClient,
		experimentClient,
		accountClient,
		domainTopicPublisher,
		pushapi.WithLogger(logger),
	)
	pushServer := rpc.NewServer(pushService, *s.certPath, *s.keyPath,
		"push-server",
		rpc.WithPort(*s.pushServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go pushServer.Run()

	// tagService
	tagService := tagapi.NewTagService(
		dbClient,
		tagStorage,
		featureStorage,
		accountClient,
		domainTopicPublisher,
		tagapi.WithLogger(logger),
	)
	tagServer := rpc.NewServer(tagService, *s.certPath, *s.keyPath,
		"tag-server",
		rpc.WithPort(*s.tagServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go tagServer.Run()

	// codeReferenceService
	codeReferenceService := coderefapi.NewCodeReferenceService(
		accountClient,
		dbClient,
		codeRefStorage,
		domainTopicPublisher,
		coderefapi.WithLogger(logger),
	)
	codeReferenceServer := rpc.NewServer(codeReferenceService, *s.certPath, *s.keyPath,
		"code-reference-server",
		rpc.WithPort(*s.codeReferenceServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go codeReferenceServer.Run()

	// teamService
	teamService := teamapi.NewTeamService(
		dbClient,
		teamStorage,
		accountClient,
		domainTopicPublisher,
		teamapi.WithLogger(logger),
	)
	teamServer := rpc.NewServer(teamService, *s.certPath, *s.keyPath,
		"team-server",
		rpc.WithPort(*s.teamServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go teamServer.Run()

	// insightsService
	var promClient prometheus.Client
	if *s.prometheusURL != "" {
		promClient, err = prometheus.NewClient(
			*s.prometheusURL,
			prometheus.WithLogger(logger),
		)
		if err != nil {
			logger.Error("Failed to create Prometheus client", zap.Error(err))
			return err
		}
	}
	insightsService := insightsapi.NewInsightsService(
		accountClient,
		promClient,
		monthlySummaryStorage,
		insightsapi.WithLogger(logger),
	)
	insightsServer := rpc.NewServer(insightsService, *s.certPath, *s.keyPath,
		"insights-server",
		rpc.WithPort(*s.insightsServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go insightsServer.Run()

	// notificationService
	notificationService := notificationapi.NewNotificationService(
		dbClient,
		notificationStorage,
		notificationapi.WithLogger(logger),
	)
	notificationServer := rpc.NewServer(notificationService, *s.certPath, *s.keyPath,
		"notification-server",
		rpc.WithPort(*s.notificationServicePort),
		rpc.WithVerifier(verifier),
		rpc.WithMetrics(registerer),
		rpc.WithLogger(logger),
		rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
		rpc.WithStreamInterceptor(authzInterceptor.Stream()),
	)
	go notificationServer.Run()

	// aichatService (optional — enabled when OpenAI API key is provided)
	var aichatServer *rpc.Server
	dashboardRestOpts := []rest.Option{
		rest.WithLogger(logger),
		rest.WithPort(*s.dashboardServicePort),
		rest.WithService(NewDashboardService(*s.webConsoleEnvJSPath)),
		rest.WithMetrics(registerer),
	}
	if *s.openAIAPIKey != "" {
		if *s.aichatModel == "" {
			return fmt.Errorf("aichat-model must be set when openai-api-key is configured")
		}
		llmClient := aichatllm.NewOpenAIClient(*s.openAIAPIKey, *s.openAIBaseURL)
		ragSearcher := aichatrag.NewGitHubSearcher(logger, *s.aichatGitHubToken)
		chatCfg := aichatapi.ChatConfig{
			Model:       *s.aichatModel,
			MaxTokens:   *s.aichatMaxTokens,
			Temperature: 0.7,
		}
		rateLimiter := aichatratelimit.NewLimiter(ctx, aichatratelimit.DefaultConfig())
		aichatGRPCService := aichatapi.NewAIChatService(
			llmClient,
			ragSearcher,
			chatCfg,
			accountClient,
			featureClient,
			logger,
			aichatapi.WithGRPCRateLimiter(rateLimiter),
		)
		aichatServer = rpc.NewServer(aichatGRPCService, *s.certPath, *s.keyPath,
			"aichat-server",
			rpc.WithPort(*s.aichatServicePort),
			rpc.WithVerifier(verifier),
			rpc.WithMetrics(registerer),
			rpc.WithLogger(logger),
			rpc.WithUnaryInterceptor(authzInterceptor.Unary()),
			rpc.WithStreamInterceptor(authzInterceptor.Stream()),
		)
		go aichatServer.Run()
		// Chat HTTP service for dashboard REST server (SSE streaming)
		chatHTTPSvc := aichatapi.NewChatHTTPService(
			llmClient, ragSearcher, chatCfg,
			verifier, accountClient, featureClient,
			logger,
			aichatapi.WithRateLimiter(rateLimiter),
		)
		dashboardRestOpts = append(dashboardRestOpts, rest.WithService(chatHTTPSvc))
		logger.Info("AI Chat service enabled",
			zap.String("model", *s.aichatModel),
			zap.Int("port", *s.aichatServicePort),
		)
	} else {
		logger.Info("AI Chat service disabled (no OpenAI API key configured)")
	}

	// Start the dashboard servers
	dashboardServer := rest.NewServer(
		*s.certPath, *s.keyPath,
		dashboardRestOpts...,
	)
	go dashboardServer.Run()

	// Set up REST gateway
	restAddr := fmt.Sprintf(":%d", *s.webGrpcGatewayPort)

	webGrpcGateway, err := gatewayapi.NewGateway(
		restAddr,
		gatewayapi.WithLogger(logger.Named("web-grpc-gateway")),
		gatewayapi.WithMetrics(registerer),
		gatewayapi.WithCertPath(*s.certPath),
		gatewayapi.WithKeyPath(*s.keyPath),
		// Forward only the headers the web services consume as gRPC metadata.
		// This keeps HTTP clients from setting arbitrary metadata through
		// "Grpc-Metadata-*" headers, such as the API key metadata that is
		// reserved for requests relayed by the public API gateway.
		gatewayapi.WithIncomingHeaderMatcher(gatewayapi.AllowedIncomingHeaderMatcher("authorization")),
	)
	if err != nil {
		return fmt.Errorf("failed to create web gRPC gateway: %w", err)
	}

	gatewayHandlers := s.createGatewayHandlers()
	if aichatServer != nil {
		gatewayHandlers = append(gatewayHandlers,
			func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
				aichatGrpcAddr := fmt.Sprintf("localhost:%d", *s.aichatServicePort)
				return aichatproto.RegisterAIChatServiceHandlerFromEndpoint(ctx, mux, aichatGrpcAddr, opts)
			},
		)
	}
	if err := webGrpcGateway.Start(ctx, gatewayHandlers...); err != nil {
		return fmt.Errorf("failed to start web gRPC gateway: %v", err)
	}

	defer func() {
		shutdownStartTime := time.Now()

		// Mark as unhealthy so readiness probes fail
		// This ensures Kubernetes readiness probe fails on next check,
		// preventing new traffic from being routed to this pod.
		// IMPORTANT: Stop the health checker FIRST before stopping the HTTP server
		// to prevent race condition where health checks return 200 during shutdown
		restHealthChecker.Stop()
		healthcheckServer.Stop(5 * time.Second)

		// Wait for K8s endpoint propagation
		// This prevents "context deadline exceeded" errors during high traffic.
		time.Sleep(propagationDelay)

		// Stop REST servers in parallel (these call gRPC servers internally)
		// Stop these first to drain REST traffic before stopping gRPC
		var restWg sync.WaitGroup

		restWg.Add(1)
		go func() {
			defer restWg.Done()
			dashboardServer.Stop(serverShutDownTimeout)
		}()

		restWg.Add(1)
		go func() {
			defer restWg.Done()
			webGrpcGateway.Stop(serverShutDownTimeout)
		}()

		// Wait for REST traffic to drain
		restWg.Wait()

		// Gracefully stop all gRPC servers in parallel
		// Now safe to stop since REST traffic has drained
		var wg sync.WaitGroup

		servers := []GracefulStopper{
			authServer,
			accountServer,
			auditLogServer,
			autoOpsServer,
			environmentServer,
			experimentServer,
			eventCounterServer,
			featureServer,
			subscriptionServer,
			pushServer,
			tagServer,
			codeReferenceServer,
			teamServer,
			insightsServer,
			notificationServer,
		}
		if aichatServer != nil {
			servers = append(servers, aichatServer)
		}

		for _, server := range servers {
			wg.Add(1)
			go func(s GracefulStopper) {
				defer wg.Done()
				s.Stop(grpcStopTimeout)
			}(server)
		}

		// Wait for all gRPC servers to complete shutdown
		wg.Wait()

		// Close clients
		// These are fast cleanup operations that can run asynchronously.
		if mysqlClient != nil {
			go mysqlClient.Close()
		}
		if postgresClient != nil {
			go postgresClient.Close()
		}
		if dwhCloser != nil {
			go func() { _ = dwhCloser.Close() }()
		}
		go persistentRedisClient.Close()
		go nonPersistentRedisClient.Close()
		if dataWarehouseConfig.Type == "bigquery" {
			go bigQueryQuerier.Close()
		}
		go domainTopicPublisher.Stop()
		go segmentUsersPublisher.Stop()
		go accountClient.Close()
		go authClient.Close()
		go environmentClient.Close()
		go experimentClient.Close()
		go featureClient.Close()
		go autoOpsClient.Close()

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

func (s *server) createBigQueryQuerier(
	ctx context.Context,
	project, location string,
	registerer metrics.Registerer,
	logger *zap.Logger,
) (bqquerier.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return bqquerier.NewClient(
		ctx,
		project,
		location,
		bqquerier.WithMetrics(registerer),
		bqquerier.WithLogger(logger),
	)
}

func (s *server) createPublisher(
	ctx context.Context,
	topic string,
	registerer metrics.Registerer,
	logger *zap.Logger,
) (publisher.Publisher, error) {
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
			return nil, err
		}
		factoryOpts = append(factoryOpts, factory.WithRedisClient(redisClient))
		factoryOpts = append(factoryOpts, factory.WithPartitionCount(*s.pubSubRedisPartitionCount))
		factoryOpts = append(factoryOpts, factory.WithStreamMaxLen(*s.pubSubRedisStreamMaxLen))
	}

	// Create the PubSub client using the factory
	pubsubClient, err := factory.NewClient(ctx, factoryOpts...)
	if err != nil {
		return nil, err
	}

	// Create publisher for the topic
	return pubsubClient.CreatePublisher(topic)
}

func (s *server) readOAuthConfig(
	logger *zap.Logger,
) (*auth.OAuthConfig, error) {
	bytes, err := os.ReadFile(*s.oauthConfigPath)
	if err != nil {
		logger.Error("auth: failed to read auth config file",
			zap.Error(err),
		)
		return nil, err
	}
	config := auth.OAuthConfig{}
	if err = json.Unmarshal(bytes, &config); err != nil {
		logger.Error("auth: failed to unmarshal auth config",
			zap.Error(err),
		)
		return nil, err
	}
	return &config, nil
}

func (s *server) createAuthService(
	ctx context.Context,
	dbClient database.Client,
	accountClient accountclient.Client,
	accountStorage v2as.AccountStorage,
	orgStorage v2es.OrganizationStorage,
	projectStorage v2es.ProjectStorage,
	environmentStorage v2es.EnvironmentStorage,
	verifier token.Verifier,
	config *auth.OAuthConfig,
	logger *zap.Logger,
) (rpc.Service, error) {
	signer, err := token.NewSigner(*s.oauthPrivateKeyPath)
	if err != nil {
		return nil, err
	}
	serviceOptions := []authapi.Option{
		authapi.WithLogger(logger),
		authapi.WithAccessTokenTTL(*s.accessTokenTTL),
		authapi.WithRefreshTokenTTL(*s.refreshTokenTTL),
		authapi.WithMaxSignInAge(*s.maxSignInAge),
		authapi.WithDemoSiteEnabled(*s.isDemoSiteEnabled),
		// Sign-in attempts share a bucket per targeted account, so the limit
		// is deliberately tight. Token exchanges and rejected token refreshes
		// are counted per client address, which many users may share behind
		// a proxy, so that limit is kept generous.
		authapi.WithSignInRateLimiter(aichatratelimit.NewLimiter(ctx, aichatratelimit.Config{
			RequestsPerMinute: 10,
			BurstSize:         5,
		})),
		authapi.WithTokenRateLimiter(aichatratelimit.NewLimiter(ctx, aichatratelimit.Config{
			RequestsPerMinute: 120,
			BurstSize:         30,
		})),
	}
	if *s.emailFilter != "" {
		filter, err := regexp.Compile(*s.emailFilter)
		if err != nil {
			return nil, err
		}
		serviceOptions = append(serviceOptions, authapi.WithEmailFilter(filter))
	}
	return authapi.NewAuthService(
		config.Issuer,
		config.Audience,
		signer,
		verifier,
		dbClient,
		accountClient,
		accountStorage,
		orgStorage,
		projectStorage,
		environmentStorage,
		config,
		serviceOptions...,
	), nil
}

func (s *server) createEnvironmentService(
	dbClient database.Client,
	accountClient accountclient.Client,
	projectStorage v2es.ProjectStorage,
	orgStorage v2es.OrganizationStorage,
	environmentStorage v2es.EnvironmentStorage,
	accountStorage v2as.AccountStorage,
	teamStorage teamstorage.TeamStorage,
	featureStorage v2fs.FeatureStorage,
	nonPersistentRedisV3Cache cache.MultiGetDeleteCountCache,
	persistentRedisV3Cache cache.MultiGetDeleteCountCache,
	domainTopicPublisher publisher.Publisher,
	oAuthConfig *auth.OAuthConfig,
	verifier token.Verifier,
	config *auth.OAuthConfig,
	logger *zap.Logger,
) (rpc.Service, error) {
	signer, err := token.NewSigner(*s.oauthPrivateKeyPath)
	if err != nil {
		return nil, err
	}
	serviceOptions := []environmentapi.Option{
		environmentapi.WithLogger(logger),
		environmentapi.WithDemoSiteEnabled(*s.isDemoSiteEnabled),
		environmentapi.WithDataDeletionEnabled(*s.isDataDeletionEnabled),
		environmentapi.WithAuditLogDeletionEnabled(*s.isAuditLogDeletionEnabled),
		environmentapi.WithCaches(nonPersistentRedisV3Cache, persistentRedisV3Cache),
	}
	if *s.emailFilter != "" {
		filter, err := regexp.Compile(*s.emailFilter)
		if err != nil {
			return nil, err
		}
		serviceOptions = append(serviceOptions, environmentapi.WithEmailFilter(filter))
	}

	return environmentapi.NewEnvironmentService(
		accountClient,
		dbClient,
		projectStorage,
		orgStorage,
		environmentStorage,
		accountStorage,
		teamStorage,
		featureStorage,
		domainTopicPublisher,
		oAuthConfig,
		config.Issuer,
		config.Audience,
		signer,
		verifier,
		serviceOptions...,
	), nil
}

func (s *server) createFeatureService(
	dbClient database.Client,
	featureStorage v2fs.FeatureStorage,
	segmentStorage v2fs.SegmentStorage,
	segmentUserStorage v2fs.SegmentUserStorage,
	tagStorage tagstorage.TagStorage,
	flagTriggerStorage v2fs.FlagTriggerStorage,
	scheduledFlagChangeStorage v2fs.ScheduledFlagChangeStorage,
	holdoutStorage v2hs.HoldoutStorage,
	experimentStorage v2exs.ExperimentStorage,
	accountClient accountclient.Client,
	experimentClient experimentclient.Client,
	autoOpsClient autoopsclient.Client,
	environmentClient environmentclient.Client,
	nonPersistentRedisV3Cache cache.MultiGetDeleteCountCache,
	persistentRedisV3Cache cache.MultiGetDeleteCountCache,
	segmentUsersPublisher publisher.Publisher,
	domainTopicPublisher publisher.Publisher,
	logger *zap.Logger,
) (rpc.Service, error) {
	featureService := featureapi.NewFeatureService(
		dbClient,
		featureStorage,
		segmentStorage,
		segmentUserStorage,
		tagStorage,
		flagTriggerStorage,
		scheduledFlagChangeStorage,
		holdoutStorage,
		experimentStorage,
		accountClient,
		experimentClient,
		autoOpsClient,
		environmentClient,
		nonPersistentRedisV3Cache,
		persistentRedisV3Cache,
		segmentUsersPublisher,
		domainTopicPublisher,
		fmt.Sprintf("%s/%s", *s.webhookBaseURL, featureFlagTriggerWebhookPath),
		featureapi.WithLogger(logger),
	)

	return featureService, nil
}

func (s *server) createGatewayHandlers() []gatewayapi.HandlerRegistrar {
	return []gatewayapi.HandlerRegistrar{
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			accountGrpcAddr := fmt.Sprintf("localhost:%d", *s.accountServicePort)
			return accountproto.RegisterAccountServiceHandlerFromEndpoint(ctx, mux, accountGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			authGrpcAddr := fmt.Sprintf("localhost:%d", *s.authServicePort)
			return authproto.RegisterAuthServiceHandlerFromEndpoint(ctx, mux, authGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			auditLogGrpcAddr := fmt.Sprintf("localhost:%d", *s.auditLogServicePort)
			return auditlogproto.RegisterAuditLogServiceHandlerFromEndpoint(ctx, mux, auditLogGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			autoOpsGrpcAddr := fmt.Sprintf("localhost:%d", *s.autoOpsServicePort)
			return autoopsproto.RegisterAutoOpsServiceHandlerFromEndpoint(ctx, mux, autoOpsGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			environmentGrpcAddr := fmt.Sprintf("localhost:%d", *s.environmentServicePort)
			return environmentproto.RegisterEnvironmentServiceHandlerFromEndpoint(ctx, mux, environmentGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			eventCounterGrpcAddr := fmt.Sprintf("localhost:%d", *s.eventCounterServicePort)
			return eventcounterproto.RegisterEventCounterServiceHandlerFromEndpoint(ctx, mux, eventCounterGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			experimentGrpcAddr := fmt.Sprintf("localhost:%d", *s.experimentServicePort)
			return experimentproto.RegisterExperimentServiceHandlerFromEndpoint(ctx, mux, experimentGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			featureGrpcAddr := fmt.Sprintf("localhost:%d", *s.featureServicePort)
			return featureproto.RegisterFeatureServiceHandlerFromEndpoint(ctx, mux, featureGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			subscriptionGrpcAddr := fmt.Sprintf("localhost:%d", *s.subscriptionServicePort)
			return subscriptionproto.RegisterSubscriptionServiceHandlerFromEndpoint(ctx, mux, subscriptionGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			pushGrpcAddr := fmt.Sprintf("localhost:%d", *s.pushServicePort)
			return pushproto.RegisterPushServiceHandlerFromEndpoint(ctx, mux, pushGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			tagGrpcAddr := fmt.Sprintf("localhost:%d", *s.tagServicePort)
			return tagproto.RegisterTagServiceHandlerFromEndpoint(ctx, mux, tagGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, options []grpc.DialOption) error {
			teamGrpcAddr := fmt.Sprintf("localhost:%d", *s.teamServicePort)
			return teamproto.RegisterTeamServiceHandlerFromEndpoint(ctx, mux, teamGrpcAddr, options)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			codeRefGrpcAddr := fmt.Sprintf("localhost:%d", *s.codeReferenceServicePort)
			return coderefproto.RegisterCodeReferenceServiceHandlerFromEndpoint(ctx, mux, codeRefGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			insightsGrpcAddr := fmt.Sprintf("localhost:%d", *s.insightsServicePort)
			return insightsproto.RegisterInsightsServiceHandlerFromEndpoint(ctx, mux, insightsGrpcAddr, opts)
		},
		func(ctx context.Context, mux *runtime.ServeMux, opts []grpc.DialOption) error {
			notificationGrpcAddr := fmt.Sprintf("localhost:%d", *s.notificationServicePort)
			return notificationproto.RegisterNotificationServiceHandlerFromEndpoint(ctx, mux, notificationGrpcAddr, opts)
		},
	}
}

func (s *server) readDataWarehouseConfig(
	logger *zap.Logger,
) (*DataWarehouseConfig, error) {
	// If config path is provided, read from file
	if *s.dataWarehouseConfigPath != "" {
		bytes, err := os.ReadFile(*s.dataWarehouseConfigPath)
		if err != nil {
			logger.Error("Failed to read dataWarehouse config file",
				zap.Error(err),
				zap.String("path", *s.dataWarehouseConfigPath),
			)
			return nil, err
		}
		config := DataWarehouseConfig{}
		if err = yaml.Unmarshal(bytes, &config); err != nil {
			logger.Error("Failed to unmarshal dataWarehouse config",
				zap.Error(err),
			)
			return nil, err
		}
		return &config, nil
	}

	// Fallback to environment variables / command line flags
	config := &DataWarehouseConfig{
		Type:      *s.dataWarehouseType,
		BatchSize: 1000,
		Timezone:  *s.timezone,
	}

	// Set default configurations based on type
	switch config.Type {
	case "mysql":
		config.MySQL = DataWarehouseMySQLConfig{
			UseMainConnection: true, // Default to using main connection
		}
	case "bigquery":
		config.BigQuery = DataWarehouseBigQueryConfig{
			Dataset:  *s.bigQueryDataSet,
			Location: *s.bigQueryDataLocation,
		}
	}

	return config, nil
}

// createDWHEventStorage builds the eventcounter EventStorage backed by the configured data warehouse.
func (s *server) createDWHEventStorage(
	ctx context.Context,
	config *DataWarehouseConfig,
	bigQueryQuerier bqquerier.Client,
	bigQueryDataSet string,
	registerer metrics.Registerer,
	logger *zap.Logger,
) (dwhdatabase.EventStorage, io.Closer, error) {
	switch config.Type {
	case "mysql":
		clientCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		client, err := s.createDWHMySQLClient(clientCtx, config.MySQL, registerer, logger)
		if err != nil {
			logger.Error("Failed to create MySQL client for data warehouse",
				zap.Error(err),
			)
			return nil, nil, err
		}
		return dwhmysql.NewMySQLEventStorage(client, logger), client, nil
	case "postgres":
		clientCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		client, err := s.createDWHPostgresClient(clientCtx, config.Postgres, logger)
		if err != nil {
			logger.Error("Failed to create Postgres client for data warehouse",
				zap.Error(err),
				zap.String("host", config.Postgres.Host),
				zap.String("database", config.Postgres.Database),
			)
			return nil, nil, err
		}
		return dwhpostgres.NewPostgresEventStorage(client, logger), client, nil
	case "bigquery":
		return dwhbigquery.NewBigQueryEventStorage(bigQueryQuerier, bigQueryDataSet, logger), nil, nil
	default:
		// Default to BigQuery for backward compatibility
		return dwhbigquery.NewBigQueryEventStorage(bigQueryQuerier, bigQueryDataSet, logger), nil, nil
	}
}

// createDWHMySQLClient opens a fresh MySQL pool dedicated to the data warehouse.
func (s *server) createDWHMySQLClient(
	ctx context.Context,
	config DataWarehouseMySQLConfig,
	registerer metrics.Registerer,
	logger *zap.Logger,
) (mysql.Client, error) {
	user := config.User
	password := config.Password
	host := config.Host
	port := config.Port
	database := config.Database
	if config.UseMainConnection {
		user = *s.mysqlUser
		password = *s.mysqlPass
		host = *s.mysqlHost
		port = *s.mysqlPort
		database = *s.mysqlDBName
		if host == "" || database == "" || user == "" {
			return nil, fmt.Errorf(
				"data warehouse useMainConnection needs the mysql-user, mysql-host, and mysql-db-name flags",
			)
		}
	}
	if host == "" || database == "" || user == "" {
		return nil, fmt.Errorf("mysql host, database, and user are required for data warehouse connection")
	}
	if port == 0 {
		port = 3306
	}
	opts := []mysql.Option{mysql.WithLogger(logger)}
	// The operational MySQL client registers the shared MySQL metrics; register them here only without it.
	if registerer != nil && *s.operationalDatabaseType == "postgres" {
		opts = append(opts, mysql.WithMetrics(registerer))
	}
	client, err := mysql.NewClient(
		ctx,
		user,
		password,
		host,
		port,
		database,
		opts...,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create data warehouse MySQL client: %w", err)
	}
	logger.Info("Created dedicated MySQL client for data warehouse",
		zap.String("host", host),
		zap.Int("port", port),
		zap.String("database", database),
		zap.String("user", user),
		zap.Bool("useMainConnection", config.UseMainConnection),
	)
	return client, nil
}

// createDWHPostgresClient builds a fresh Postgres client/pool dedicated to the
// data warehouse, independent of the operational postgresClient.
func (s *server) createDWHPostgresClient(
	ctx context.Context,
	config DataWarehousePostgresConfig,
	logger *zap.Logger,
) (postgres.Client, error) {
	if config.Host == "" || config.Database == "" || config.User == "" {
		return nil, fmt.Errorf("postgres host, database, and user are required for data warehouse connection")
	}
	port := config.Port
	if port == 0 {
		port = 5432
	}
	client, err := postgres.NewClient(
		ctx,
		config.User,
		config.Password,
		config.Host,
		port,
		config.Database,
		postgres.WithSSL(postgres.SSLConfig{
			Mode:     config.SSLMode,
			RootCert: config.SSLRootCert,
			Cert:     config.SSLCert,
			Key:      config.SSLKey,
		}),
		postgres.WithLogger(logger),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to create data warehouse Postgres client: %w", err)
	}
	logger.Info("Created Postgres client for data warehouse",
		zap.String("host", config.Host),
		zap.Int("port", port),
		zap.String("database", config.Database),
		zap.String("user", config.User),
	)
	return client, nil
}
