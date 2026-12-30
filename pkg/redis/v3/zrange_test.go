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

package v3

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZRangeByScoreWithScores(t *testing.T) {
	t.Parallel()
	mr := miniredis.RunT(t)
	client, err := NewClient(mr.Addr(), WithRedisMode(RedisModeStandalone))
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	for i, member := range []string{"a", "b", "c", "d"} {
		_, err := mr.ZAdd("index", float64(i), member)
		require.NoError(t, err)
	}
	patterns := []struct {
		desc          string
		key           string
		min, max      string
		offset, count int64
		want          []goredis.Z
	}{
		{desc: "the range includes max", key: "index", min: "-inf", max: "2", count: 10, want: []goredis.Z{{Member: "a", Score: 0}, {Member: "b", Score: 1}, {Member: "c", Score: 2}}},
		{desc: "count", key: "index", min: "-inf", max: "+inf", count: 2, want: []goredis.Z{{Member: "a", Score: 0}, {Member: "b", Score: 1}}},
		{desc: "offset", key: "index", min: "-inf", max: "+inf", offset: 3, count: 2, want: []goredis.Z{{Member: "d", Score: 3}}},
		{desc: "missing key", key: "missing", min: "-inf", max: "+inf", count: 2, want: []goredis.Z{}},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			got, err := client.ZRangeByScoreWithScores(context.Background(), p.key, p.min, p.max, p.offset, p.count)
			require.NoError(t, err)
			assert.Equal(t, p.want, got)
		})
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.ZRangeByScoreWithScores(ctx, "index", "-inf", "+inf", 0, 10)
	assert.ErrorIs(t, err, context.Canceled)
}
