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
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"
	"gopkg.in/alecthomas/kingpin.v2"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cli"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
)

const (
	envNamespace   = "e2e"
	organizationID = "e2e"
	prefixTestName = "e2e-test"
)

var (
	targetEntities = []*postgresE2EInfo{
		{table: "subscription", targetField: "name"},
		{table: "holdout_group_feature", targetField: "feature_id"},
		{table: "holdout_group", targetField: "name"},
		{table: "experiment_result", targetField: ""},
		{table: "push", targetField: "name"},
		{table: "ops_count", targetField: ""},
		{table: "auto_ops_rule", targetField: "feature_id"},
		{table: "segment_user", targetField: "user_id"},
		{table: "segment", targetField: "name"},
		{table: "goal", targetField: "id"},
		{table: "experiment", targetField: "feature_id"},
		{table: "tag", targetField: "name"},
		{table: "ops_progressive_rollout", targetField: "feature_id"},
		{table: "flag_trigger", targetField: "description"},
		{table: "code_reference", targetField: "feature_id"},
		{table: "scheduled_feature_change", targetField: "feature_id"},
		{table: "feature", targetField: "id"},
		{table: "api_key", targetField: "name"},
	}
	targetEntitiesInOrganization = []*postgresE2EInfo{
		{table: "account_v2", targetField: "email"},
	}
	// Tables written by the e2e tests in the environments they create
	// (named "<prefix>-<kind>-env-<id>", such as the holdout and the feature
	// clone suites, in the project of the shared e2e environment). Rows are
	// matched by environment, children before parents, then the environments
	// themselves are deleted.
	e2eEnvironmentTables = []string{
		"holdout_group_coverage_dismissal",
		"holdout_group_feature",
		"holdout_group_segment_user",
		"holdout_group_scheduled_transition_failure",
		"holdout_group",
		"experiment_result",
		"experiment",
		"goal",
		"segment_user",
		"segment",
		"tag",
		"feature",
		"api_key",
		"audit_log",
	}
)

// Name suffixes of the environments the e2e tests create, after
// "e2e-test[-<test id>]-".
var e2eEnvironmentKinds = []string{"holdout-env-", "clone-env-", "lifecycle-env-"}

type postgresE2EInfo struct {
	table       string
	targetField string
}

type command struct {
	*kingpin.CmdClause
	postgresUser   *string
	postgresPass   *string
	postgresHost   *string
	postgresPort   *int
	postgresDBName *string
	testID         *string
}

func registerCommand(r cli.CommandRegistry, p cli.ParentCommand) *command {
	cmd := p.Command("delete", "delete e2e data")
	command := &command{
		CmdClause:      cmd,
		postgresUser:   cmd.Flag("postgres-user", "PostgreSQL user.").Required().String(),
		postgresPass:   cmd.Flag("postgres-pass", "PostgreSQL password.").Required().String(),
		postgresHost:   cmd.Flag("postgres-host", "PostgreSQL host.").Required().String(),
		postgresPort:   cmd.Flag("postgres-port", "PostgreSQL port.").Required().Int(),
		postgresDBName: cmd.Flag("postgres-db-name", "PostgreSQL database name.").Required().String(),
		testID:         cmd.Flag("test-id", "Test ID.").String(),
	}
	r.RegisterCommand(command)
	return command
}

func (c *command) Run(ctx context.Context, metrics metrics.Metrics, logger *zap.Logger) error {
	client, err := c.createPostgresClient(ctx, logger)
	if err != nil {
		logger.Error("Failed to create postgres client", zap.Error(err))
		return err
	}
	defer client.Close()
	for _, target := range targetEntities {
		query, args := c.constructDeleteQuery(target)
		_, err := client.ExecContext(
			ctx,
			query,
			args...,
		)
		if err != nil {
			logger.Error("Failed to delete data", zap.Error(err), zap.String("table", target.table))
			return err
		}
	}
	for _, target := range targetEntitiesInOrganization {
		query, args := c.constructDeleteQueryForOrganization(target)
		_, err := client.ExecContext(
			ctx,
			query,
			args...,
		)
		if err != nil {
			logger.Error("Failed to delete data in organization", zap.Error(err), zap.String("table", target.table))
			return err
		}
	}
	for _, table := range e2eEnvironmentTables {
		query, args := c.constructDeleteQueryForE2EEnvironments(table)
		if _, err := client.ExecContext(ctx, query, args...); err != nil {
			logger.Error("Failed to delete data in e2e environments", zap.Error(err), zap.String("table", table))
			return err
		}
	}
	query, args := c.constructDeleteE2EEnvironmentsQuery()
	if _, err := client.ExecContext(ctx, query, args...); err != nil {
		logger.Error("Failed to delete e2e environments", zap.Error(err))
		return err
	}
	logger.Info("Done")
	return nil
}

func (c *command) createPostgresClient(
	ctx context.Context,
	logger *zap.Logger,
) (postgres.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return postgres.NewClient(
		ctx,
		*c.postgresUser, *c.postgresPass, *c.postgresHost,
		*c.postgresPort,
		*c.postgresDBName,
		postgres.WithLogger(logger),
	)
}

func (c *command) constructDeleteQuery(target *postgresE2EInfo) (query string, args []interface{}) {
	if target.targetField != "" && *c.testID != "" {
		query = fmt.Sprintf(`
			DELETE FROM
				%s
			WHERE
				environment_id = $1 AND
				%s LIKE $2
		`, target.table, target.targetField)
		args = []interface{}{
			envNamespace,
			prefixTestName + "-" + *c.testID + "%",
		}
		return
	}
	query = fmt.Sprintf(`
		DELETE FROM
			%s
		WHERE
			environment_id = $1
	`, target.table)
	args = []interface{}{
		envNamespace,
	}
	return
}

func (c *command) constructDeleteQueryForOrganization(target *postgresE2EInfo) (query string, args []interface{}) {
	if target.targetField != "" && *c.testID != "" {
		query = fmt.Sprintf(`
			DELETE FROM
				%s
			WHERE
			    name != 'localenv' AND -- to avoid deleting the service account used for e2e test
				organization_id = $1 AND
				%s LIKE $2
		`, target.table, target.targetField)
		args = []interface{}{
			organizationID,
			prefixTestName + "-" + *c.testID + "%",
		}
		return
	}
	query = fmt.Sprintf(`
		DELETE FROM
			%s
		WHERE
			organization_id = $1
		AND
		    name != 'localenv' -- to avoid deleting the service account used for e2e test
	`, target.table)
	args = []interface{}{
		organizationID,
	}
	return
}

// e2eEnvironmentNamePatterns matches the environments created by the e2e
// tests, one pattern per kind: "e2e-test-<test-id>-<kind>-env-<id>" when a
// test ID is given, otherwise every "e2e-test-...<kind>-env-<id>". The test
// ID is escaped so LIKE metacharacters in it ("_" and "%") match literally
// and a run such as "run_1" cannot select the environment of "run-1".
func (c *command) e2eEnvironmentNamePatterns() []string {
	prefix := prefixTestName + "-%"
	if *c.testID != "" {
		prefix = prefixTestName + "-" + escapeLikePattern(*c.testID) + "-"
	}
	patterns := make([]string, 0, len(e2eEnvironmentKinds))
	for _, kind := range e2eEnvironmentKinds {
		patterns = append(patterns, prefix+kind+"%")
	}
	return patterns
}

// escapeLikePattern escapes the LIKE metacharacters and the escape character
// itself, matching the ESCAPE clause used by e2eEnvironmentsSubquery.
func escapeLikePattern(s string) string {
	return strings.NewReplacer(
		likeEscapeChar, likeEscapeChar+likeEscapeChar,
		"%", likeEscapeChar+"%",
		"_", likeEscapeChar+"_",
	).Replace(s)
}

const likeEscapeChar = `\`

// e2eEnvironmentsSubquery selects the environments created by the e2e tests:
// matched by name and limited to the project of the shared e2e environment,
// so a same-named environment elsewhere is never touched.
// The project lookup is wrapped in a derived table so the statement is also
// valid when environment_v2 itself is the delete target.
func (c *command) e2eEnvironmentsSubquery() (query string, args []interface{}) {
	patterns := c.e2eEnvironmentNamePatterns()
	likes := make([]string, 0, len(patterns))
	for i, pattern := range patterns {
		likes = append(likes, fmt.Sprintf(`name LIKE $%d ESCAPE '\'`, i+1))
		args = append(args, pattern)
	}
	query = fmt.Sprintf(`
	SELECT id FROM environment_v2
	WHERE
		(%s) AND
		project_id = (
			SELECT project_id FROM (
				SELECT project_id FROM environment_v2 WHERE id = $%d
			) AS shared_environment
		)
	`, strings.Join(likes, " OR "), len(patterns)+1)
	args = append(args, envNamespace)
	return
}

func (c *command) constructDeleteQueryForE2EEnvironments(table string) (query string, args []interface{}) {
	subquery, args := c.e2eEnvironmentsSubquery()
	query = fmt.Sprintf(`
		DELETE FROM
			%s
		WHERE
			environment_id IN (%s)
	`, table, subquery)
	return
}

func (c *command) constructDeleteE2EEnvironmentsQuery() (query string, args []interface{}) {
	subquery, args := c.e2eEnvironmentsSubquery()
	query = fmt.Sprintf(`
		DELETE FROM
			environment_v2
		WHERE
			id IN (SELECT id FROM (%s) AS e2e_environments)
	`, subquery)
	return
}
