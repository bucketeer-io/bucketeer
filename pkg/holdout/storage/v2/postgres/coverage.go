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
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	"github.com/bucketeer-io/bucketeer/v2/pkg/holdout/domain"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	pgstorage "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/postgres"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

var (
	//go:embed sql/holdout/select_coverage_entries.sql
	selectCoverageEntriesSQL string
	//go:embed sql/holdout/count_coverage_entries.sql
	countCoverageEntriesSQL string
	//go:embed sql/holdout/upsert_coverage_dismissal.sql
	upsertCoverageDismissalSQL string
	//go:embed sql/holdout/select_coverage_dismissal.sql
	selectCoverageDismissalSQL string
	//go:embed sql/holdout/delete_coverage_dismissals.sql
	deleteCoverageDismissalsSQL string
)

// The coverage statements take the group, the environment and the two ends
// of the period as $1 to $4, so the conditions appended to them start at $5.
const (
	coverageDismissedCondition    = " AND d.feature_id IS NOT NULL"
	coverageNotDismissedCondition = " AND d.feature_id IS NULL"
	coverageFeatureCondition      = " AND f.id = $5"
	coverageOrderAndPage          = " ORDER BY f.created_at DESC, f.id ASC LIMIT $5 OFFSET $6"
)

func (s *holdoutStorage) ListCoverageEntries(
	ctx context.Context,
	params v2hs.ListCoverageEntriesParams,
) ([]*domain.CoverageEntry, int, int64, error) {
	offset, err := v2hs.CoverageOffset(params.Cursor)
	if err != nil {
		return nil, 0, 0, err
	}
	condition := coverageDismissedFilter(params.Dismissed)
	rows, err := s.qe.QueryContext(
		ctx,
		selectCoverageEntriesSQL+condition+coverageOrderAndPage,
		params.GroupID,
		params.EnvironmentID,
		params.CreatedFrom,
		params.CreatedBefore,
		params.PageSize,
		offset,
	)
	if err != nil {
		return nil, 0, 0, err
	}
	defer rows.Close()
	entries := make([]*domain.CoverageEntry, 0, params.PageSize)
	for rows.Next() {
		entry, err := scanCoverageEntry(rows, params.GroupID, params.EnvironmentID)
		if err != nil {
			return nil, 0, 0, err
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	var total int64
	if err := s.qe.QueryRowContext(
		ctx,
		countCoverageEntriesSQL+condition,
		params.GroupID,
		params.EnvironmentID,
		params.CreatedFrom,
		params.CreatedBefore,
	).Scan(&total); err != nil {
		return nil, 0, 0, err
	}
	return entries, offset + len(entries), total, nil
}

func (s *holdoutStorage) GetCoverageEntry(
	ctx context.Context,
	params v2hs.GetCoverageEntryParams,
) (*domain.CoverageEntry, error) {
	entry, err := scanCoverageEntry(s.qe.QueryRowContext(
		ctx,
		selectCoverageEntriesSQL+coverageFeatureCondition,
		params.GroupID,
		params.EnvironmentID,
		params.CreatedFrom,
		params.CreatedBefore,
		params.FeatureID,
	), params.GroupID, params.EnvironmentID)
	if err != nil {
		if errors.Is(err, pgstorage.ErrNoRows) {
			return nil, v2hs.ErrCoverageEntryNotFound
		}
		return nil, err
	}
	return entry, nil
}

func (s *holdoutStorage) UpsertCoverageDismissal(ctx context.Context, dismissal *domain.CoverageDismissal) error {
	_, err := s.qe.ExecContext(
		ctx,
		upsertCoverageDismissalSQL,
		dismissal.HoldoutGroupId,
		dismissal.EnvironmentId,
		dismissal.FeatureId,
		dismissal.Note,
		dismissal.DismissedBy,
		dismissal.DismissedAt,
	)
	return err
}

func (s *holdoutStorage) GetCoverageDismissal(
	ctx context.Context,
	environmentID, groupID, featureID string,
) (*domain.CoverageDismissal, error) {
	dismissal := &proto.HoldoutGroupCoverageDismissal{}
	err := s.qe.QueryRowContext(ctx, selectCoverageDismissalSQL, groupID, environmentID, featureID).Scan(
		&dismissal.HoldoutGroupId,
		&dismissal.FeatureId,
		&dismissal.EnvironmentId,
		&dismissal.Note,
		&dismissal.DismissedBy,
		&dismissal.DismissedAt,
	)
	if err != nil {
		if errors.Is(err, pgstorage.ErrNoRows) {
			return nil, v2hs.ErrCoverageDismissalNotFound
		}
		return nil, err
	}
	return &domain.CoverageDismissal{HoldoutGroupCoverageDismissal: dismissal}, nil
}

func (s *holdoutStorage) DeleteCoverageDismissals(
	ctx context.Context,
	environmentID, groupID string,
	featureIDs []string,
) error {
	if len(featureIDs) == 0 {
		return nil
	}
	placeholders := make([]string, len(featureIDs))
	args := make([]interface{}, 0, len(featureIDs)+2)
	args = append(args, groupID, environmentID)
	for i, id := range featureIDs {
		placeholders[i] = fmt.Sprintf("$%d", i+3)
		args = append(args, id)
	}
	_, err := s.qe.ExecContext(
		ctx,
		fmt.Sprintf(deleteCoverageDismissalsSQL, strings.Join(placeholders, ", ")),
		args...,
	)
	return err
}

// coverageDismissedFilter returns the condition that ends the WHERE clause
// of the coverage statements for the dismissed filter.
func coverageDismissedFilter(dismissed *bool) string {
	if dismissed == nil {
		return ""
	}
	if *dismissed {
		return coverageDismissedCondition
	}
	return coverageNotDismissedCondition
}

func scanCoverageEntry(sc rowScanner, groupID, environmentID string) (*domain.CoverageEntry, error) {
	entry := &proto.HoldoutGroupCoverageEntry{}
	var (
		note        sql.NullString
		dismissedBy sql.NullString
		dismissedAt sql.NullInt64
	)
	if err := sc.Scan(
		&entry.FeatureId,
		&entry.FeatureName,
		&entry.FeatureCreatedAt,
		&entry.FeatureEnabled,
		&entry.FeatureMaintainer,
		&entry.RemovedAt,
		&note,
		&dismissedBy,
		&dismissedAt,
	); err != nil {
		return nil, err
	}
	// The three columns come from the dismissal row of the LEFT JOIN and are
	// NULL together when the flag is not dismissed.
	if dismissedAt.Valid {
		entry.Dismissal = &proto.HoldoutGroupCoverageDismissal{
			HoldoutGroupId: groupID,
			FeatureId:      entry.FeatureId,
			EnvironmentId:  environmentID,
			Note:           note.String,
			DismissedBy:    dismissedBy.String,
			DismissedAt:    dismissedAt.Int64,
		}
	}
	return &domain.CoverageEntry{HoldoutGroupCoverageEntry: entry}, nil
}
