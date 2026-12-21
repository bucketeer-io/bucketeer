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

	"google.golang.org/protobuf/proto"

	"github.com/bucketeer-io/bucketeer/v2/pkg/cache"
	exproto "github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	experimentsKind    = "experiment"
	experimentCacheTTL = time.Duration(0)
)

type ExperimentsCache interface {
	Get(environmentId string) (*exproto.Experiments, error)
	Put(experiments *exproto.Experiments, environmentId string) error
	// PutIfNewer stores the snapshot unless a newer generation is cached.
	// generation is the UnixNano time captured before reading the snapshot.
	PutIfNewer(experiments *exproto.Experiments, environmentId string, generation int64) (bool, error)
	Evict(environmentId string) error
}

type experimentsCache struct {
	cache cache.MultiGetCache
}

func NewExperimentsCache(c cache.MultiGetCache) ExperimentsCache {
	return &experimentsCache{cache: c}
}

func (c *experimentsCache) Get(environmentId string) (*exproto.Experiments, error) {
	key := c.key(environmentId)
	value, err := c.cache.Get(key)
	if err != nil {
		return nil, err
	}
	b, err := cache.Bytes(value)
	if err != nil {
		return nil, err
	}
	experiments := &exproto.Experiments{}
	err = proto.Unmarshal(b, experiments)
	if err != nil {
		return nil, err
	}
	return experiments, nil
}

func (c *experimentsCache) Put(experiments *exproto.Experiments, environmentId string) error {
	buffer, err := proto.Marshal(experiments)
	if err != nil {
		return err
	}
	key := c.key(environmentId)
	return c.cache.Put(key, buffer, experimentCacheTTL)
}

func (c *experimentsCache) PutIfNewer(
	experiments *exproto.Experiments,
	environmentId string,
	generation int64,
) (bool, error) {
	buffer, err := proto.Marshal(experiments)
	if err != nil {
		return false, err
	}
	return c.cache.PutIfNewer(
		c.key(environmentId),
		c.generationKey(environmentId),
		buffer,
		generation,
		experimentCacheTTL,
	)
}

func (c *experimentsCache) Evict(environmentId string) error {
	return c.cache.DeleteWithGeneration(c.key(environmentId), c.generationKey(environmentId))
}

// generationKey shares the hash slot of the snapshot key, as the conditional write requires
func (c *experimentsCache) generationKey(environmentId string) string {
	return fmt.Sprintf("{%s}:gen", c.key(environmentId))
}

func (c *experimentsCache) key(environmentId string) string {
	return fmt.Sprintf("%s:%s", environmentId, experimentsKind)
}
