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

package main

import (
	"context"

	"go.uber.org/zap"
	"gopkg.in/alecthomas/kingpin.v2"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cli"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	redisv3 "github.com/bucketeer-io/bucketeer/v2/pkg/redis/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/subscriber/goalretry"
)

type command struct {
	*kingpin.CmdClause
	redisAddr     *string
	redisPassword *string
	redisMode     *string
	redisDB       *int
	environmentID *string
	scanCount     *int64

	redisTLSEnabled            *bool
	redisTLSCACert             *string
	redisTLSCert               *string
	redisTLSKey                *string
	redisTLSInsecureSkipVerify *bool
}

func registerCommand(r cli.CommandRegistry, p cli.ParentCommand) *command {
	cmd := p.Command("delete", "Delete Redis goal event retry keys for a specific environment")
	command := &command{
		CmdClause:     cmd,
		redisAddr:     cmd.Flag("redis-addr", "Redis server address (host:port).").Required().String(),
		redisPassword: cmd.Flag("redis-password", "Redis password.").Default("").String(),
		redisMode: cmd.Flag("redis-mode", "Redis client mode: cluster, standalone, or auto.").
			Default("auto").String(),
		redisDB:       cmd.Flag("redis-db", "Redis logical database index. Ignored in cluster mode.").Default("0").Int(),
		environmentID: cmd.Flag("environment-id", "Environment ID to delete retry keys for.").Required().String(),
		scanCount:     cmd.Flag("scan-count", "Number of index entries to read per iteration.").Default("100").Int64(),
		redisTLSEnabled: cmd.Flag(
			"redis-tls-enabled",
			"Enable TLS when connecting to the Redis server.",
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
	}
	r.RegisterCommand(command)
	return command
}

func (c *command) Run(ctx context.Context, metrics metrics.Metrics, logger *zap.Logger) error {
	logger.Info("Starting Redis retry keys deletion",
		zap.String("redis-addr", *c.redisAddr),
		zap.String("environment-id", *c.environmentID),
	)

	opts := []redisv3.Option{
		redisv3.WithLogger(logger),
		redisv3.WithRedisMode(redisv3.RedisMode(*c.redisMode)),
		redisv3.WithDB(*c.redisDB),
		redisv3.WithTLS(redisv3.TLSConfig{
			Enabled:            *c.redisTLSEnabled,
			CACert:             *c.redisTLSCACert,
			Cert:               *c.redisTLSCert,
			Key:                *c.redisTLSKey,
			InsecureSkipVerify: *c.redisTLSInsecureSkipVerify,
		}),
	}
	if *c.redisPassword != "" {
		opts = append(opts, redisv3.WithPassword(*c.redisPassword))
	}

	client, err := redisv3.NewClient(*c.redisAddr, opts...)
	if err != nil {
		logger.Error("Failed to create Redis client", zap.Error(err))
		return err
	}
	defer client.Close()

	totalDeleted := 0
	for partition := range goalretry.PartitionCount {
		deleted, err := deletePartition(ctx, client, partition, *c.environmentID, *c.scanCount, logger)
		totalDeleted += deleted
		if err != nil {
			logger.Error("Failed to delete the retry keys of a partition",
				zap.Int("partition", partition),
				zap.Int("total-deleted", totalDeleted),
				zap.Error(err),
			)
			return err
		}
	}

	if totalDeleted == 0 {
		logger.Info("No retry keys found", zap.String("environment-id", *c.environmentID))
	} else {
		logger.Info("Successfully deleted Redis retry keys",
			zap.Int("total-deleted", totalDeleted),
			zap.String("environment-id", *c.environmentID),
		)
	}

	return nil
}

// deletePartition deletes the events of the environment in the partition,
// with their index entries, and returns how many it deleted.
func deletePartition(
	ctx context.Context,
	client redisv3.Client,
	partition int,
	environmentID string,
	pageSize int64,
	logger *zap.Logger,
) (int, error) {
	deleted := 0
	err := goalretry.ForEach(ctx, client, partition, pageSize, func(key goalretry.Key) error {
		if env, _, ok := key.IDs(); !ok || env != environmentID {
			return nil
		}
		if err := goalretry.Delete(ctx, client, key); err != nil {
			return err
		}
		deleted++
		logger.Debug("Deleted key", zap.Stringer("key", key))
		return nil
	})
	return deleted, err
}
