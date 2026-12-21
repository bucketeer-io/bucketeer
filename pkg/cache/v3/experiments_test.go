// Copyright 2026 The Bucketeer Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
package v3

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	cachemock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/mock"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

func TestEvictExperiments(t *testing.T) {
	t.Parallel()
	key := fmt.Sprintf("%s:%s", environmentId, experimentsKind)
	genKey := fmt.Sprintf("{%s:%s}:gen", environmentId, experimentsKind)
	deleteErr := errors.New("delete failed")
	experiments := &exproto.Experiments{Experiments: []*exproto.Experiment{{Id: "experiment"}}}

	t.Run("redis backend removes both keys", func(t *testing.T) {
		t.Parallel()
		mr, backing := newMiniRedisCache(t)
		c := NewExperimentsCache(backing)
		accepted, err := c.PutIfNewer(experiments, environmentId, 1)
		require.NoError(t, err)
		require.True(t, accepted)
		require.True(t, mr.Exists(key))
		require.True(t, mr.Exists(genKey))

		require.NoError(t, c.Evict(environmentId))
		assert.False(t, mr.Exists(key))
		assert.False(t, mr.Exists(genKey))
	})
	t.Run("uses the atomic pair delete, never two single deletes", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		backing := cachemock.NewMockMultiGetDeleteCountCache(ctrl)
		backing.EXPECT().DeleteWithGeneration(key, genKey).Return(nil)
		backing.EXPECT().Delete(gomock.Any()).Times(0)
		c := NewExperimentsCache(backing)
		assert.NoError(t, c.Evict(environmentId))
	})
	t.Run("delete failure is returned", func(t *testing.T) {
		t.Parallel()
		ctrl := gomock.NewController(t)
		backing := cachemock.NewMockMultiGetDeleteCountCache(ctrl)
		backing.EXPECT().DeleteWithGeneration(key, genKey).Return(deleteErr)
		c := NewExperimentsCache(backing)
		assert.Equal(t, deleteErr, c.Evict(environmentId))
	})
}
