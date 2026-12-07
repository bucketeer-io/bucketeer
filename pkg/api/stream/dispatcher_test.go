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

package stream

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/anypb"

	domaineventproto "github.com/bucketeer-io/bucketeer/v2/proto/event/domain"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

type testConnSpec struct {
	envID string
	tag   string
}

// snapshotConnCounts captures d.conns as env -> tag -> conn count under lock so tests
// can assert the internal shape without races.
func snapshotConnCounts(d *Dispatcher) map[string]map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string]map[string]int{}
	for env, tagConns := range d.conns {
		inner := map[string]int{}
		for tag, conns := range tagConns {
			inner[tag] = len(conns)
		}
		out[env] = inner
	}
	return out
}

func TestDispatcherRegister(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		clients        []testConnSpec
		wantConnCounts map[string]map[string]int
	}{
		{
			name:           "single conn",
			clients:        []testConnSpec{{"env-1", "tag-A"}},
			wantConnCounts: map[string]map[string]int{"env-1": {"tag-A": 1}},
		},
		{
			name:           "multiple conns same env+tag",
			clients:        []testConnSpec{{"env-1", "tag-A"}, {"env-1", "tag-A"}},
			wantConnCounts: map[string]map[string]int{"env-1": {"tag-A": 2}},
		},
		{
			name:           "multiple tags same env",
			clients:        []testConnSpec{{"env-1", "tag-A"}, {"env-1", "tag-B"}},
			wantConnCounts: map[string]map[string]int{"env-1": {"tag-A": 1, "tag-B": 1}},
		},
		{
			name:    "multiple envs",
			clients: []testConnSpec{{"env-1", "tag-A"}, {"env-2", "tag-A"}},
			wantConnCounts: map[string]map[string]int{
				"env-1": {"tag-A": 1},
				"env-2": {"tag-A": 1},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := NewDispatcher(10000, nil, zap.NewNop())
			for _, r := range tc.clients {
				_, cancel, err := d.register(r.envID, r.tag, "source1")
				require.NoError(t, err)
				defer cancel()
			}
			assert.Equal(t, tc.wantConnCounts, snapshotConnCounts(d))
		})
	}
}

func TestDispatcherRegisterMaxConns(t *testing.T) {
	t.Parallel()
	cases := []struct {
		desc       string
		maxConns   int
		register   int
		wantErrors int
	}{
		{
			desc:       "within limit",
			maxConns:   3,
			register:   3,
			wantErrors: 0,
		},
		{
			desc:       "exceeds limit",
			maxConns:   2,
			register:   5,
			wantErrors: 3,
		},
	}
	for _, tc := range cases {
		t.Run(tc.desc, func(t *testing.T) {
			t.Parallel()
			d := NewDispatcher(tc.maxConns, nil, zap.NewNop())
			var errCount int
			for i := 0; i < tc.register; i++ {
				_, cancel, err := d.register("env-1", "tag-A", "source1")
				if err != nil {
					errCount++
					assert.ErrorIs(t, err, errTooManyConnections)
				} else {
					defer cancel()
				}
			}
			assert.Equal(t, tc.wantErrors, errCount)
		})
	}
}

func TestDispatcherActiveConns(t *testing.T) {
	t.Parallel()
	d := NewDispatcher(100, nil, zap.NewNop())
	assert.Equal(t, 0, d.ActiveConns())

	_, dereg1, err := d.register("env-1", "tag-A", "src")
	require.NoError(t, err)
	_, dereg2, err := d.register("env-1", "tag-B", "src")
	require.NoError(t, err)
	assert.Equal(t, 2, d.ActiveConns())

	dereg1()
	assert.Equal(t, 1, d.ActiveConns())

	dereg2()
	assert.Equal(t, 0, d.ActiveConns())
}

func TestDispatcherRegisterSlotFreedByDeregister(t *testing.T) {
	t.Parallel()
	maxConns := 1
	d := NewDispatcher(maxConns, nil, zap.NewNop())
	_, cancel1, err := d.register("env-1", "tag-A", "source1")
	require.NoError(t, err)

	_, _, err = d.register("env-1", "tag-A", "source1")
	assert.ErrorIs(t, err, errTooManyConnections)

	cancel1() // conns: 1->0

	_, cancel3, err := d.register("env-1", "tag-A", "source1")
	require.NoError(t, err)
	defer cancel3()
}

func TestDispatcherShutdown(t *testing.T) {
	t.Parallel()
	d := NewDispatcher(10000, nil, zap.NewNop())

	d.Shutdown()
	// Second call must not panic.
	d.Shutdown()

	select {
	case <-d.shutdownCh:
	default:
		t.Fatal("shutdownCh must be closed after Shutdown")
	}
}

func TestDispatcherDeregister(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name           string
		conns          map[string]map[string]int
		deregister     testConnSpec
		wantConnCounts map[string]map[string]int
	}{
		{
			name:           "deregister single conn empties map",
			conns:          map[string]map[string]int{"env-1": {"tag-A": 1}},
			deregister:     testConnSpec{"env-1", "tag-A"},
			wantConnCounts: map[string]map[string]int{},
		},
		{
			name:           "deregister one of two same-key conns leaves other",
			conns:          map[string]map[string]int{"env-1": {"tag-A": 2}},
			deregister:     testConnSpec{"env-1", "tag-A"},
			wantConnCounts: map[string]map[string]int{"env-1": {"tag-A": 1}},
		},
		{
			name:           "emptying a tag removes the tag entry",
			conns:          map[string]map[string]int{"env-1": {"tag-A": 1, "tag-B": 1}},
			deregister:     testConnSpec{"env-1", "tag-A"},
			wantConnCounts: map[string]map[string]int{"env-1": {"tag-B": 1}},
		},
		{
			name:           "emptying an env removes the env entry",
			conns:          map[string]map[string]int{"env-1": {"tag-A": 1}, "env-2": {"tag-A": 1}},
			deregister:     testConnSpec{"env-1", "tag-A"},
			wantConnCounts: map[string]map[string]int{"env-2": {"tag-A": 1}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := NewDispatcher(10000, nil, zap.NewNop())
			cancels := make(map[testConnSpec]func())
			for env, tagConns := range tc.conns {
				for tag := range tagConns {
					for i := 0; i < tagConns[tag]; i++ {
						_, cancel, err := d.register(env, tag, "source1")
						require.NoError(t, err)
						defer cancel()
						cancels[testConnSpec{env, tag}] = cancel
					}
				}
			}
			cancels[tc.deregister]()
			assert.Equal(t, tc.wantConnCounts, snapshotConnCounts(d))
		})
	}
}

func TestDispatcherDispatch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		conns []testConnSpec
		event event
		// expected: parallel to conns; true if the conn at the same index should receive the event
		wantRecv []bool
	}{
		{
			name:     "matches env+tag",
			conns:    []testConnSpec{{"env-1", "tag-A"}},
			event:    event{environmentID: "env-1", tags: []string{"tag-A"}},
			wantRecv: []bool{true},
		},
		{
			name:     "other env not reached",
			conns:    []testConnSpec{{"env-1", "tag-A"}, {"env-2", "tag-A"}},
			event:    event{environmentID: "env-1", tags: []string{"tag-A"}},
			wantRecv: []bool{true, false},
		},
		{
			name:     "empty tags fan out within env",
			conns:    []testConnSpec{{"env-1", "tag-A"}, {"env-1", "tag-B"}},
			event:    event{environmentID: "env-1"},
			wantRecv: []bool{true, true},
		},
		{
			name:     "other tag not reached",
			conns:    []testConnSpec{{"env-1", "tag-A"}, {"env-1", "tag-B"}},
			event:    event{environmentID: "env-1", tags: []string{"tag-A"}},
			wantRecv: []bool{true, false},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := NewDispatcher(10000, nil, zap.NewNop())
			chs := make([]<-chan event, len(tc.conns))
			for i, c := range tc.conns {
				ch, cancel, err := d.register(c.envID, c.tag, "source1")
				require.NoError(t, err)
				defer cancel()
				chs[i] = ch
			}

			d.dispatch(tc.event)

			for i, c := range tc.conns {
				if tc.wantRecv[i] {
					select {
					case got := <-chs[i]:
						assert.Equal(t, tc.event.environmentID, got.environmentID)
						assert.Equal(t, tc.event.tags, got.tags)
						assert.False(t, got.dispatchedAt.IsZero())
					case <-time.After(time.Second):
						t.Fatalf("conn[%d] (env=%s tag=%s) expected event", i, c.envID, c.tag)
					}
					continue
				}
				select {
				case <-chs[i]:
					t.Fatalf("conn[%d] (env=%s tag=%s) must not receive event", i, c.envID, c.tag)
				case <-time.After(50 * time.Millisecond):
				}
			}
		})
	}
}

func TestDispatcherHandleEvent(t *testing.T) {
	t.Parallel()
	const envID = "env-1"
	patterns := []struct {
		desc         string
		event        *domaineventproto.Event
		clientTag    string
		wantDispatch bool
		wantTags     []string
	}{
		{
			desc: "feature updated dispatches with affected tags",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_FEATURE,
				Type:          domaineventproto.Event_FEATURE_UPDATED,
				EnvironmentId: envID,
				EntityData:    featureTagsJSON(t, "android"),
			},
			clientTag:    "android",
			wantDispatch: true,
			wantTags:     []string{"android"},
		},
		{
			desc: "feature enabled dispatches",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_FEATURE,
				Type:          domaineventproto.Event_FEATURE_ENABLED,
				EnvironmentId: envID,
				EntityData:    featureTagsJSON(t, "android"),
			},
			clientTag:    "android",
			wantDispatch: true,
			wantTags:     []string{"android"},
		},
		{
			desc: "feature disabled dispatches",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_FEATURE,
				Type:          domaineventproto.Event_FEATURE_DISABLED,
				EnvironmentId: envID,
				EntityData:    featureTagsJSON(t, "android"),
			},
			clientTag:    "android",
			wantDispatch: true,
			wantTags:     []string{"android"},
		},
		{
			desc: "feature created is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_FEATURE,
				Type:          domaineventproto.Event_FEATURE_CREATED,
				EnvironmentId: envID,
				EntityData:    featureTagsJSON(t, "android"),
			},
			clientTag:    "android",
			wantDispatch: false,
		},
		{
			desc: "feature archived is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_FEATURE,
				Type:          domaineventproto.Event_FEATURE_ARCHIVED,
				EnvironmentId: envID,
				EntityData:    featureTagsJSON(t, "android"),
			},
			clientTag:    "android",
			wantDispatch: false,
		},
		{
			desc: "segment succeeded upload dispatches env-wide",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_SEGMENT,
				Type:          domaineventproto.Event_SEGMENT_BULK_UPLOAD_USERS_STATUS_CHANGED,
				EnvironmentId: envID,
				Data:          segmentStatusData(t, featureproto.Segment_SUCEEDED),
			},
			clientTag:    "android",
			wantDispatch: true,
			wantTags:     nil,
		},
		{
			desc: "segment upload still uploading is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_SEGMENT,
				Type:          domaineventproto.Event_SEGMENT_BULK_UPLOAD_USERS_STATUS_CHANGED,
				EnvironmentId: envID,
				Data:          segmentStatusData(t, featureproto.Segment_UPLOADING),
			},
			clientTag: "android",
		},
		{
			desc: "segment upload failed is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_SEGMENT,
				Type:          domaineventproto.Event_SEGMENT_BULK_UPLOAD_USERS_STATUS_CHANGED,
				EnvironmentId: envID,
				Data:          segmentStatusData(t, featureproto.Segment_FAILED),
			},
			clientTag: "android",
		},
		{
			desc: "segment non-bulk-upload type is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_SEGMENT,
				Type:          domaineventproto.Event_SEGMENT_CREATED,
				EnvironmentId: envID,
				Data:          segmentStatusData(t, featureproto.Segment_SUCEEDED),
			},
			clientTag: "android",
		},
		{
			desc: "segment event with nil data is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_SEGMENT,
				Type:          domaineventproto.Event_SEGMENT_BULK_UPLOAD_USERS_STATUS_CHANGED,
				EnvironmentId: envID,
				Data:          nil,
			},
			clientTag: "android",
		},
		{
			desc: "holdout started notifies every open stream",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				Type:          domaineventproto.Event_HOLDOUT_GROUP_STARTED,
				EnvironmentId: envID,
			},
			clientTag:    "android",
			wantDispatch: true,
			wantTags:     nil,
		},
		{
			desc: "holdout stopped notifies every open stream",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				Type:          domaineventproto.Event_HOLDOUT_GROUP_STOPPED,
				EnvironmentId: envID,
			},
			clientTag:    "android",
			wantDispatch: true,
			wantTags:     nil,
		},
		{
			desc: "holdout target change notifies every open stream",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				Type:          domaineventproto.Event_HOLDOUT_GROUP_FEATURE_ADDED,
				EnvironmentId: envID,
			},
			clientTag:    "ios",
			wantDispatch: true,
			wantTags:     nil,
		},
		{
			desc: "holdout created is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				Type:          domaineventproto.Event_HOLDOUT_GROUP_CREATED,
				EnvironmentId: envID,
			},
			clientTag: "android",
		},
		{
			desc: "holdout coverage entry dismissed is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				Type:          domaineventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED,
				EnvironmentId: envID,
			},
			clientTag: "android",
		},
		{
			desc: "holdout coverage entry restored is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_HOLDOUT_GROUP,
				Type:          domaineventproto.Event_HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED,
				EnvironmentId: envID,
			},
			clientTag: "android",
		},
		{
			desc: "unknown entity type is ignored",
			event: &domaineventproto.Event{
				EntityType:    domaineventproto.Event_GOAL,
				Type:          domaineventproto.Event_GOAL_CREATED,
				EnvironmentId: envID,
			},
			clientTag: "android",
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			d := NewDispatcher(10000, nil, zap.NewNop())
			ch, cancel, err := d.register(envID, p.clientTag, "source1")
			require.NoError(t, err)
			defer cancel()

			d.HandleEvent(p.event)

			select {
			case got := <-ch:
				require.True(t, p.wantDispatch, "unexpected dispatch")
				assert.Equal(t, envID, got.environmentID)
				assert.Equal(t, p.wantTags, got.tags)
			case <-time.After(100 * time.Millisecond):
				require.False(t, p.wantDispatch, "expected dispatch but none occurred")
			}
		})
	}
}

func segmentStatusData(t *testing.T, status featureproto.Segment_Status) *anypb.Any {
	t.Helper()
	data, err := anypb.New(&domaineventproto.SegmentBulkUploadUsersStatusChangedEvent{
		SegmentId: "seg-1",
		Status:    status,
	})
	require.NoError(t, err)
	return data
}

func TestDispatcherAffectedTags(t *testing.T) {
	t.Parallel()
	patterns := []struct {
		desc     string
		entity   string
		previous string
		expected []string
	}{
		{
			desc:     "both empty",
			entity:   "",
			previous: "",
			expected: nil,
		},
		{
			desc:     "only current",
			entity:   featureTagsJSON(t, "android", "ios"),
			previous: "",
			expected: []string{"android", "ios"},
		},
		{
			desc:     "only previous",
			entity:   "",
			previous: featureTagsJSON(t, "android"),
			expected: []string{"android"},
		},
		{
			desc:     "union of added and removed tags",
			entity:   featureTagsJSON(t, "android"),
			previous: featureTagsJSON(t, "android", "ios"),
			expected: []string{"android", "ios"},
		},
		{
			desc:     "deduplicates overlapping tags",
			entity:   featureTagsJSON(t, "android", "ios"),
			previous: featureTagsJSON(t, "ios", "web"),
			expected: []string{"android", "ios", "web"},
		},
		{
			desc:     "invalid json yields no tags",
			entity:   "{not json",
			previous: "",
			expected: nil,
		},
	}
	d := &Dispatcher{logger: zap.NewNop()}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			tags := d.featureChangeOf(&domaineventproto.Event{
				EntityData:         p.entity,
				PreviousEntityData: p.previous,
			}).tags
			got := affectedTags(map[string]*featureChange{"flag-A": {tags: tags}}, nil)
			sort.Strings(got)
			sort.Strings(p.expected)
			assert.Equal(t, p.expected, got)
		})
	}
}

func TestDispatcherAffectedTagsWithPrerequisites(t *testing.T) {
	t.Parallel()
	// dependency: C -> B -> A
	flagA := &featureproto.Feature{
		Id:   "flag-A",
		Tags: []string{"server", "web"},
	}
	flagB := &featureproto.Feature{
		Id:   "flag-B",
		Tags: []string{"ios", "server"},
		Prerequisites: []*featureproto.Prerequisite{
			{FeatureId: "flag-A", VariationId: "var-1"},
		},
	}
	flagC := &featureproto.Feature{
		Id:   "flag-C",
		Tags: []string{"android"},
		Prerequisites: []*featureproto.Prerequisite{
			{FeatureId: "flag-B", VariationId: "var-1"},
		},
	}
	allFeatures := []*featureproto.Feature{flagA, flagB, flagC}

	patterns := []struct {
		desc     string
		entityID string
		entity   string
		expected []string
	}{
		{
			desc:     "includes tags of transitive dependents without duplicates",
			entityID: "flag-A",
			entity:   featureTagsJSON(t, "server"),
			expected: []string{"android", "ios", "server", "web"},
		},
		{
			desc:     "includes tags of direct dependent",
			entityID: "flag-B",
			entity:   featureTagsJSON(t, "ios"),
			expected: []string{"android", "ios", "server"},
		},
		{
			desc:     "no dependents returns only own tags",
			entityID: "flag-C",
			entity:   featureTagsJSON(t, "android"),
			expected: []string{"android"},
		},
	}
	d := &Dispatcher{logger: zap.NewNop()}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			changes := map[string]*featureChange{p.entityID: {tags: d.parseTags(p.entity)}}
			got := affectedTags(changes, allFeatures)
			sort.Strings(got)
			sort.Strings(p.expected)
			assert.Equal(t, p.expected, got)
		})
	}
}

func featureTagsJSON(t *testing.T, tags ...string) string {
	t.Helper()
	b, err := json.Marshal(&featureproto.Feature{Tags: tags})
	require.NoError(t, err)
	return string(b)
}

func TestDispatcherHandleEventFeaturesSnapshot(t *testing.T) {
	t.Parallel()
	const envID = "env-1"
	stale := []*featureproto.Feature{{Id: "flag-A", Version: 2, Tags: []string{"android"}}}
	fresh := []*featureproto.Feature{{Id: "flag-A", Version: 3, Tags: []string{"android"}}}
	disabledNoOffVariation, err := json.Marshal(&featureproto.Feature{
		Id: "flag-A", Version: 3, Tags: []string{"android"},
	})
	require.NoError(t, err)
	patterns := []struct {
		desc            string
		entityData      string
		cached          []*featureproto.Feature
		cacheErr        error
		refetched       []*featureproto.Feature
		refetchFailures int
		wantRefetches   int32
		wantDispatch    bool
		want            []*featureproto.Feature
	}{
		{
			desc:         "cache already has the event version",
			entityData:   featureJSON(t, "flag-A", 3, "android"),
			cached:       fresh,
			wantDispatch: true,
			want:         fresh,
		},
		{
			desc:          "cache older than the event is refetched",
			entityData:    featureJSON(t, "flag-A", 3, "android"),
			cached:        stale,
			refetched:     fresh,
			wantRefetches: 1,
			wantDispatch:  true,
			want:          fresh,
		},
		{
			desc:          "feature missing from the cache is refetched",
			entityData:    featureJSON(t, "flag-A", 3, "android"),
			cached:        []*featureproto.Feature{},
			refetched:     fresh,
			wantRefetches: 1,
			wantDispatch:  true,
			want:          fresh,
		},
		{
			desc:          "cache error is refetched",
			entityData:    featureJSON(t, "flag-A", 3, "android"),
			cacheErr:      errors.New("redis down"),
			refetched:     fresh,
			wantRefetches: 1,
			wantDispatch:  true,
			want:          fresh,
		},
		{
			desc:            "failed refetch is retried",
			entityData:      featureJSON(t, "flag-A", 3, "android"),
			cached:          stale,
			refetched:       fresh,
			refetchFailures: 1,
			wantRefetches:   2,
			wantDispatch:    true,
			want:            fresh,
		},
		{
			desc:            "stale snapshot is never dispatched when every refetch fails",
			entityData:      featureJSON(t, "flag-A", 3, "android"),
			cached:          stale,
			refetchFailures: defaultMaxRefetchAttempts,
			wantRefetches:   defaultMaxRefetchAttempts,
		},
		{
			desc:         "event without a version uses the cache",
			entityData:   `{"tags":["android"]}`,
			cached:       stale,
			wantDispatch: true,
			want:         stale,
		},
		{
			desc:         "flag filtered out of the caches may be absent",
			entityData:   string(disabledNoOffVariation),
			cached:       []*featureproto.Feature{},
			wantDispatch: true,
			want:         []*featureproto.Feature{},
		},
		{
			desc:          "older copy of a filtered flag is still stale",
			entityData:    string(disabledNoOffVariation),
			cached:        stale,
			refetched:     []*featureproto.Feature{},
			wantRefetches: 1,
			wantDispatch:  true,
			want:          []*featureproto.Feature{},
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			var refetches atomic.Int32
			d := NewDispatcher(10000,
				func(string) ([]*featureproto.Feature, error) { return p.cached, p.cacheErr },
				zap.NewNop(),
				WithFeaturesRefetcher(func(string) ([]*featureproto.Feature, error) {
					if int(refetches.Add(1)) <= p.refetchFailures {
						return nil, errors.New("feature service down")
					}
					return p.refetched, nil
				}),
				WithRefetchRetry(defaultMaxRefetchAttempts, time.Millisecond),
			)
			// A per-case env keeps the abandoned counter isolated between parallel cases.
			env := envID + "/" + p.desc
			ch, cancel, err := d.register(env, "android", "source1")
			require.NoError(t, err)
			defer cancel()
			abandonedBefore := abandonedCount(t, env)

			d.HandleEvent(&domaineventproto.Event{
				EntityType:    domaineventproto.Event_FEATURE,
				Type:          domaineventproto.Event_FEATURE_UPDATED,
				EnvironmentId: env,
				EntityId:      "flag-A",
				EntityData:    p.entityData,
			})

			select {
			case got := <-ch:
				require.True(t, p.wantDispatch, "unexpected dispatch")
				assert.Equal(t, p.want, got.features)
			case <-time.After(200 * time.Millisecond):
				require.False(t, p.wantDispatch, "expected dispatch")
			}
			assert.Equal(t, p.wantRefetches, refetches.Load())
			wantAbandoned := 0.0
			if !p.wantDispatch {
				wantAbandoned = 1
			}
			assert.Equal(t, wantAbandoned, abandonedCount(t, env)-abandonedBefore)
		})
	}
}

func TestDispatcherDispatchReplacesPendingEvent(t *testing.T) {
	t.Parallel()
	d := NewDispatcher(10000, nil, zap.NewNop())
	ch, cancel, err := d.register("env-1", "tag-A", "source1")
	require.NoError(t, err)
	defer cancel()
	older := []*featureproto.Feature{{Id: "flag-A", Version: 2}}
	newer := []*featureproto.Feature{{Id: "flag-A", Version: 3}}

	d.dispatch(event{environmentID: "env-1", tags: []string{"tag-A"}, features: older})
	d.dispatch(event{environmentID: "env-1", tags: []string{"tag-A"}, features: newer})
	got := <-ch
	assert.Equal(t, newer, got.features)

	// An event without a snapshot keeps the pending one's snapshot.
	d.dispatch(event{environmentID: "env-1", tags: []string{"tag-A"}, features: newer})
	d.dispatch(event{environmentID: "env-1", eventType: domaineventproto.Event_SEGMENT_BULK_UPLOAD_USERS_STATUS_CHANGED})
	got = <-ch
	assert.Equal(t, domaineventproto.Event_SEGMENT_BULK_UPLOAD_USERS_STATUS_CHANGED, got.eventType)
	assert.Equal(t, newer, got.features)
	select {
	case <-ch:
		t.Fatal("expected a single pending event")
	default:
	}

	// A holdout change does not alter flag contents. Like a segment event it
	// keeps the pending snapshot, which was verified for an earlier feature
	// change; the holdout itself is read from its own cache.
	d.dispatch(event{environmentID: "env-1", tags: []string{"tag-A"}, features: newer})
	d.dispatch(event{
		environmentID: "env-1",
		eventType:     domaineventproto.Event_HOLDOUT_GROUP_STARTED,
	})
	got = <-ch
	assert.Equal(t, domaineventproto.Event_HOLDOUT_GROUP_STARTED, got.eventType)
	assert.Equal(t, newer, got.features)
}

func featureJSON(t *testing.T, id string, version int32, tags ...string) string {
	t.Helper()
	b, err := json.Marshal(&featureproto.Feature{Id: id, Version: version, Enabled: true, Tags: tags})
	require.NoError(t, err)
	return string(b)
}

func TestDispatcherHandleEventSkipsEnvWithoutConns(t *testing.T) {
	t.Parallel()
	var fetches atomic.Int32
	d := NewDispatcher(10000,
		func(string) ([]*featureproto.Feature, error) {
			fetches.Add(1)
			return nil, nil
		},
		zap.NewNop(),
	)
	ch, cancel, err := d.register("env-other", "android", "source1")
	require.NoError(t, err)
	defer cancel()

	d.HandleEvent(&domaineventproto.Event{
		EntityType:    domaineventproto.Event_FEATURE,
		Type:          domaineventproto.Event_FEATURE_UPDATED,
		EnvironmentId: "env-1",
		EntityId:      "flag-A",
		EntityData:    featureJSON(t, "flag-A", 3, "android"),
	})

	select {
	case <-ch:
		t.Fatal("unexpected dispatch")
	case <-time.After(100 * time.Millisecond):
	}
	assert.Equal(t, int32(0), fetches.Load())
}

func TestDispatcherHandleEventCoalescesPendingEvents(t *testing.T) {
	t.Parallel()
	const envID = "env-1"
	var fetches, refetches atomic.Int32
	release := make(chan struct{})
	d := NewDispatcher(10000,
		func(string) ([]*featureproto.Feature, error) {
			if fetches.Add(1) == 1 {
				<-release
			}
			return []*featureproto.Feature{{Id: "flag-A", Version: 1}}, nil
		},
		zap.NewNop(),
		WithFeaturesRefetcher(func(string) ([]*featureproto.Feature, error) {
			refetches.Add(1)
			return []*featureproto.Feature{
				{Id: "flag-A", Version: 3},
				{Id: "flag-B", Version: 5},
				{Id: "flag-C", Version: 7},
			}, nil
		}),
	)
	ch, cancel, err := d.register(envID, "android", "source1")
	require.NoError(t, err)
	defer cancel()
	handle := func(id string, version int32, tag string) {
		d.HandleEvent(&domaineventproto.Event{
			EntityType:    domaineventproto.Event_FEATURE,
			Type:          domaineventproto.Event_FEATURE_UPDATED,
			EnvironmentId: envID,
			EntityId:      id,
			EntityData:    featureJSON(t, id, version, tag),
		})
	}

	handle("flag-A", 3, "android")
	require.Eventually(t, func() bool { return fetches.Load() == 1 }, time.Second, time.Millisecond)
	// Both arrive while the first dispatch is in flight and are merged into one.
	handle("flag-B", 5, "android")
	handle("flag-C", 7, "ios")
	close(release)

	require.Eventually(t, func() bool { return fetches.Load() == 2 && refetches.Load() == 2 },
		time.Second, time.Millisecond)
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, int32(2), fetches.Load())
	got := <-ch
	assert.ElementsMatch(t, []string{"android", "ios"}, got.tags)
	assert.Len(t, got.features, 3)
}

func abandonedCount(t *testing.T, envID string) float64 {
	t.Helper()
	m := &dto.Metric{}
	require.NoError(t, sseDispatchAbandonedCounter.WithLabelValues(envID).Write(m))
	return m.GetCounter().GetValue()
}

func TestDispatcherSnapshotNotOlderThanLastSent(t *testing.T) {
	t.Parallel()
	const envID = "env-1"
	var mu sync.Mutex
	var cached, fresh []*featureproto.Feature
	var refetches atomic.Int32
	d := NewDispatcher(10000,
		func(string) ([]*featureproto.Feature, error) {
			mu.Lock()
			defer mu.Unlock()
			return cached, nil
		},
		zap.NewNop(),
		WithFeaturesRefetcher(func(string) ([]*featureproto.Feature, error) {
			refetches.Add(1)
			mu.Lock()
			defer mu.Unlock()
			return fresh, nil
		}),
	)
	ch, cancel, err := d.register(envID, "android", "source1")
	require.NoError(t, err)
	defer cancel()
	set := func(c, f []*featureproto.Feature) {
		mu.Lock()
		defer mu.Unlock()
		cached, fresh = c, f
	}
	handle := func(id string, version int32) []*featureproto.Feature {
		d.HandleEvent(&domaineventproto.Event{
			EntityType:    domaineventproto.Event_FEATURE,
			Type:          domaineventproto.Event_FEATURE_UPDATED,
			EnvironmentId: envID,
			EntityId:      id,
			EntityData:    featureJSON(t, id, version, "android"),
		})
		select {
		case got := <-ch:
			return got.features
		case <-time.After(time.Second):
			t.Fatal("expected dispatch")
			return nil
		}
	}
	x5 := &featureproto.Feature{Id: "flag-X", Version: 5}
	y2 := &featureproto.Feature{Id: "flag-Y", Version: 2}
	z1 := &featureproto.Feature{Id: "flag-Z", Version: 1}

	set([]*featureproto.Feature{x5, z1}, nil)
	handle("flag-X", 5)
	assert.Equal(t, int32(0), refetches.Load())

	// A delayed event for Y must not accept a cache that regressed X.
	set([]*featureproto.Feature{{Id: "flag-X", Version: 4}, y2, z1}, []*featureproto.Feature{x5, y2, z1})
	assert.Equal(t, []*featureproto.Feature{x5, y2, z1}, handle("flag-Y", 2))
	assert.Equal(t, int32(1), refetches.Load())

	// Z was deleted: the missing flag costs one refetch, then the refetched snapshot is the new baseline.
	set([]*featureproto.Feature{x5, y2}, []*featureproto.Feature{x5, y2})
	assert.Equal(t, []*featureproto.Feature{x5, y2}, handle("flag-Y", 2))
	assert.Equal(t, int32(2), refetches.Load())
	handle("flag-Y", 2)
	assert.Equal(t, int32(2), refetches.Load())
}

func TestDispatcherDeregisterClearsLastSent(t *testing.T) {
	t.Parallel()
	d := NewDispatcher(10000, func(string) ([]*featureproto.Feature, error) {
		return []*featureproto.Feature{{Id: "flag-A", Version: 3}}, nil
	}, zap.NewNop())
	ch, cancel, err := d.register("env-1", "android", "source1")
	require.NoError(t, err)
	d.HandleEvent(&domaineventproto.Event{
		EntityType:    domaineventproto.Event_FEATURE,
		Type:          domaineventproto.Event_FEATURE_UPDATED,
		EnvironmentId: "env-1",
		EntityId:      "flag-A",
		EntityData:    featureJSON(t, "flag-A", 3, "android"),
	})
	<-ch
	d.mu.Lock()
	assert.Len(t, d.lastSent["env-1"], 1)
	d.mu.Unlock()
	cancel()
	d.mu.Lock()
	assert.Empty(t, d.lastSent["env-1"])
	d.mu.Unlock()
}
