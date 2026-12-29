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

package monthlysummary

import (
	"errors"
	"testing"
	"time"

	"github.com/prometheus/common/model"
	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"
	"go.uber.org/zap"

	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	cachemock "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3/mock"
	envclientmock "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client/mock"
	insightsstorage "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2"
	insightsstoragemock "github.com/bucketeer-io/bucketeer/v2/pkg/insights/storage/v2/mock"
	prommock "github.com/bucketeer-io/bucketeer/v2/pkg/prometheus/mock"
	envproto "github.com/bucketeer-io/bucketeer/v2/proto/environment"
)

func TestMonthlySummarizerRun(t *testing.T) {
	t.Parallel()

	month := firstDayOfMonth(time.Now().UTC().AddDate(0, 0, -1))
	pastMonth := month.AddDate(0, -1, 0)
	maus := []cachev3.MonthlyMAU{{Month: month, Counts: map[string]int64{"ANDROID": 100}}}
	environments := func(ids ...string) *envproto.ListEnvironmentsV2Response {
		resp := &envproto.ListEnvironmentsV2Response{}
		for _, id := range ids {
			resp.Environments = append(resp.Environments, &envproto.EnvironmentV2{Id: id})
		}
		return resp
	}
	requests := func(value float64) model.Vector {
		return model.Vector{&model.Sample{
			Metric: model.Metric{"environment_id": "env1", "source_id": "ANDROID"},
			Value:  model.SampleValue(value),
		}}
	}

	patterns := []struct {
		desc     string
		setup    func(*monthlySummarizer)
		expected error
	}{
		{
			desc: "fail: list environments error",
			setup: func(m *monthlySummarizer) {
				m.envClient.(*envclientmock.MockClient).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(nil, errors.New("list error"))
			},
			expected: errors.New("list error"),
		},
		{
			desc: "fail: prometheus query error",
			setup: func(m *monthlySummarizer) {
				m.envClient.(*envclientmock.MockClient).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(&envproto.ListEnvironmentsV2Response{
						Environments: []*envproto.EnvironmentV2{
							{Id: "env1"},
						},
					}, nil)
				m.promClient.(*prommock.MockClient).EXPECT().
					QueryInstant(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, errors.New("prometheus error"))
			},
			expected: errors.New("prometheus error"),
		},
		{
			desc: "fail: all merge fail",
			setup: func(m *monthlySummarizer) {
				m.envClient.(*envclientmock.MockClient).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(&envproto.ListEnvironmentsV2Response{
						Environments: []*envproto.EnvironmentV2{
							{Id: "env1"},
						},
					}, nil)
				m.promClient.(*prommock.MockClient).EXPECT().
					QueryInstant(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(model.Vector{}, nil)
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().
					MergeIntoMAUBatch(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(nil, errors.New("merge error"))
			},
			expected: errors.New("merge error"),
		},
		{
			desc: "fail: upsert error",
			setup: func(m *monthlySummarizer) {
				m.envClient.(*envclientmock.MockClient).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(&envproto.ListEnvironmentsV2Response{
						Environments: []*envproto.EnvironmentV2{
							{Id: "env1"},
						},
					}, nil)
				m.promClient.(*prommock.MockClient).EXPECT().
					QueryInstant(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(model.Vector{}, nil)
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().
					MergeIntoMAUBatch(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(maus, nil)
				m.monthlySummaryStorage.(*insightsstoragemock.MockMonthlySummaryStorage).EXPECT().
					UpsertMonthlySummaryBatch(gomock.Any(), gomock.Any()).
					Return(errors.New("upsert error"))
			},
			expected: errors.New("upsert error"),
		},
		{
			desc: "success",
			setup: func(m *monthlySummarizer) {
				m.envClient.(*envclientmock.MockClient).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).
					Return(&envproto.ListEnvironmentsV2Response{
						Environments: []*envproto.EnvironmentV2{
							{Id: "env1"},
						},
					}, nil)
				m.promClient.(*prommock.MockClient).EXPECT().
					QueryInstant(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(model.Vector{
						&model.Sample{
							Metric: model.Metric{
								"environment_id": "env1",
								"source_id":      "ANDROID",
							},
							Value: 500,
						},
					}, nil)
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().
					MergeIntoMAUBatch(gomock.Any(), gomock.Any(), gomock.Any()).
					Return(maus, nil)
				m.monthlySummaryStorage.(*insightsstoragemock.MockMonthlySummaryStorage).EXPECT().
					UpsertMonthlySummaryBatch(gomock.Any(), []insightsstorage.MonthlySummaryRecord{
						{Yearmonth: month.Format("200601"), EnvironmentID: "env1", SourceID: "ANDROID", MAU: 100, Requests: 500},
					}).
					Return(nil)
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().DeleteMergedDAUs(maus).Return(nil)
			},
			expected: nil,
		},
		{
			desc: "success: a past month is saved before its DAUs are deleted",
			setup: func(m *monthlySummarizer) {
				both := []cachev3.MonthlyMAU{
					{Month: pastMonth, Counts: map[string]int64{"ANDROID": 300}},
					maus[0],
				}
				m.envClient.(*envclientmock.MockClient).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).Return(environments("env1"), nil)
				prom := m.promClient.(*prommock.MockClient).EXPECT()
				gomock.InOrder(
					prom.QueryInstant(gomock.Any(), gomock.Any(), gomock.Any()).Return(requests(500), nil),
					// The past month is counted up to its end.
					prom.QueryInstant(gomock.Any(), gomock.Any(), month).Return(requests(900), nil),
				)
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().
					MergeIntoMAUBatch("env1", gomock.Any(), gomock.Any()).Return(both, nil)
				gomock.InOrder(
					m.monthlySummaryStorage.(*insightsstoragemock.MockMonthlySummaryStorage).EXPECT().
						UpsertMonthlySummaryBatch(gomock.Any(), []insightsstorage.MonthlySummaryRecord{
							{Yearmonth: pastMonth.Format("200601"), EnvironmentID: "env1", SourceID: "ANDROID", MAU: 300, Requests: 900},
							{Yearmonth: month.Format("200601"), EnvironmentID: "env1", SourceID: "ANDROID", MAU: 100, Requests: 500},
						}).Return(nil),
					m.mauCache.(*cachemock.MockMAUCache).EXPECT().DeleteMergedDAUs(both).Return(nil),
				)
			},
			expected: nil,
		},
		{
			desc: "fail: an environment is skipped and the others are saved",
			setup: func(m *monthlySummarizer) {
				m.envClient.(*envclientmock.MockClient).EXPECT().
					ListEnvironmentsV2(gomock.Any(), gomock.Any()).Return(environments("env0", "env1"), nil)
				m.promClient.(*prommock.MockClient).EXPECT().
					QueryInstant(gomock.Any(), gomock.Any(), gomock.Any()).Return(requests(500), nil)
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().
					MergeIntoMAUBatch("env0", gomock.Any(), gomock.Any()).Return(nil, errors.New("merge error"))
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().
					MergeIntoMAUBatch("env1", gomock.Any(), gomock.Any()).Return(maus, nil)
				m.monthlySummaryStorage.(*insightsstoragemock.MockMonthlySummaryStorage).EXPECT().
					UpsertMonthlySummaryBatch(gomock.Any(), gomock.Len(1)).Return(nil)
				m.mauCache.(*cachemock.MockMAUCache).EXPECT().DeleteMergedDAUs(maus).Return(nil)
			},
			expected: errors.New("merge error"),
		},
	}

	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			summarizer := newMockMonthlySummarizer(t, ctrl)
			p.setup(summarizer)
			err := summarizer.Run(t.Context())
			if p.expected != nil {
				assert.EqualError(t, err, p.expected.Error())
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestListSourceIDs(t *testing.T) {
	t.Parallel()
	ids := listSourceIDs()
	expected := []string{
		"UNKNOWN",
		"ANDROID",
		"IOS",
		"WEB",
		"GO_SERVER",
		"NODE_SERVER",
		"JAVASCRIPT",
		"FLUTTER",
		"REACT",
		"REACT_NATIVE",
		"OPEN_FEATURE_KOTLIN",
		"OPEN_FEATURE_SWIFT",
		"OPEN_FEATURE_JAVASCRIPT",
		"OPEN_FEATURE_GO",
		"OPEN_FEATURE_NODE",
		"OPEN_FEATURE_REACT",
		"OPEN_FEATURE_REACT_NATIVE",
	}
	assert.ElementsMatch(t, expected, ids)
}

func firstDayOfMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func newMockMonthlySummarizer(t *testing.T, c *gomock.Controller) *monthlySummarizer {
	t.Helper()
	return &monthlySummarizer{
		envClient:             envclientmock.NewMockClient(c),
		mauCache:              cachemock.NewMockMAUCache(c),
		monthlySummaryStorage: insightsstoragemock.NewMockMonthlySummaryStorage(c),
		promClient:            prommock.NewMockClient(c),
		opts: &jobs.Options{
			Timeout: 30 * time.Second,
		},
		logger: zap.NewNop().Named("test-monthly-summarizer"),
	}
}
