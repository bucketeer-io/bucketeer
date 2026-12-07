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
	"fmt"

	"github.com/bucketeer-io/bucketeer/v2/pkg/feature/domain"
	v2fs "github.com/bucketeer-io/bucketeer/v2/pkg/feature/storage/v2"
	pgstorage "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	//go:embed sql/feature_last_used_info/select_feature_last_used_infos.sql
	selectFeatureLastUsedInfosSQL string
	//go:embed sql/feature_last_used_info/upsert_feature_last_used_info.sql
	upsertFeatureLastUsedInfoSQL string
	//go:embed sql/feature_last_used_info/list_feature_last_used_infos.sql
	listFeatureLastUsedInfosSQL string
)

type featureLastUsedInfoStorage struct {
	qe pgstorage.QueryExecer
}

func NewFeatureLastUsedInfoStorage(qe pgstorage.QueryExecer) v2fs.FeatureLastUsedInfoStorage {
	return &featureLastUsedInfoStorage{qe: qe}
}

func (s *featureLastUsedInfoStorage) GetFeatureLastUsedInfos(
	ctx context.Context,
	ids []string,
	environmentId string,
) ([]*domain.FeatureLastUsedInfo, error) {
	inFilterIDs := make([]interface{}, 0, len(ids))
	for _, id := range ids {
		inFilterIDs = append(inFilterIDs, id)
	}
	whereParts := []pgstorage.WherePart{
		&pgstorage.InFilter{Column: "id", Values: inFilterIDs},
		&pgstorage.Filter{Column: "environment_id", Operator: pgstorage.OperatorEqual, Value: environmentId},
	}
	whereSQL, whereArgs := pgstorage.ConstructWhereSQLString(whereParts)
	query := fmt.Sprintf(selectFeatureLastUsedInfosSQL, whereSQL)
	rows, err := s.qe.QueryContext(
		ctx,
		query,
		whereArgs...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := make([]*proto.FeatureLastUsedInfo, 0, len(ids))
	for rows.Next() {
		flui := proto.FeatureLastUsedInfo{}
		err := rows.Scan(
			&flui.FeatureId,
			&flui.Version,
			&flui.LastUsedAt,
			&flui.ClientOldestVersion,
			&flui.ClientLatestVersion,
			&flui.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		entries = append(entries, &flui)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	domainFeatureLastUsedInfos := make([]*domain.FeatureLastUsedInfo, 0, len(entries))
	for _, e := range entries {
		domainFeatureLastUsedInfos = append(
			domainFeatureLastUsedInfos,
			&domain.FeatureLastUsedInfo{FeatureLastUsedInfo: e},
		)
	}
	return domainFeatureLastUsedInfos, nil
}

func (s *featureLastUsedInfoStorage) UpsertFeatureLastUsedInfo(
	ctx context.Context,
	flui *domain.FeatureLastUsedInfo,
	environmentId string,
) error {
	_, err := s.qe.ExecContext(
		ctx,
		upsertFeatureLastUsedInfoSQL,
		flui.ID(),
		flui.FeatureId,
		flui.Version,
		flui.LastUsedAt,
		flui.ClientOldestVersion,
		flui.ClientLatestVersion,
		flui.CreatedAt,
		environmentId,
	)
	if err != nil {
		return err
	}
	return nil
}

func (s *featureLastUsedInfoStorage) SelectFeatureLastUsedInfos(
	ctx context.Context,
	params v2fs.SelectFeatureLastUsedInfosParams,
) ([]*proto.FeatureLastUsedInfo, error) {
	environmentIDs := make([]interface{}, 0, len(params.EnvironmentIDs))
	for _, id := range params.EnvironmentIDs {
		environmentIDs = append(environmentIDs, id)
	}
	options := &pgstorage.ListOptions{
		Filters: []*pgstorage.Filter{
			{Column: "last_used_at", Operator: pgstorage.OperatorGreaterThanOrEqual, Value: params.LastUsedAfter},
		},
		InFilters: []*pgstorage.InFilter{{Column: "environment_id", Values: environmentIDs}},
	}
	query, whereArgs := pgstorage.ConstructQueryAndWhereArgs(listFeatureLastUsedInfosSQL, options)
	rows, err := s.qe.QueryContext(ctx, query, whereArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	infos := make([]*proto.FeatureLastUsedInfo, 0)
	for rows.Next() {
		info := proto.FeatureLastUsedInfo{}
		if err := rows.Scan(
			&info.FeatureId,
			&info.Version,
			&info.LastUsedAt,
			&info.ClientOldestVersion,
			&info.ClientLatestVersion,
			&info.CreatedAt,
		); err != nil {
			return nil, err
		}
		infos = append(infos, &info)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return infos, nil
}
