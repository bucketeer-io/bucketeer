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

package postgres

import (
	"context"
	_ "embed"
	"time"

	"go.uber.org/zap"

	dwhdatabase "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/storage/v2/dwh_database"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
)

var (
	//go:embed sql/evaluation_event.sql
	evaluationEventSQL string

	//go:embed sql/goal_event.sql
	goalEventSQL string

	//go:embed sql/user_evaluation.sql
	userEvaluationSQL string
)

type eventStorage struct {
	qe     postgres.QueryExecer
	logger *zap.Logger
}

func NewPostgresEventStorage(qe postgres.QueryExecer, logger *zap.Logger) dwhdatabase.EventStorage {
	return &eventStorage{
		qe:     qe,
		logger: logger.Named("postgres-dwh-event-storage"),
	}
}

func (es *eventStorage) QueryEvaluationCount(
	ctx context.Context,
	environmentId string,
	startAt,
	endAt time.Time,
	featureID string,
	featureVersion int32,
) ([]*dwhdatabase.EvaluationEventCount, error) {
	rows, err := es.qe.QueryContext(
		ctx,
		evaluationEventSQL,
		startAt,
		endAt,
		environmentId,
		featureID,
		featureVersion,
	)
	if err != nil {
		es.logger.Error(
			"Failed to query evaluation count",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.Time("startAt", startAt),
				zap.Time("endAt", endAt),
				zap.String("featureId", featureID),
				zap.Int32("featureVersion", featureVersion),
			)...,
		)
		return nil, err
	}
	defer rows.Close()

	results := make([]*dwhdatabase.EvaluationEventCount, 0)
	for rows.Next() {
		var ec dwhdatabase.EvaluationEventCount
		if err := rows.Scan(&ec.VariationID, &ec.EvaluationUser, &ec.EvaluationTotal); err != nil {
			es.logger.Error(
				"Failed to scan evaluation event count",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
				)...,
			)
			return nil, err
		}
		results = append(results, &ec)
	}

	if err := rows.Err(); err != nil {
		es.logger.Error(
			"Error after scanning evaluation event counts",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, err
	}

	return results, nil
}

func (es *eventStorage) QueryGoalCount(
	ctx context.Context,
	environmentId string,
	startAt,
	endAt time.Time,
	goalID,
	featureID string,
	featureVersion int32,
) ([]*dwhdatabase.GoalEventCount, error) {
	rows, err := es.qe.QueryContext(
		ctx,
		goalEventSQL,
		startAt,
		endAt,
		environmentId,
		goalID,
		featureID,
		featureVersion,
		// $7: winsorization percentile as a fraction in [0,1] for
		// PERCENTILE_CONT.
		float64(dwhdatabase.DefaultValueCapPercentile)/100.0,
	)
	if err != nil {
		es.logger.Error(
			"Failed to query goal count",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentId),
				zap.Time("startAt", startAt),
				zap.Time("endAt", endAt),
				zap.String("goalId", goalID),
				zap.String("featureId", featureID),
				zap.Int32("featureVersion", featureVersion),
			)...,
		)
		return nil, err
	}
	defer rows.Close()

	results := make([]*dwhdatabase.GoalEventCount, 0)
	for rows.Next() {
		var gc dwhdatabase.GoalEventCount
		if err := rows.Scan(
			&gc.VariationID,
			&gc.GoalUser,
			&gc.GoalTotal,
			&gc.GoalValueTotal,
			&gc.GoalValueMean,
			&gc.GoalValueVariance,
		); err != nil {
			es.logger.Error(
				"Failed to scan goal event count",
				log.FieldsFromIncomingContext(ctx).AddFields(
					zap.Error(err),
				)...,
			)
			return nil, err
		}
		results = append(results, &gc)
	}

	if err := rows.Err(); err != nil {
		es.logger.Error(
			"Error after scanning goal event counts",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, err
	}

	return results, nil
}

func (es *eventStorage) QueryUserEvaluation(
	ctx context.Context,
	environmentID,
	userID,
	featureID string,
	featureVersion int32,
	experimentStartAt,
	experimentEndAt,
	asOf time.Time,
) (*dwhdatabase.UserEvaluation, error) {
	rows, err := es.qe.QueryContext(
		ctx,
		userEvaluationSQL,
		environmentID,
		featureID,
		featureVersion,
		userID,
		experimentStartAt,
		experimentEndAt,
		asOf,
	)
	if err != nil {
		es.logger.Error(
			"Failed to query user evaluation",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", environmentID),
				zap.String("userId", userID),
				zap.String("featureId", featureID),
				zap.Int32("featureVersion", featureVersion),
				zap.Time("experimentStartAt", experimentStartAt),
				zap.Time("experimentEndAt", experimentEndAt),
				zap.Time("asOf", asOf),
			)...,
		)
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, dwhdatabase.ErrPostgresNoResultsFound
	}

	var ue dwhdatabase.UserEvaluation
	if err := rows.Scan(
		&ue.UserID,
		&ue.FeatureID,
		&ue.FeatureVersion,
		&ue.VariationID,
		&ue.Reason,
		&ue.Timestamp,
	); err != nil {
		es.logger.Error(
			"Failed to scan user evaluation",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, err
	}

	if rows.Next() {
		return nil, dwhdatabase.ErrPostgresUnexpectedMultipleResults
	}

	if err := rows.Err(); err != nil {
		es.logger.Error(
			"Error after scanning user evaluation",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
			)...,
		)
		return nil, err
	}

	return &ue, nil
}
