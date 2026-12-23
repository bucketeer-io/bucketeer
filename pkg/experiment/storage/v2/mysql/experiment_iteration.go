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

	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	mysqlstorage "github.com/bucketeer-io/bucketeer/v2/pkg/storage/v2/mysql"
	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

var (
	//go:embed sql/iteration/insert_iteration.sql
	insertIterationSQL string
	//go:embed sql/iteration/update_iteration.sql
	updateIterationSQL string
	//go:embed sql/iteration/select_iterations.sql
	selectIterationsSQL string
	//go:embed sql/iteration/select_iteration.sql
	selectIterationSQL string
)

func (s *experimentStorage) CreateExperimentIteration(
	ctx context.Context,
	it *proto.ExperimentIteration,
	environmentID string,
) error {
	_, err := s.qe.ExecContext(
		ctx,
		insertIterationSQL,
		it.Id,
		it.ExperimentId,
		environmentID,
		it.Sequence,
		it.FeatureVersion,
		v2es.SnapshotJSON{Val: it.FeatureSnapshot},
		v2es.EnrollmentJSON{Val: it.Enrollment},
		it.ResetSamplingSeed,
		int32(it.Status),
		it.StartAt,
		it.StopAt,
		it.StoppedAt,
		it.CreatedBy,
		it.CreatedAt,
		it.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, mysqlstorage.ErrDuplicateEntry) {
			return v2es.ErrExperimentAlreadyExists
		}
		return err
	}
	return nil
}

func (s *experimentStorage) UpdateExperimentIteration(
	ctx context.Context,
	it *proto.ExperimentIteration,
	environmentID string,
) error {
	result, err := s.qe.ExecContext(
		ctx,
		updateIterationSQL,
		it.FeatureVersion,
		v2es.SnapshotJSON{Val: it.FeatureSnapshot},
		v2es.EnrollmentJSON{Val: it.Enrollment},
		int32(it.Status),
		it.StartAt,
		it.StopAt,
		it.StoppedAt,
		it.UpdatedAt,
		it.Id,
		environmentID,
	)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows != 1 {
		return v2es.ErrExperimentUnexpectedAffectedRows
	}
	return nil
}

func (s *experimentStorage) GetExperimentIteration(
	ctx context.Context,
	id, environmentID string,
) (*proto.ExperimentIteration, error) {
	it := &proto.ExperimentIteration{}
	var status int32
	err := s.qe.QueryRowContext(ctx, selectIterationSQL, id, environmentID).Scan(
		&it.Id,
		&it.ExperimentId,
		&it.Sequence,
		&it.FeatureVersion,
		v2es.SnapshotJSONScanner{Val: &it.FeatureSnapshot},
		v2es.EnrollmentJSONScanner{Val: &it.Enrollment},
		&it.ResetSamplingSeed,
		&status,
		&it.StartAt,
		&it.StopAt,
		&it.StoppedAt,
		&it.CreatedBy,
		&it.CreatedAt,
		&it.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, mysqlstorage.ErrNoRows) {
			return nil, v2es.ErrExperimentIterationNotFound
		}
		return nil, err
	}
	it.Status = proto.Experiment_Status(status)
	return it, nil
}

func (s *experimentStorage) ListExperimentIterations(
	ctx context.Context,
	experimentID, environmentID string,
) ([]*proto.ExperimentIteration, error) {
	rows, err := s.qe.QueryContext(ctx, selectIterationsSQL, experimentID, environmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	iterations := []*proto.ExperimentIteration{}
	for rows.Next() {
		it := &proto.ExperimentIteration{}
		var status int32
		if err := rows.Scan(
			&it.Id,
			&it.ExperimentId,
			&it.Sequence,
			&it.FeatureVersion,
			v2es.SnapshotJSONScanner{Val: &it.FeatureSnapshot},
			v2es.EnrollmentJSONScanner{Val: &it.Enrollment},
			&it.ResetSamplingSeed,
			&status,
			&it.StartAt,
			&it.StopAt,
			&it.StoppedAt,
			&it.CreatedBy,
			&it.CreatedAt,
			&it.UpdatedAt,
		); err != nil {
			return nil, err
		}
		it.Status = proto.Experiment_Status(status)
		iterations = append(iterations, it)
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	return iterations, nil
}
