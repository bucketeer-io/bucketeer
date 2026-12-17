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

package v2

import (
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	goproto "google.golang.org/protobuf/proto"

	proto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

func TestSnapshotJSONScanner(t *testing.T) {
	t.Parallel()
	snapshot := &proto.FeatureSnapshot{
		Variations:   []*featureproto.Variation{{Id: "v1", Value: "a"}, {Id: "v2", Value: "b"}},
		Rules:        []*featureproto.Rule{{Id: "rule-1"}},
		SamplingSeed: "seed",
	}
	column, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(snapshot)
	require.NoError(t, err)
	patterns := []struct {
		desc     string
		src      interface{}
		expected *proto.FeatureSnapshot
	}{
		{desc: "NULL is no snapshot", src: nil, expected: nil},
		{desc: "bytes", src: column, expected: snapshot},
		{desc: "string", src: string(column), expected: snapshot},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			var actual *proto.FeatureSnapshot
			require.NoError(t, SnapshotJSONScanner{Val: &actual}.Scan(p.src))
			if p.expected == nil {
				assert.Nil(t, actual)
				return
			}
			assert.True(t, goproto.Equal(p.expected, actual))
		})
	}
}

func TestSnapshotJSONValue(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc     string
		snapshot *proto.FeatureSnapshot
	}{
		{desc: "no snapshot is NULL", snapshot: nil},
		{
			desc: "a snapshot",
			snapshot: &proto.FeatureSnapshot{
				Variations:   []*featureproto.Variation{{Id: "v1", Value: "a"}, {Id: "v2", Value: "b"}},
				Rules:        []*featureproto.Rule{{Id: "rule-1"}},
				SamplingSeed: "seed",
			},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			value, err := SnapshotJSON{Val: p.snapshot}.Value()
			require.NoError(t, err)
			var actual *proto.FeatureSnapshot
			require.NoError(t, SnapshotJSONScanner{Val: &actual}.Scan(value))
			if p.snapshot == nil {
				assert.Nil(t, value)
				assert.Nil(t, actual)
				return
			}
			assert.True(t, goproto.Equal(p.snapshot, actual))
		})
	}
}
