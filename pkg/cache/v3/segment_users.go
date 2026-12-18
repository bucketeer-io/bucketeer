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
	"errors"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	featureproto "github.com/bucketeer-io/bucketeer/v2/proto/feature"
)

const (
	segmentUsersKind    = "segment_users"
	segmentUsersMaxSize = int64(100)
)

var errScanNotSupported = errors.New("cache: key scan is not supported by this cache implementation")

type SegmentUsersCache interface {
	Get(segmentID, environmentId string) (*featureproto.SegmentUsers, error)
	GetAll(environmentId string) ([]*featureproto.SegmentUsers, error)
	Put(segmentUsers *featureproto.SegmentUsers, environmentId string) error
	Evict(segmentID, environmentId string) error
	EvictAll(environmentId string) error
}

type segmentUsersCache struct {
	cache cache.Cache
	ttl   time.Duration
}

func NewSegmentUsersCache(c cache.Cache, ttl time.Duration) SegmentUsersCache {
	return &segmentUsersCache{cache: c, ttl: ttl}
}

func (c *segmentUsersCache) Get(segmentID, environmentId string) (*featureproto.SegmentUsers, error) {
	key := c.key(segmentID, environmentId)
	value, err := c.cache.Get(key)
	if err != nil {
		return nil, err
	}
	b, err := cache.Bytes(value)
	if err != nil {
		return nil, err
	}
	segmentUsers := &featureproto.SegmentUsers{}
	err = proto.Unmarshal(b, segmentUsers)
	if err != nil {
		return nil, err
	}
	return segmentUsers, nil
}

func (c *segmentUsersCache) GetAll(environmentId string) ([]*featureproto.SegmentUsers, error) {
	multiCache, ok := c.cache.(cache.MultiGetCache)
	if !ok {
		return nil, errScanNotSupported
	}
	keys, err := c.scan(multiCache, environmentId)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return []*featureproto.SegmentUsers{}, nil
	}
	users, err := multiCache.GetMulti(keys, false)
	if err != nil {
		return nil, err
	}
	segmentUsers := []*featureproto.SegmentUsers{}
	for _, value := range users {
		b, err := cache.Bytes(value)
		if err != nil {
			return nil, err
		}
		su := &featureproto.SegmentUsers{}
		err = proto.Unmarshal(b, su)
		if err != nil {
			return nil, err
		}
		segmentUsers = append(segmentUsers, su)
	}
	return segmentUsers, nil
}

func (c *segmentUsersCache) Put(segmentUsers *featureproto.SegmentUsers, environmentId string) error {
	if segmentUsers == nil {
		return errors.New("segmentUsers cannot be nil")
	}
	buffer, err := proto.Marshal(segmentUsers)
	if err != nil {
		return err
	}
	key := c.key(segmentUsers.SegmentId, environmentId)
	return c.cache.Put(key, buffer, c.ttl)
}

func (c *segmentUsersCache) scan(multiCache cache.MultiGetCache, environmentId string) ([]string, error) {
	keyPrefix := cache.MakeKeyPrefix(segmentUsersKind, environmentId)
	key := keyPrefix + "*"
	return multiCache.ScanKeys(key, segmentUsersMaxSize)
}

func (c *segmentUsersCache) Evict(segmentID, environmentId string) error {
	return evictKey(c.cache, c.key(segmentID, environmentId))
}

// EvictAll removes the cached users of every segment in the environment.
func (c *segmentUsersCache) EvictAll(environmentId string) error {
	multiCache, ok := c.cache.(cache.MultiGetCache)
	if !ok {
		return errScanNotSupported
	}
	keys, err := c.scan(multiCache, environmentId)
	if err != nil {
		return err
	}
	var errs []error
	for _, key := range keys {
		if err := evictKey(c.cache, key); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (c *segmentUsersCache) key(segmentID, environmentId string) string {
	return cache.MakeKey(segmentUsersKind, segmentID, environmentId)
}
