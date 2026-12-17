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

package mysql

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	mysqlstorage "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

// activeDays defines the threshold for considering a feature as active.
// Features with no evaluation requests within this period are considered inactive.
const activeDays = 7 * 24 * time.Hour

var (
	//go:embed sql/feature/create_feature.sql
	createFeatureSQLQuery string
	//go:embed sql/feature/update_feature.sql
	updateFeatureSQLQuery string
	//go:embed sql/feature/update_feature_last_used_at.sql
	updateFeatureLastUsedAtSQLQuery string
	//go:embed sql/feature/select_all_environment_features.sql
	selectAllEnvironmentFeaturesSQLQuery string
	//go:embed sql/feature/select_features_by_environment.sql
	selectFeaturesByEnvironmentSQLQuery string
	//go:embed sql/feature/select_feature_environment_states.sql
	selectFeatureEnvironmentStatesSQLQuery string
	//go:embed sql/feature/select_features.sql
	selectFeaturesSQLQuery string
	//go:embed sql/feature/select_features_by_experiment.sql
	selectFeaturesByExperimentSQLQuery string
	//go:embed sql/feature/select_feature_count_by_status.sql
	selectFeatureCountByStatusSQLQuery string
	//go:embed sql/feature/count_features.sql
	countFeatureSQLQuery string
	//go:embed sql/feature/count_features_by_experiment.sql
	countFeaturesByExperimentSQLQuery string
	//go:embed sql/feature/select_feature.sql
	selectFeatureSQLQuery string
	//go:embed sql/feature/select_feature_by_version.sql
	selectFeatureByVersionSQLQuery string
)

type featureStorage struct {
	qe mysqlstorage.QueryExecer
}

func NewFeatureStorage(qe mysqlstorage.QueryExecer) v2fs.FeatureStorage {
	return &featureStorage{qe: qe}
}

func (s *featureStorage) CreateFeature(
	ctx context.Context,
	feature *domain.Feature,
	environmentID string,
) error {
	_, err := s.qe.ExecContext(
		ctx,
		createFeatureSQLQuery,
		feature.Id,
		feature.Name,
		feature.Description,
		feature.Enabled,
		feature.Archived,
		feature.Deleted,
		feature.EvaluationUndelayable,
		feature.Ttl,
		feature.Version,
		feature.CreatedAt,
		feature.UpdatedAt,
		int32(feature.VariationType),
		v2fs.VariationValueSchemaJSONValue(feature.VariationValueSchema),
		mysqlstorage.JSONObject{Val: feature.Variations},
		mysqlstorage.JSONObject{Val: feature.Targets},
		mysqlstorage.JSONObject{Val: feature.Rules},
		mysqlstorage.JSONObject{Val: feature.DefaultStrategy},
		feature.OffVariation,
		mysqlstorage.JSONObject{Val: feature.Tags},
		feature.Maintainer,
		feature.SamplingSeed,
		mysqlstorage.JSONObject{Val: feature.Prerequisites},
		environmentID,
	)
	if err != nil {
		if errors.Is(err, mysqlstorage.ErrDuplicateEntry) {
			return v2fs.ErrFeatureAlreadyExists
		}
		return err
	}
	return nil
}

func (s *featureStorage) UpdateFeature(
	ctx context.Context,
	feature *domain.Feature,
	environmentID string,
) error {
	result, err := s.qe.ExecContext(
		ctx,
		updateFeatureSQLQuery,
		feature.Name,
		feature.Description,
		feature.Enabled,
		feature.Archived,
		feature.Deleted,
		feature.EvaluationUndelayable,
		feature.Ttl,
		feature.Version,
		feature.CreatedAt,
		feature.UpdatedAt,
		int32(feature.VariationType),
		v2fs.VariationValueSchemaJSONValue(feature.VariationValueSchema),
		mysqlstorage.JSONObject{Val: feature.Variations},
		mysqlstorage.JSONObject{Val: feature.Targets},
		mysqlstorage.JSONObject{Val: feature.Rules},
		mysqlstorage.JSONObject{Val: feature.DefaultStrategy},
		feature.OffVariation,
		mysqlstorage.JSONObject{Val: feature.Tags},
		feature.Maintainer,
		feature.SamplingSeed,
		mysqlstorage.JSONObject{Val: feature.Prerequisites},
		feature.Id,
		environmentID,
	)
	if err != nil {
		return err
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rowsAffected != 1 {
		return v2fs.ErrFeatureUnexpectedAffectedRows
	}
	return nil
}

func (s *featureStorage) UpdateFeatureLastUsedAt(
	ctx context.Context,
	id, environmentID string,
	lastUsedAt int64,
) error {
	_, err := s.qe.ExecContext(
		ctx,
		updateFeatureLastUsedAtSQLQuery,
		lastUsedAt,
		id,
		environmentID,
		lastUsedAt,
	)
	return err
}

func (s *featureStorage) GetFeature(
	ctx context.Context,
	id, environmentID string,
) (*domain.Feature, error) {
	return s.getFeature(ctx, selectFeatureSQLQuery, id, environmentID)
}

func (s *featureStorage) GetFeatureForUpdate(
	ctx context.Context,
	id, environmentID string,
) (*domain.Feature, error) {
	return s.getFeature(ctx, selectFeatureSQLQuery+" FOR UPDATE", id, environmentID)
}

func (s *featureStorage) getFeature(
	ctx context.Context,
	query, id, environmentID string,
) (*domain.Feature, error) {
	feature := proto.Feature{}
	feature.AutoOpsSummary = &proto.AutoOpsSummary{}
	var lastUsedAt int64
	err := s.qe.QueryRowContext(
		ctx,
		query,
		id,
		environmentID,
	).Scan(
		&feature.Id,
		&feature.Name,
		&feature.Description,
		&feature.Enabled,
		&feature.Archived,
		&feature.Deleted,
		&feature.EvaluationUndelayable,
		&feature.Ttl,
		&feature.Version,
		&feature.CreatedAt,
		&feature.UpdatedAt,
		&feature.VariationType,
		v2fs.VariationValueSchemaJSONScanner{Val: &feature.VariationValueSchema},
		&mysqlstorage.JSONObject{Val: &feature.Variations},
		&mysqlstorage.JSONObject{Val: &feature.Targets},
		&mysqlstorage.JSONObject{Val: &feature.Rules},
		&mysqlstorage.JSONObject{Val: &feature.DefaultStrategy},
		&feature.OffVariation,
		&mysqlstorage.JSONObject{Val: &feature.Tags},
		&feature.Maintainer,
		&feature.SamplingSeed,
		&mysqlstorage.JSONObject{Val: &feature.Prerequisites},
		&lastUsedAt,
	)
	if err != nil {
		if errors.Is(err, mysqlstorage.ErrNoRows) {
			return nil, v2fs.ErrFeatureNotFound
		}
		return nil, err
	}
	feature.LastUsedAt = lastUsedAt
	feature.LastUsedInfo = newLastUsedInfo(feature.Id, lastUsedAt)
	return &domain.Feature{Feature: &feature}, nil
}

func (s *featureStorage) GetFeatureByVersion(
	ctx context.Context,
	id string, version int32, environmentID string,
) (*domain.Feature, error) {
	feature := proto.Feature{}
	feature.AutoOpsSummary = &proto.AutoOpsSummary{}
	var lastUsedAt int64
	err := s.qe.QueryRowContext(
		ctx,
		selectFeatureByVersionSQLQuery,
		environmentID,
		id,
		version,
	).Scan(
		&mysqlstorage.JSONObject{Val: &feature},
		&lastUsedAt,
	)
	if err != nil {
		if errors.Is(err, mysqlstorage.ErrNoRows) {
			return nil, v2fs.ErrFeatureNotFound
		}
		return nil, err
	}
	feature.LastUsedAt = lastUsedAt
	feature.LastUsedInfo = newLastUsedInfo(feature.Id, lastUsedAt)
	return &domain.Feature{Feature: &feature}, nil
}

func listFeaturesOptionsFromParams(p v2fs.ListFeaturesParams) (*mysqlstorage.ListOptions, error) {
	filters := []*mysqlstorage.FilterV2{
		{
			Column:   "feature.environment_id",
			Operator: mysqlstorage.OperatorEqual,
			Value:    p.EnvironmentID,
		},
	}
	if p.Deleted != nil {
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "feature.deleted",
			Operator: mysqlstorage.OperatorEqual,
			Value:    *p.Deleted,
		})
	}
	if p.Maintainer != "" {
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "feature.maintainer",
			Operator: mysqlstorage.OperatorEqual,
			Value:    p.Maintainer,
		})
	}
	if p.Enabled != nil {
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "feature.enabled",
			Operator: mysqlstorage.OperatorEqual,
			Value:    *p.Enabled,
		})
	}
	if p.Archived != nil {
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "feature.archived",
			Operator: mysqlstorage.OperatorEqual,
			Value:    *p.Archived,
		})
	}
	if p.HasFeatureFlagAsRule != nil {
		// 11 is feature flag rule operator
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "JSON_CONTAINS(JSON_EXTRACT(rules, '$[*].clauses[*].operator'), '11')",
			Operator: mysqlstorage.OperatorEqual,
			Value:    *p.HasFeatureFlagAsRule,
		})
	}

	// Tag JSON filters
	tagValues := make([]interface{}, 0, len(p.Tags))
	for _, tag := range p.Tags {
		tagValues = append(tagValues, tag)
	}
	var jsonFilters []*mysqlstorage.JSONFilter
	if len(tagValues) > 0 {
		jsonFilters = append(jsonFilters, &mysqlstorage.JSONFilter{
			Column: "feature.tags",
			Func:   mysqlstorage.JSONContainsString,
			Values: tagValues,
		})
	}
	if p.HasPrerequisites != nil {
		if *p.HasPrerequisites {
			jsonFilters = append(jsonFilters, &mysqlstorage.JSONFilter{
				Column: "feature.prerequisites",
				Func:   mysqlstorage.JSONLengthGreaterThan,
				Values: []interface{}{"0"},
			})
		} else {
			jsonFilters = append(jsonFilters, &mysqlstorage.JSONFilter{
				Column: "feature.prerequisites",
				Func:   mysqlstorage.JSONLengthSmallerThan,
				Values: []interface{}{"1"},
			})
		}
	}
	existsFilters, orFilters := listFeaturesAutoOpsFilters(p.HasActiveAutoOps, p.HasFinishedAutoOps)

	switch p.Status {
	case proto.FeatureLastUsedInfo_UNKNOWN:
	case proto.FeatureLastUsedInfo_NEW:
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "feature.last_used_at",
			Operator: mysqlstorage.OperatorEqual,
			Value:    0,
		})
	case proto.FeatureLastUsedInfo_ACTIVE:
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "feature.last_used_at",
			Operator: mysqlstorage.OperatorGreaterThanOrEqual,
			Value:    time.Now().Add(-activeDays).Unix(),
		})
	case proto.FeatureLastUsedInfo_NO_ACTIVITY:
		// A flag that has never been evaluated is NEW, not NO_ACTIVITY.
		filters = append(filters, &mysqlstorage.FilterV2{
			Column:   "feature.last_used_at",
			Operator: mysqlstorage.OperatorGreaterThan,
			Value:    0,
		}, &mysqlstorage.FilterV2{
			Column:   "feature.last_used_at",
			Operator: mysqlstorage.OperatorLessThan,
			Value:    time.Now().Add(-activeDays).Unix(),
		})
	}

	// Search query
	var searchQuery *mysqlstorage.SearchQuery
	if p.SearchKeyword != "" {
		searchQuery = &mysqlstorage.SearchQuery{
			Columns: []string{"feature.id", "feature.name", "feature.description"},
			Keyword: p.SearchKeyword,
		}
	}

	// In filters
	var inFilters []*mysqlstorage.InFilter
	if len(p.IDs) > 0 {
		ids := make([]interface{}, 0, len(p.IDs))
		for _, id := range p.IDs {
			ids = append(ids, id)
		}
		inFilters = append(inFilters, &mysqlstorage.InFilter{
			Column: "feature.id",
			Values: ids,
		})
	}

	// Orders
	orders, err := listFeaturesOrders(p.OrderBy, p.OrderDirection)
	if err != nil {
		return nil, err
	}

	// Pagination
	limit := int(p.PageSize)
	cursor := p.Cursor
	if cursor == "" {
		cursor = "0"
	}
	offset, err := strconv.Atoi(cursor)
	if err != nil {
		return nil, v2fs.ErrInvalidListFeaturesCursor
	}

	return &mysqlstorage.ListOptions{
		Limit:         limit,
		Offset:        offset,
		Filters:       filters,
		JSONFilters:   jsonFilters,
		ExistsFilters: existsFilters,
		InFilters:     inFilters,
		OrFilters:     orFilters,
		SearchQuery:   searchQuery,
		Orders:        orders,
	}, nil
}

// Status sets used to classify auto operations.
//   - active:   WAITING (0), RUNNING (1)   -> still going to fire or firing now
//   - finished: FINISHED (2), STOPPED (3)  -> will not fire again
//
// Both AutoOpsRule.auto_ops_status and ProgressiveRollout.status share these
// integer values and are stored in the `status` column.
const (
	autoOpsActiveStatuses   = "(0, 1)"
	autoOpsFinishedStatuses = "(2, 3)"
)

func listFeaturesAutoOpsFilters(
	hasActive *bool,
	hasFinished *bool,
) ([]*mysqlstorage.ExistsFilter, []*mysqlstorage.OrFilter) {
	var existsFilters []*mysqlstorage.ExistsFilter
	var orFilters []*mysqlstorage.OrFilter
	if hasActive != nil {
		ex, or := buildAutoOpsStatusFilter(*hasActive, autoOpsActiveStatuses)
		existsFilters = append(existsFilters, ex...)
		orFilters = append(orFilters, or...)
	}
	if hasFinished != nil {
		ex, or := buildAutoOpsStatusFilter(*hasFinished, autoOpsFinishedStatuses)
		existsFilters = append(existsFilters, ex...)
		orFilters = append(orFilters, or...)
	}
	return existsFilters, orFilters
}

func buildAutoOpsStatusFilter(
	want bool,
	statuses string,
) ([]*mysqlstorage.ExistsFilter, []*mysqlstorage.OrFilter) {
	autoOpsRuleSubquery := "SELECT 1 FROM auto_ops_rule aor " +
		"WHERE aor.feature_id = feature.id " +
		"AND aor.environment_id = feature.environment_id " +
		"AND aor.deleted = 0 " +
		"AND aor.status IN " + statuses
	progressiveRolloutSubquery := "SELECT 1 FROM ops_progressive_rollout opr " +
		"WHERE opr.feature_id = feature.id " +
		"AND opr.environment_id = feature.environment_id " +
		"AND opr.status IN " + statuses
	if want {
		return nil, []*mysqlstorage.OrFilter{
			{
				Queries: []mysqlstorage.WherePart{
					&mysqlstorage.ExistsFilter{Subquery: autoOpsRuleSubquery},
					&mysqlstorage.ExistsFilter{Subquery: progressiveRolloutSubquery},
				},
			},
		}
	}
	return []*mysqlstorage.ExistsFilter{
		{Subquery: autoOpsRuleSubquery, NotExists: true},
		{Subquery: progressiveRolloutSubquery, NotExists: true},
	}, nil
}

func listFeaturesOrders(
	orderBy proto.ListFeaturesRequest_OrderBy,
	orderDirection proto.ListFeaturesRequest_OrderDirection,
) ([]*mysqlstorage.Order, error) {
	var column string
	switch orderBy {
	case proto.ListFeaturesRequest_DEFAULT,
		proto.ListFeaturesRequest_NAME:
		column = "feature.name"
	case proto.ListFeaturesRequest_CREATED_AT:
		column = "feature.created_at"
	case proto.ListFeaturesRequest_UPDATED_AT:
		column = "feature.updated_at"
	case proto.ListFeaturesRequest_TAGS:
		column = "feature.tags"
	case proto.ListFeaturesRequest_ENABLED:
		column = "feature.enabled"
	case proto.ListFeaturesRequest_AUTO_OPS:
		column = "(progressive_rollout_count + schedule_count + kill_switch_count)"
	default:
		return nil, v2fs.ErrInvalidListFeaturesOrderBy
	}
	direction := mysqlstorage.OrderDirectionAsc
	if orderDirection == proto.ListFeaturesRequest_DESC {
		direction = mysqlstorage.OrderDirectionDesc
	}
	return []*mysqlstorage.Order{mysqlstorage.NewOrder(column, direction)}, nil
}

func (s *featureStorage) ListFeatures(
	ctx context.Context,
	p v2fs.ListFeaturesParams,
) ([]*proto.Feature, int, int64, error) {
	options, err := listFeaturesOptionsFromParams(p)
	if err != nil {
		return nil, 0, 0, err
	}
	query, whereArgs := mysqlstorage.ConstructQueryAndWhereArgs(selectFeaturesSQLQuery, options)
	rows, err := s.qe.QueryContext(ctx, query, whereArgs...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var limit, offset int
	if options != nil {
		limit = options.Limit
		offset = options.Offset
	}
	features := make([]*proto.Feature, 0, limit)
	for rows.Next() {
		feature := proto.Feature{}
		feature.AutoOpsSummary = &proto.AutoOpsSummary{}
		var lastUsedAt int64
		err := rows.Scan(
			&feature.Id,
			&feature.Name,
			&feature.Description,
			&feature.Enabled,
			&feature.Archived,
			&feature.Deleted,
			&feature.EvaluationUndelayable,
			&feature.Ttl,
			&feature.Version,
			&feature.CreatedAt,
			&feature.UpdatedAt,
			&feature.VariationType,
			v2fs.VariationValueSchemaJSONScanner{Val: &feature.VariationValueSchema},
			&mysqlstorage.JSONObject{Val: &feature.Variations},
			&mysqlstorage.JSONObject{Val: &feature.Targets},
			&mysqlstorage.JSONObject{Val: &feature.Rules},
			&mysqlstorage.JSONObject{Val: &feature.DefaultStrategy},
			&feature.OffVariation,
			&mysqlstorage.JSONObject{Val: &feature.Tags},
			&feature.Maintainer,
			&feature.SamplingSeed,
			&mysqlstorage.JSONObject{Val: &feature.Prerequisites},
			&feature.AutoOpsSummary.ProgressiveRolloutCount,
			&feature.AutoOpsSummary.ScheduleCount,
			&feature.AutoOpsSummary.KillSwitchCount,
			&lastUsedAt,
		)
		if err != nil {
			return nil, 0, 0, err
		}
		feature.LastUsedAt = lastUsedAt
		feature.LastUsedInfo = newLastUsedInfo(feature.Id, lastUsedAt)
		features = append(features, &feature)
	}
	if rows.Err() != nil {
		return nil, 0, 0, rows.Err()
	}
	nextOffset := offset + len(features)
	var totalCount int64
	countQuery, countWhereArgs := mysqlstorage.ConstructCountQuery(countFeatureSQLQuery, options)
	err = s.qe.QueryRowContext(ctx, countQuery, countWhereArgs...).Scan(&totalCount)
	if err != nil {
		return nil, 0, 0, err
	}
	return features, nextOffset, totalCount, nil
}

func (s *featureStorage) GetFeatureSummary(
	ctx context.Context,
	environmentID string,
) (*proto.FeatureSummary, error) {
	var countByStatus proto.FeatureSummary
	err := s.qe.QueryRowContext(ctx, selectFeatureCountByStatusSQLQuery, environmentID).Scan(
		&countByStatus.Total,
		&countByStatus.Active,
		&countByStatus.Inactive,
	)
	if err != nil {
		return nil, err
	}
	return &countByStatus, nil
}

func (s *featureStorage) ListFeaturesFilteredByExperiment(
	ctx context.Context,
	p v2fs.ListFeaturesFilteredByExperimentParams,
) ([]*proto.Feature, int, int64, error) {
	options, err := listFeaturesOptionsFromParams(p.ListFeaturesParams)
	if err != nil {
		return nil, 0, 0, err
	}
	if options.NullFilters == nil {
		options.NullFilters = make([]*mysqlstorage.NullFilter, 0, 1)
	}
	options.NullFilters = append(options.NullFilters, &mysqlstorage.NullFilter{
		Column: "experiment.id",
		IsNull: !p.HasExperiment,
	})

	query, whereArgs := mysqlstorage.ConstructQueryAndWhereArgs(selectFeaturesByExperimentSQLQuery, options)
	rows, err := s.qe.QueryContext(ctx, query, whereArgs...)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	var limit, offset int
	if options != nil {
		limit = options.Limit
		offset = options.Offset
	}
	features := make([]*proto.Feature, 0, limit)
	for rows.Next() {
		feature := proto.Feature{}
		feature.AutoOpsSummary = &proto.AutoOpsSummary{}
		var lastUsedAt int64
		err := rows.Scan(
			&feature.Id,
			&feature.Name,
			&feature.Description,
			&feature.Enabled,
			&feature.Archived,
			&feature.Deleted,
			&feature.EvaluationUndelayable,
			&feature.Ttl,
			&feature.Version,
			&feature.CreatedAt,
			&feature.UpdatedAt,
			&feature.VariationType,
			v2fs.VariationValueSchemaJSONScanner{Val: &feature.VariationValueSchema},
			&mysqlstorage.JSONObject{Val: &feature.Variations},
			&mysqlstorage.JSONObject{Val: &feature.Targets},
			&mysqlstorage.JSONObject{Val: &feature.Rules},
			&mysqlstorage.JSONObject{Val: &feature.DefaultStrategy},
			&feature.OffVariation,
			&mysqlstorage.JSONObject{Val: &feature.Tags},
			&feature.Maintainer,
			&feature.SamplingSeed,
			&mysqlstorage.JSONObject{Val: &feature.Prerequisites},
			&feature.AutoOpsSummary.ProgressiveRolloutCount,
			&feature.AutoOpsSummary.ScheduleCount,
			&feature.AutoOpsSummary.KillSwitchCount,
			&lastUsedAt,
		)
		if err != nil {
			return nil, 0, 0, err
		}
		feature.LastUsedAt = lastUsedAt
		feature.LastUsedInfo = newLastUsedInfo(feature.Id, lastUsedAt)
		features = append(features, &feature)
	}
	if rows.Err() != nil {
		return nil, 0, 0, rows.Err()
	}
	nextOffset := offset + len(features)
	var totalCount int64
	countQuery, countWhereArgs := mysqlstorage.ConstructCountQuery(countFeaturesByExperimentSQLQuery, options)
	err = s.qe.QueryRowContext(ctx, countQuery, countWhereArgs...).Scan(&totalCount)
	if err != nil {
		return nil, 0, 0, err
	}
	return features, nextOffset, totalCount, nil
}

func (s *featureStorage) ListFeaturesByEnvironment(
	ctx context.Context,
	environmentID string,
) ([]*proto.Feature, error) {
	rows, err := s.qe.QueryContext(ctx, selectFeaturesByEnvironmentSQLQuery, environmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	features := make([]*proto.Feature, 0)
	for rows.Next() {
		feature := proto.Feature{}
		err := rows.Scan(
			&feature.Id,
			&feature.Name,
			&feature.Description,
			&feature.Enabled,
			&feature.Archived,
			&feature.Deleted,
			&feature.Version,
			&feature.CreatedAt,
			&feature.UpdatedAt,
			&feature.VariationType,
			v2fs.VariationValueSchemaJSONScanner{Val: &feature.VariationValueSchema},
			&mysqlstorage.JSONObject{Val: &feature.Variations},
			&mysqlstorage.JSONObject{Val: &feature.Targets},
			&mysqlstorage.JSONObject{Val: &feature.Rules},
			&mysqlstorage.JSONObject{Val: &feature.DefaultStrategy},
			&feature.OffVariation,
			&mysqlstorage.JSONObject{Val: &feature.Tags},
			&feature.Maintainer,
			&feature.SamplingSeed,
			&mysqlstorage.JSONObject{Val: &feature.Prerequisites},
		)
		if err != nil {
			return nil, err
		}
		features = append(features, &feature)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	return features, nil
}

func (s *featureStorage) ListFeatureEnvironmentStates(
	ctx context.Context,
	id string,
	environmentIDs []string,
) ([]*v2fs.FeatureEnvironmentState, error) {
	// An empty IN filter is dropped from the WHERE clause, which would match
	// the flag ID in every environment. Return early instead.
	if len(environmentIDs) == 0 {
		return []*v2fs.FeatureEnvironmentState{}, nil
	}
	inFilterEnvironmentIDs := make([]interface{}, 0, len(environmentIDs))
	for _, environmentID := range environmentIDs {
		inFilterEnvironmentIDs = append(inFilterEnvironmentIDs, environmentID)
	}
	whereParts := []mysqlstorage.WherePart{
		mysqlstorage.NewFilter("id", "=", id),
		mysqlstorage.NewInFilter("environment_id", inFilterEnvironmentIDs),
		mysqlstorage.NewFilter("deleted", "=", false),
	}
	whereSQL, whereArgs := mysqlstorage.ConstructWhereSQLString(whereParts)
	query := fmt.Sprintf(selectFeatureEnvironmentStatesSQLQuery, whereSQL)
	rows, err := s.qe.QueryContext(ctx, query, whereArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	states := make([]*v2fs.FeatureEnvironmentState, 0, len(environmentIDs))
	for rows.Next() {
		state := v2fs.FeatureEnvironmentState{}
		if err := rows.Scan(
			&state.EnvironmentID,
			&state.Enabled,
			&state.Archived,
		); err != nil {
			return nil, err
		}
		states = append(states, &state)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	return states, nil
}

func (s *featureStorage) ListAllEnvironmentFeatures(
	ctx context.Context,
) ([]*proto.EnvironmentFeature, error) {
	rows, err := s.qe.QueryContext(ctx, selectAllEnvironmentFeaturesSQLQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	envFeatures := map[string][]*proto.Feature{}
	for rows.Next() {
		feature := proto.Feature{}
		var envID string
		err := rows.Scan(
			&envID,
			&feature.Id,
			&feature.Name,
			&feature.Description,
			&feature.Enabled,
			&feature.Archived,
			&feature.Deleted,
			&feature.Version,
			&feature.CreatedAt,
			&feature.UpdatedAt,
			&feature.VariationType,
			v2fs.VariationValueSchemaJSONScanner{Val: &feature.VariationValueSchema},
			&mysqlstorage.JSONObject{Val: &feature.Variations},
			&mysqlstorage.JSONObject{Val: &feature.Targets},
			&mysqlstorage.JSONObject{Val: &feature.Rules},
			&mysqlstorage.JSONObject{Val: &feature.DefaultStrategy},
			&feature.OffVariation,
			&mysqlstorage.JSONObject{Val: &feature.Tags},
			&feature.Maintainer,
			&feature.SamplingSeed,
			&mysqlstorage.JSONObject{Val: &feature.Prerequisites},
		)
		if err != nil {
			return nil, err
		}
		envFeatures[envID] = append(envFeatures[envID], &feature)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	envFts := make([]*proto.EnvironmentFeature, 0, len(envFeatures))
	for key, fts := range envFeatures {
		envFeature := &proto.EnvironmentFeature{
			EnvironmentId: key,
			Features:      fts,
		}
		envFts = append(envFts, envFeature)
	}
	return envFts, nil
}

// newLastUsedInfo returns nil when the flag has never been evaluated,
// so callers keep treating a nil LastUsedInfo as a new flag.
func newLastUsedInfo(featureID string, lastUsedAt int64) *proto.FeatureLastUsedInfo {
	if lastUsedAt == 0 {
		return nil
	}
	return &proto.FeatureLastUsedInfo{
		FeatureId:  featureID,
		LastUsedAt: lastUsedAt,
	}
}
