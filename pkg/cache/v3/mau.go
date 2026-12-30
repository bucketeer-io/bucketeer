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

//go:generate mockgen -source=$GOFILE -package=mock -destination=./mock/$GOFILE
package v3

import (
	"fmt"
	"time"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
)

const (
	mauTTL = 65 * 24 * time.Hour // 65 days
	// mauLookbackDays is how far back a merge looks for DAUs that were not
	// merged yet. An older day has no MAU left to be merged into, because the
	// MAU expires mauTTL after its last merge.
	mauLookbackDays = int(mauTTL / (24 * time.Hour))
)

// MonthlyMAU holds the MAU counts of one month.
type MonthlyMAU struct {
	// Month is the first day of the month.
	Month time.Time
	// Counts maps a source ID to its MAU.
	Counts map[string]int64
	// mergedDAUKeys are the DAUs the counts already include.
	mergedDAUKeys []string
}

// MAUCache provides MAU counting operations.
type MAUCache interface {
	// MergeIntoMAUBatch merges the DAUs up to date that were not merged yet
	// into the MAU of their month, so the days of missed runs are included.
	// The month of date is always returned. An earlier month is returned only
	// for the sources that had a DAU to merge.
	//
	// The DAUs are kept, and merging them again does not change the MAU. Call
	// DeleteMergedDAUs once the counts are saved.
	MergeIntoMAUBatch(envID string, sourceIDs []string, date time.Time) ([]MonthlyMAU, error)
	// DeleteMergedDAUs deletes the DAUs that were merged, to free memory.
	DeleteMergedDAUs(maus []MonthlyMAU) error
}

type mauCache struct {
	cache cache.MultiGetDeleteCountCache
}

func NewMAUCache(c cache.MultiGetDeleteCountCache) MAUCache {
	return &mauCache{cache: c}
}

// mauKey builds the Redis key for MAU HyperLogLog.
// Format: envId:mau:sourceId:yyyyMM
func mauKey(envID, sourceID string, month time.Time) string {
	monthStr := month.Format("200601")
	return fmt.Sprintf("%s:mau:%s:%s", envID, sourceID, monthStr)
}

func (c *mauCache) MergeIntoMAUBatch(envID string, sourceIDs []string, date time.Time) ([]MonthlyMAU, error) {
	if len(envID) == 0 || len(sourceIDs) == 0 {
		return nil, nil
	}

	pending, err := c.listPendingDAUKeys(envID, sourceIDs, date)
	if err != nil {
		return nil, err
	}

	currentMonth := firstDayOfMonth(date)
	result := make([]MonthlyMAU, 0, 1)
	firstDay := date.AddDate(0, 0, 1-mauLookbackDays)
	for month := firstDayOfMonth(firstDay); !month.After(currentMonth); month = month.AddDate(0, 1, 0) {
		mau := MonthlyMAU{Month: month, Counts: make(map[string]int64, len(sourceIDs))}
		for _, sourceID := range sourceIDs {
			mk := mauKey(envID, sourceID, month)
			dauKeys := pending[mk]
			if len(dauKeys) == 0 && !month.Equal(currentMonth) {
				continue
			}
			if err := c.cache.PFMerge(mk, mauTTL, append([]string{mk}, dauKeys...)...); err != nil {
				return nil, fmt.Errorf("failed to merge MAU for source %s: %w", sourceID, err)
			}
			count, err := c.cache.PFCount(mk)
			if err != nil {
				return nil, fmt.Errorf("failed to count MAU for source %s: %w", sourceID, err)
			}
			mau.Counts[sourceID] = count
			mau.mergedDAUKeys = append(mau.mergedDAUKeys, dauKeys...)
		}
		if len(mau.Counts) > 0 {
			result = append(result, mau)
		}
	}
	return result, nil
}

func (c *mauCache) DeleteMergedDAUs(maus []MonthlyMAU) error {
	for _, mau := range maus {
		for _, key := range mau.mergedDAUKeys {
			if err := c.cache.Delete(key); err != nil {
				return fmt.Errorf("failed to delete DAU key %s: %w", key, err)
			}
		}
	}
	return nil
}

// listPendingDAUKeys returns the existing DAU keys of the lookback period,
// oldest first, grouped by the key of the MAU they belong to.
func (c *mauCache) listPendingDAUKeys(
	envID string,
	sourceIDs []string,
	date time.Time,
) (map[string][]string, error) {
	dauKeys := make([]string, 0, len(sourceIDs)*mauLookbackDays)
	mauKeys := make([]string, 0, len(sourceIDs)*mauLookbackDays)
	for _, sourceID := range sourceIDs {
		for i := mauLookbackDays - 1; i >= 0; i-- {
			day := date.AddDate(0, 0, -i)
			dauKeys = append(dauKeys, dauKey(envID, sourceID, day))
			mauKeys = append(mauKeys, mauKey(envID, sourceID, day))
		}
	}
	values, err := c.cache.GetMulti(dauKeys, true)
	if err != nil {
		return nil, fmt.Errorf("failed to get DAUs: %w", err)
	}
	if len(values) != len(dauKeys) {
		return nil, fmt.Errorf("failed to get DAUs: got %d values for %d keys", len(values), len(dauKeys))
	}
	pending := make(map[string][]string)
	for i, v := range values {
		// GetMulti returns an empty string for a missing key.
		if v == nil || v == "" {
			continue
		}
		pending[mauKeys[i]] = append(pending[mauKeys[i]], dauKeys[i])
	}
	return pending, nil
}

func firstDayOfMonth(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
}
