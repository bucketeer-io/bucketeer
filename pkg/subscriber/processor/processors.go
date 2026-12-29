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

package processor

import (
	"context"
	"errors"
	"sync"

	cachev3 "github.com/bucketeer-io/bucketeer/v2/pkg/cache/v3"
	"github.com/bucketeer-io/bucketeer/v2/pkg/metrics"
	"github.com/bucketeer-io/bucketeer/v2/pkg/subscriber"
)

const (
	AuditLogPersisterName                = "auditLogPersister"
	DomainEventInformerName              = "domainEventInformer"
	EmailSenderName                      = "emailSender"
	EvaluationCountEventDWHPersisterName = "evaluationCountEventDWHPersister"
	EvaluationCountEventOPSPersisterName = "evaluationCountEventOPSPersister"
	EvaluationCountEventPersisterName    = "evaluationCountEventPersister"
	EvaluationEventDWHPersisterName      = "evaluationEventDWHPersister"
	EvaluationEventOPSPersisterName      = "evaluationEventOPSPersister"
	GoalCountEventDWHPersisterName       = "goalCountEventDWHPersister"
	GoalCountEventOPSPersisterName       = "goalCountEventOPSPersister"
	GoalEventDWHPersisterName            = "goalEventDWHPersister"
	GoalEventOPSPersisterName            = "goalEventOPSPersister"
	MetricsEventPersisterName            = "metricsEventPersister"
	PushSenderName                       = "pushSender"
	SegmentUserPersisterName             = "segmentUserPersister"
	DemoOrganizationCreationNotifierName = "demoOrganizationCreationNotifier"
	CacheRefresherName                   = "cacheRefresher"
)

var (
	unsupportedProcessorErr = errors.New("subscriber: unsupported processor")
)

type PubSubProcessors struct {
	processorMap map[string]subscriber.PubSubProcessor
}

func NewPubSubProcessors(r metrics.Registerer) *PubSubProcessors {
	registerMetrics(r)
	cachev3.RegisterMetrics(r)
	return &PubSubProcessors{
		processorMap: make(map[string]subscriber.PubSubProcessor),
	}
}

func (p *PubSubProcessors) RegisterProcessor(name string, processor subscriber.PubSubProcessor) {
	p.processorMap[name] = processor
}

func (p *PubSubProcessors) GetProcessorByName(name string) (subscriber.PubSubProcessor, error) {
	if p, ok := p.processorMap[name]; ok {
		return p, nil
	}
	return nil, unsupportedProcessorErr
}

// shutdownFlusher is a processor that keeps acked data in memory and has to
// write it before the process exits.
type shutdownFlusher interface {
	// FlushOnShutdown waits for the running Process calls, whose context must
	// be canceled already, and writes the data. It returns when ctx is done
	// even if the data was not completely written.
	FlushOnShutdown(ctx context.Context)
}

// FlushOnShutdown flushes the processors that keep acked data in memory.
// Call it before closing the clients they write to.
func (p *PubSubProcessors) FlushOnShutdown(ctx context.Context) {
	var wg sync.WaitGroup
	for _, processor := range p.processorMap {
		if f, ok := processor.(shutdownFlusher); ok {
			wg.Add(1)
			go func() {
				defer wg.Done()
				f.FlushOnShutdown(ctx)
			}()
		}
	}
	wg.Wait()
}
