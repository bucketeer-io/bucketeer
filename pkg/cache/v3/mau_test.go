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
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.uber.org/mock/gomock"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cache/mock"
)

func TestMAUCache_MAUKey(t *testing.T) {
	t.Parallel()
	month := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	actual := mauKey("env-123", "ANDROID", month)
	assert.Equal(t, "env-123:mau:ANDROID:202601", actual)
}

// expectDAUs makes GetMulti return a value for the given DAU keys only, and
// checks that every requested key is within the lookback period.
func expectDAUs(t *testing.T, m *mock.MockMultiGetDeleteCountCache, wantKeys int, existing ...string) {
	t.Helper()
	m.EXPECT().GetMulti(gomock.Any(), true).DoAndReturn(
		func(keys interface{}, _ bool) ([]interface{}, error) {
			requested := keys.([]string)
			assert.Len(t, requested, wantKeys)
			assert.Subset(t, requested, existing)
			values := make([]interface{}, 0, len(requested))
			for _, k := range requested {
				if slices.Contains(existing, k) {
					values = append(values, []byte("hll"))
					continue
				}
				values = append(values, "")
			}
			return values, nil
		})
}

func TestMAUCache_MergeIntoMAUBatch(t *testing.T) {
	t.Parallel()

	const env = "env-123"
	date := time.Date(2026, 1, 15, 15, 2, 0, 0, time.UTC)
	january := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	december := time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
	janAndroid, janIOS := "env-123:mau:ANDROID:202601", "env-123:mau:IOS:202601"
	decAndroid := "env-123:mau:ANDROID:202512"

	patterns := []struct {
		desc        string
		sourceIDs   []string
		setup       func(*testing.T, *mock.MockMultiGetDeleteCountCache)
		expected    []MonthlyMAU
		expectedErr string
	}{
		{
			desc:      "no sources",
			sourceIDs: nil,
		},
		{
			desc:      "only the DAU of the date is pending",
			sourceIDs: []string{"ANDROID", "IOS"},
			setup: func(t *testing.T, m *mock.MockMultiGetDeleteCountCache) {
				expectDAUs(t, m, 2*mauLookbackDays, "env-123:dau:ANDROID:20260115", "env-123:dau:IOS:20260115")
				m.EXPECT().PFMerge(janAndroid, mauTTL, janAndroid, "env-123:dau:ANDROID:20260115").Return(nil)
				m.EXPECT().PFCount(janAndroid).Return(int64(100), nil)
				m.EXPECT().PFMerge(janIOS, mauTTL, janIOS, "env-123:dau:IOS:20260115").Return(nil)
				m.EXPECT().PFCount(janIOS).Return(int64(200), nil)
			},
			expected: []MonthlyMAU{{
				Month:         january,
				Counts:        map[string]int64{"ANDROID": 100, "IOS": 200},
				mergedDAUKeys: []string{"env-123:dau:ANDROID:20260115", "env-123:dau:IOS:20260115"},
			}},
		},
		{
			desc:      "the days of missed runs are merged into their own month",
			sourceIDs: []string{"ANDROID", "IOS"},
			setup: func(t *testing.T, m *mock.MockMultiGetDeleteCountCache) {
				expectDAUs(t, m, 2*mauLookbackDays,
					"env-123:dau:ANDROID:20251230", "env-123:dau:ANDROID:20251231",
					"env-123:dau:ANDROID:20260101", "env-123:dau:ANDROID:20260115")
				m.EXPECT().PFMerge(decAndroid, mauTTL, decAndroid,
					"env-123:dau:ANDROID:20251230", "env-123:dau:ANDROID:20251231").Return(nil)
				m.EXPECT().PFCount(decAndroid).Return(int64(50), nil)
				m.EXPECT().PFMerge(janAndroid, mauTTL, janAndroid,
					"env-123:dau:ANDROID:20260101", "env-123:dau:ANDROID:20260115").Return(nil)
				m.EXPECT().PFCount(janAndroid).Return(int64(100), nil)
				// IOS has nothing to merge: only the month of the date is reported.
				m.EXPECT().PFMerge(janIOS, mauTTL, janIOS).Return(nil)
				m.EXPECT().PFCount(janIOS).Return(int64(0), nil)
			},
			expected: []MonthlyMAU{
				{
					Month:         december,
					Counts:        map[string]int64{"ANDROID": 50},
					mergedDAUKeys: []string{"env-123:dau:ANDROID:20251230", "env-123:dau:ANDROID:20251231"},
				},
				{
					Month:         january,
					Counts:        map[string]int64{"ANDROID": 100, "IOS": 0},
					mergedDAUKeys: []string{"env-123:dau:ANDROID:20260101", "env-123:dau:ANDROID:20260115"},
				},
			},
		},
		{
			desc:      "the oldest day of the lookback period is included",
			sourceIDs: []string{"ANDROID"},
			setup: func(t *testing.T, m *mock.MockMultiGetDeleteCountCache) {
				nov := "env-123:mau:ANDROID:202511"
				expectDAUs(t, m, mauLookbackDays, "env-123:dau:ANDROID:20251112")
				m.EXPECT().PFMerge(nov, mauTTL, nov, "env-123:dau:ANDROID:20251112").Return(nil)
				m.EXPECT().PFCount(nov).Return(int64(7), nil)
				m.EXPECT().PFMerge(janAndroid, mauTTL, janAndroid).Return(nil)
				m.EXPECT().PFCount(janAndroid).Return(int64(0), nil)
			},
			expected: []MonthlyMAU{
				{
					Month:         time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC),
					Counts:        map[string]int64{"ANDROID": 7},
					mergedDAUKeys: []string{"env-123:dau:ANDROID:20251112"},
				},
				{Month: january, Counts: map[string]int64{"ANDROID": 0}},
			},
		},
		{
			desc:      "get error",
			sourceIDs: []string{"ANDROID"},
			setup: func(_ *testing.T, m *mock.MockMultiGetDeleteCountCache) {
				m.EXPECT().GetMulti(gomock.Any(), true).Return(nil, errors.New("get error"))
			},
			expectedErr: "failed to get DAUs: get error",
		},
		{
			desc:      "merge error",
			sourceIDs: []string{"ANDROID"},
			setup: func(t *testing.T, m *mock.MockMultiGetDeleteCountCache) {
				expectDAUs(t, m, mauLookbackDays)
				m.EXPECT().PFMerge(janAndroid, mauTTL, janAndroid).Return(errors.New("merge error"))
			},
			expectedErr: "failed to merge MAU for source ANDROID: merge error",
		},
		{
			desc:      "count error",
			sourceIDs: []string{"ANDROID"},
			setup: func(t *testing.T, m *mock.MockMultiGetDeleteCountCache) {
				expectDAUs(t, m, mauLookbackDays)
				m.EXPECT().PFMerge(janAndroid, mauTTL, janAndroid).Return(nil)
				m.EXPECT().PFCount(janAndroid).Return(int64(0), errors.New("count error"))
			},
			expectedErr: "failed to count MAU for source ANDROID: count error",
		},
	}
	for _, p := range patterns {
		t.Run(p.desc, func(t *testing.T) {
			t.Parallel()
			mockCache := mock.NewMockMultiGetDeleteCountCache(gomock.NewController(t))
			if p.setup != nil {
				p.setup(t, mockCache)
			}
			actual, err := NewMAUCache(mockCache).MergeIntoMAUBatch(env, p.sourceIDs, date)
			if p.expectedErr != "" {
				assert.EqualError(t, err, p.expectedErr)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, p.expected, actual)
		})
	}
}

func TestMAUCache_DeleteMergedDAUs(t *testing.T) {
	t.Parallel()
	maus := []MonthlyMAU{
		{mergedDAUKeys: []string{"dau-1", "dau-2"}},
		{},
		{mergedDAUKeys: []string{"dau-3"}},
	}

	mockCache := mock.NewMockMultiGetDeleteCountCache(gomock.NewController(t))
	for _, key := range []string{"dau-1", "dau-2", "dau-3"} {
		mockCache.EXPECT().Delete(key).Return(nil)
	}
	assert.NoError(t, NewMAUCache(mockCache).DeleteMergedDAUs(maus))

	mockCache = mock.NewMockMultiGetDeleteCountCache(gomock.NewController(t))
	mockCache.EXPECT().Delete("dau-1").Return(errors.New("delete error"))
	assert.EqualError(t, NewMAUCache(mockCache).DeleteMergedDAUs(maus),
		"failed to delete DAU key dau-1: delete error")
}
