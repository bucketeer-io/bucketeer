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
	"context"

	"go.uber.org/zap"

	v2acc "github.com/bucketeer-io/bucketeer/v2/pkg/account/storage/v2"
	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
)

// caches are the Redis caches the services share; deleting an environment evicts its entries.
type caches struct {
	features              cachev3.FeaturesCache
	segmentUsers          cachev3.SegmentUsersCache
	environmentAPIKey     cachev3.EnvironmentAPIKeyCache
	experiments           cachev3.ExperimentsCache
	holdoutGroup          cachev3.HoldoutGroupCache
	holdoutMeasuredGroups cachev3.HoldoutMeasuredGroupsCache
	autoOpsRules          cachev3.AutoOpsRulesCache
	// persistentAutoOpsRules is the copy the batch cacher writes and the OPS persister reads.
	persistentAutoOpsRules cachev3.AutoOpsRulesCache
}

// cacheEntries are the cached entries of one environment, collected before its rows are deleted.
type cacheEntries struct {
	environmentID string
	apiKeys       []string
}

func (s *EnvironmentService) collectCacheEntries(
	ctx context.Context,
	environmentIDs []string,
) ([]cacheEntries, error) {
	if s.caches == nil {
		return nil, nil
	}
	entries := make([]cacheEntries, 0, len(environmentIDs))
	for _, environmentID := range environmentIDs {
		apiKeys, _, _, err := s.accountStorage.ListAPIKeys(ctx, v2acc.ListAPIKeysParams{
			EnvironmentIDs: []string{environmentID},
		})
		if err != nil {
			s.logger.Error("Failed to list api keys of environment",
				zap.Error(err),
				zap.String("environmentID", environmentID),
			)
			return nil, err
		}
		entry := cacheEntries{environmentID: environmentID}
		for _, apiKey := range apiKeys {
			entry.apiKeys = append(entry.apiKeys, apiKey.ApiKey)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// evictCaches runs after the deleting transaction committed, so failures are logged, not returned.
func (s *EnvironmentService) evictCaches(entries []cacheEntries) {
	for _, entry := range entries {
		for _, apiKey := range entry.apiKeys {
			if err := s.caches.environmentAPIKey.Evict(apiKey); err != nil {
				s.logger.Error("Failed to evict api key cache of deleted environment",
					zap.Error(err),
					zap.String("environmentID", entry.environmentID),
				)
			}
		}
		if err := s.caches.segmentUsers.EvictAll(entry.environmentID); err != nil {
			s.logger.Error("Failed to evict segment users cache of deleted environment",
				zap.Error(err),
				zap.String("environmentID", entry.environmentID),
			)
		}
		if err := s.caches.features.Evict(entry.environmentID); err != nil {
			s.logger.Error("Failed to evict features cache of deleted environment",
				zap.Error(err),
				zap.String("environmentID", entry.environmentID),
			)
		}
		if err := s.caches.experiments.Evict(entry.environmentID); err != nil {
			s.logger.Error("Failed to evict experiments cache of deleted environment",
				zap.Error(err),
				zap.String("environmentID", entry.environmentID),
			)
		}
		if err := s.caches.holdoutGroup.Evict(entry.environmentID); err != nil {
			s.logger.Error("Failed to evict holdout group cache of deleted environment",
				zap.Error(err),
				zap.String("environmentID", entry.environmentID),
			)
		}
		if err := s.caches.holdoutMeasuredGroups.Evict(entry.environmentID); err != nil {
			s.logger.Error("Failed to evict holdout measured groups cache of deleted environment",
				zap.Error(err),
				zap.String("environmentID", entry.environmentID),
			)
		}
		if err := s.caches.autoOpsRules.Evict(entry.environmentID); err != nil {
			s.logger.Error("Failed to evict auto ops rules cache of deleted environment",
				zap.Error(err),
				zap.String("environmentID", entry.environmentID),
			)
		}
		if err := s.caches.persistentAutoOpsRules.Evict(entry.environmentID); err != nil {
			s.logger.Error("Failed to evict persistent auto ops rules cache of deleted environment",
				zap.Error(err),
				zap.String("environmentID", entry.environmentID),
			)
		}
	}
}
