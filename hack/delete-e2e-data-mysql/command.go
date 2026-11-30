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
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
)

const (
	envNamespace   = "e2e"
	organizationID = "e2e"
	prefixTestName = "e2e-test"
)

var (
	targetEntities = []*mysqlE2EInfo{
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
	targetEntitiesInOrganization = []*mysqlE2EInfo{
		{table: "account_v2", targetField: "email"},
	}
	// Tables written by test/e2e/holdout in the environments it creates
	// (named "<prefix>-holdout-env-<id>", in the project of the shared e2e
	// environment). Rows are matched by environment, children before
	// parents, then the environments themselves are deleted.
	holdoutEnvironmentTables = []string{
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

const holdoutEnvironmentNameSuffix = "holdout-env-"

type mysqlE2EInfo struct {
	table       string
	targetField string
}

type command struct {
	*kingpin.CmdClause
	mysqlUser   *string
	mysqlPass   *string
	mysqlHost   *string
	mysqlPort   *int
	mysqlDBName *string
	testID      *string
}

func registerCommand(r cli.CommandRegistry, p cli.ParentCommand) *command {
	cmd := p.Command("delete", "delete e2e data")
	command := &command{
		CmdClause:   cmd,
		mysqlUser:   cmd.Flag("mysql-user", "MySQL user.").Required().String(),
		mysqlPass:   cmd.Flag("mysql-pass", "MySQL password.").Required().String(),
		mysqlHost:   cmd.Flag("mysql-host", "MySQL host.").Required().String(),
		mysqlPort:   cmd.Flag("mysql-port", "MySQL port.").Required().Int(),
		mysqlDBName: cmd.Flag("mysql-db-name", "MySQL database name.").Required().String(),
		testID:      cmd.Flag("test-id", "Test ID.").String(),
	}
	r.RegisterCommand(command)
	return command
}

func (c *command) Run(ctx context.Context, metrics metrics.Metrics, logger *zap.Logger) error {
	client, err := c.createMySQLClient(ctx, logger)
	if err != nil {
		logger.Error("Failed to create mysql client", zap.Error(err))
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
	for _, table := range holdoutEnvironmentTables {
		query, args := c.constructDeleteQueryForHoldoutEnvironments(table)
		if _, err := client.ExecContext(ctx, query, args...); err != nil {
			logger.Error("Failed to delete data in holdout environments", zap.Error(err), zap.String("table", table))
			return err
		}
	}
	query, args := c.constructDeleteHoldoutEnvironmentsQuery()
	if _, err := client.ExecContext(ctx, query, args...); err != nil {
		logger.Error("Failed to delete holdout environments", zap.Error(err))
		return err
	}
	logger.Info("Done")
	return nil
}

func (c *command) createMySQLClient(
	ctx context.Context,
	logger *zap.Logger,
) (mysql.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return mysql.NewClient(
		ctx,
		*c.mysqlUser, *c.mysqlPass, *c.mysqlHost,
		*c.mysqlPort,
		*c.mysqlDBName,
		mysql.WithLogger(logger),
	)
}

func (c *command) constructDeleteQuery(target *mysqlE2EInfo) (query string, args []interface{}) {
	if target.targetField != "" && *c.testID != "" {
		query = fmt.Sprintf(`
			DELETE FROM
				%s
			WHERE
				environment_id = ? AND
				%s LIKE ?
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
			environment_id = ?
	`, target.table)
	args = []interface{}{
		envNamespace,
	}
	return
}

func (c *command) constructDeleteQueryForOrganization(target *mysqlE2EInfo) (query string, args []interface{}) {
	if target.targetField != "" && *c.testID != "" {
		query = fmt.Sprintf(`
			DELETE FROM
				%s
			WHERE
			    name != 'localenv' AND -- to avoid deleting the service account used for e2e test
				organization_id = ? AND
				%s LIKE ?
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
			organization_id = ?
		AND
		    name != 'localenv' -- to avoid deleting the service account used for e2e test
	`, target.table)
	args = []interface{}{
		organizationID,
	}
	return
}

// holdoutEnvironmentNamePattern matches the environments created by
// test/e2e/holdout: "e2e-test-<test-id>-holdout-env-<id>" when a test ID is
// given, otherwise every "e2e-test-...holdout-env-<id>". The test ID is
// escaped so LIKE metacharacters in it ("_" and "%") match literally and a
// run such as "run_1" cannot select the environment of "run-1".
func (c *command) holdoutEnvironmentNamePattern() string {
	if *c.testID != "" {
		return prefixTestName + "-" + escapeLikePattern(*c.testID) + "-" + holdoutEnvironmentNameSuffix + "%"
	}
	return prefixTestName + "-%" + holdoutEnvironmentNameSuffix + "%"
}

// escapeLikePattern escapes the LIKE metacharacters and the escape character
// itself, matching the ESCAPE clause used by holdoutEnvironmentsSubquery.
func escapeLikePattern(s string) string {
	return strings.NewReplacer(
		likeEscapeChar, likeEscapeChar+likeEscapeChar,
		"%", likeEscapeChar+"%",
		"_", likeEscapeChar+"_",
	).Replace(s)
}

const likeEscapeChar = `\`

// holdoutEnvironmentsSubquery selects the holdout environments created by
// test/e2e/holdout: matched by name and limited to the project of the shared
// e2e environment, so a same-named environment elsewhere is never touched.
// The project lookup is wrapped in a derived table so the statement is also
// valid when environment_v2 itself is the delete target.
const holdoutEnvironmentsSubquery = `
	SELECT id FROM environment_v2
	WHERE
		name LIKE ? ESCAPE '\\' AND
		project_id = (
			SELECT project_id FROM (
				SELECT project_id FROM environment_v2 WHERE id = ?
			) AS shared_environment
		)
`

func (c *command) constructDeleteQueryForHoldoutEnvironments(table string) (query string, args []interface{}) {
	query = fmt.Sprintf(`
		DELETE FROM
			%s
		WHERE
			environment_id IN (%s)
	`, table, holdoutEnvironmentsSubquery)
	args = []interface{}{c.holdoutEnvironmentNamePattern(), envNamespace}
	return
}

func (c *command) constructDeleteHoldoutEnvironmentsQuery() (query string, args []interface{}) {
	query = fmt.Sprintf(`
		DELETE FROM
			environment_v2
		WHERE
			id IN (SELECT id FROM (%s) AS holdout_environments)
	`, holdoutEnvironmentsSubquery)
	args = []interface{}{c.holdoutEnvironmentNamePattern(), envNamespace}
	return
}
