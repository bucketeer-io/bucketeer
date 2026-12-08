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

package api

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"

	holdoutjob "github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs/holdout"
	v2hs "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2"
	holdoutstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/holdout/storage/v2/mock"
	batchproto "github.com/bucketeer-io/bucketeer/v2/proto/batch"
)

func TestHoldoutSegmentSnapshotDeleter(t *testing.T) {
	t.Parallel()
	request := &batchproto.BatchJobRequest{
		Job: batchproto.BatchJob_HoldoutSegmentSnapshotDeleter,
	}

	t.Run("runs the job", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		storage := holdoutstoragemock.NewMockHoldoutStorage(controller)
		storage.EXPECT().
			NextSegmentUserSnapshot(gomock.Any(), v2hs.SegmentUserSnapshot{}).
			Return(nil, nil)
		service := &batchService{
			holdoutSegmentSnapshotDeleter: holdoutjob.NewHoldoutSegmentSnapshotDeleter(storage),
			logger:                        zap.NewNop(),
		}
		resp, err := service.ExecuteBatchJob(createContextWithServiceToken(t), request)
		require.NoError(t, err)
		assert.NotNil(t, resp)
	})
	t.Run("returns the error of the job", func(t *testing.T) {
		t.Parallel()
		controller := gomock.NewController(t)
		storage := holdoutstoragemock.NewMockHoldoutStorage(controller)
		storage.EXPECT().
			NextSegmentUserSnapshot(gomock.Any(), v2hs.SegmentUserSnapshot{}).
			Return(nil, errors.New("db"))
		service := &batchService{
			holdoutSegmentSnapshotDeleter: holdoutjob.NewHoldoutSegmentSnapshotDeleter(storage),
			logger:                        zap.NewNop(),
		}
		resp, err := service.ExecuteBatchJob(createContextWithServiceToken(t), request)
		assert.EqualError(t, err, "db")
		assert.Nil(t, resp)
	})
}
