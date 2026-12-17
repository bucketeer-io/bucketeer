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
//

package calculator

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/wrapperspb"

	"github.com/bucketeer-io/bucketeer/v2/pkg/batch/jobs"
	environmentclient "github.com/bucketeer-io/bucketeer/v2/pkg/environment/client"
	ecclient "github.com/bucketeer-io/bucketeer/v2/pkg/eventcounter/client"
	experimentclient "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/client"
	v2es "github.com/bucketeer-io/bucketeer/v2/pkg/experiment/storage/v2"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/domain"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/experimentcalc"
	"github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/stan"
	v2ecs "github.com/bucketeer-io/bucketeer/v2/pkg/experimentcalculator/storage/v2"
	featureclient "github.com/bucketeer-io/bucketeer/v2/pkg/feature/client"
	"github.com/bucketeer-io/bucketeer/v2/pkg/log"
	"github.com/bucketeer-io/bucketeer/v2/proto/environment"
	"github.com/bucketeer-io/bucketeer/v2/proto/experiment"
)

const (
	day = 24 * time.Hour
)

type experimentCalculate struct {
	environmentClient environmentclient.Client
	experimentClient  experimentclient.Client
	experimentStorage v2es.ExperimentStorage
	calculator        *experimentcalc.ExperimentCalculator
	experimentLock    *ExperimentLock
	location          *time.Location
	opts              *jobs.Options
	logger            *zap.Logger
	running           atomic.Bool
}

func NewExperimentCalculate(
	httpStan *stan.Stan,
	stanModelID string,
	environmentClient environmentclient.Client,
	experimentClient experimentclient.Client,
	ecClient ecclient.Client,
	featureClient featureclient.Client,
	experimentResultStorage v2ecs.ExperimentResultStorage,
	experimentStorage v2es.ExperimentStorage,
	experimentLock *ExperimentLock,
	location *time.Location,
	opts ...jobs.Option,
) jobs.Job {
	dopts := &jobs.Options{
		Timeout: 1 * time.Minute,
		Logger:  zap.NewNop(),
	}
	for _, opt := range opts {
		opt(dopts)
	}
	calculator := experimentcalc.NewExperimentCalculator(
		httpStan,
		stanModelID,
		environmentClient,
		ecClient,
		experimentClient,
		featureClient,
		experimentResultStorage,
		dopts.Metrics,
		location,
		dopts.Logger,
	)
	return &experimentCalculate{
		environmentClient: environmentClient,
		experimentClient:  experimentClient,
		experimentStorage: experimentStorage,
		calculator:        calculator,
		experimentLock:    experimentLock,
		location:          location,
		opts:              dopts,
		logger:            dopts.Logger.Named("experiment-calculate"),
	}
}

func (e *experimentCalculate) Run(ctx context.Context) error {
	// Prevent goroutine stacking by checking if a calculation is already running
	if !e.running.CompareAndSwap(false, true) {
		e.logger.Warn("Experiment calculation already in progress, returning ResourceExhausted",
			zap.String("reason", "previous_calculation_not_completed"),
		)
		// Return ResourceExhausted (429) so cronjob can retry to a different pod
		return status.Error(codes.ResourceExhausted, "experiment calculation already in progress on this pod")
	}

	// Because the calculation can take several minutes depending on the data volume
	// and the number of the running experiments, it runs the calculation in the background
	// returning the response immediately, not waiting for the calculation to complete.
	go func() {
		defer e.running.Store(false)
		e.runCalculation()
	}()

	// Return immediately, not waiting for the goroutine to complete
	return nil
}

func (e *experimentCalculate) runCalculation() {
	// Create a context with timeout from the options inside the goroutine
	ctxWithTimeout, cancel := context.WithTimeout(context.Background(), e.opts.Timeout)
	defer cancel() // Ensure context is canceled when goroutine completes
	var err error
	startTime := time.Now().In(e.location)
	defer func() {
		jobs.RecordJob(jobs.JobExperimentCalculator, err, time.Since(startTime))
	}()
	environments, environmentErr := e.listEnvironments(ctxWithTimeout)
	if environmentErr != nil {
		e.logger.Error("Failed to list environments when calculating experiments",
			log.FieldsFromIncomingContext(ctxWithTimeout).AddFields(
				zap.Error(environmentErr),
			)...,
		)
		err = environmentErr
		return
	}
	var calculatedCount int
	for _, env := range environments {
		experiments, experimentErr := e.listExperiments(ctxWithTimeout, env.Id)
		if experimentErr != nil {
			e.logger.Error("Failed to list experiments when running experiment calculation",
				log.FieldsFromIncomingContext(ctxWithTimeout).AddFields(
					zap.Error(experimentErr),
				)...,
			)
			err = experimentErr
			return
		}
		if experiments == nil {
			e.logger.Debug("There are no experiments for calculation in the specified environment",
				log.FieldsFromIncomingContext(ctxWithTimeout).AddFields(
					zap.String("environmentId", env.Id),
				)...,
			)
			continue
		}
		for _, ex := range experiments {
			calculateErr := e.calculateExperimentWithLock(ctxWithTimeout, env, ex)
			if calculateErr != nil {
				e.logger.Error("Failed to calculate experiment",
					log.FieldsFromIncomingContext(ctxWithTimeout).AddFields(
						zap.Error(calculateErr),
						zap.String("environmentId", env.Id),
						zap.Any("experiment", ex),
					)...,
				)
				continue
			}
			calculatedCount++
			e.logger.Info("Experiment calculated successfully in the specified environment",
				log.FieldsFromIncomingContext(ctxWithTimeout).AddFields(
					zap.String("environmentId", env.Id),
					zap.String("experimentId", ex.Id),
					zap.String("experimentName", ex.Name),
					zap.Bool("archived", ex.Archived),
					zap.Int32("status", int32(ex.Status)),
				)...,
			)
		}
	}
	e.logger.Info("Finished experiment calculation job",
		zap.Duration("elapsedTime", time.Since(startTime)),
		zap.Int("totalCalculatedExperiments", calculatedCount),
	)
}

func (e *experimentCalculate) calculateExperimentWithLock(ctx context.Context,
	env *environment.EnvironmentV2,
	experiment *experiment.Experiment,
) error {
	locked, lockValue, err := e.experimentLock.Lock(ctx, env.Id, experiment.Id)
	if err != nil {
		return fmt.Errorf("failed to acquire lock when calculating experiment. Error: %w", err)
	}
	if !locked {
		e.logger.Info("Experiment is being calculated by another instance",
			zap.String("environmentId", env.Id),
			zap.String("experimentId", experiment.Id),
			zap.String("experimentName", experiment.Name),
		)
		return nil
	}

	// Always unlock after calculation finishes (success or error)
	// The lock only prevents concurrent calculation, not recalculation over time
	defer func() {
		unlocked, unlockErr := e.experimentLock.Unlock(ctx, env.Id, experiment.Id, lockValue)
		if unlockErr != nil {
			e.logger.Error("Failed to release lock when calculating experiment",
				zap.Error(unlockErr),
				zap.String("environmentId", env.Id),
				zap.Any("experiment", experiment),
			)
		}
		if !unlocked {
			e.logger.Warn("Lock was not released when calculating experiment, possibly expired",
				zap.String("environmentId", env.Id),
				zap.Any("experiment", experiment),
			)
		}
	}()

	if calcErr := e.calculateExperiment(ctx, env, experiment); calcErr != nil {
		return calcErr
	}
	return nil
}

func (e *experimentCalculate) calculateExperiment(ctx context.Context,
	env *environment.EnvironmentV2,
	experiment *experiment.Experiment,
) error {
	iterations, err := e.listIterations(ctx, env.Id, experiment.Id)
	if err != nil {
		return err
	}
	experiment.Iterations = iterations
	err = e.calculator.Run(ctx, &domain.ExperimentCalculatorReq{
		EnvironmentId: env.Id,
		Experiment:    experiment,
	})
	if err != nil {
		e.logger.Error("Failed experiment calculation",
			log.FieldsFromIncomingContext(ctx).AddFields(
				zap.Error(err),
				zap.String("environmentId", env.Id),
				zap.Any("experiment", experiment),
			)...,
		)
		return err
	}
	return nil
}

func (e *experimentCalculate) listEnvironments(
	ctx context.Context,
) ([]*environment.EnvironmentV2, error) {
	listEnvironmentsRequest := environment.ListEnvironmentsV2Request{
		PageSize: 0,
		Cursor:   "",
		Archived: wrapperspb.Bool(false),
	}
	resp, err := e.environmentClient.ListEnvironmentsV2(ctx, &listEnvironmentsRequest)
	if err != nil {
		return nil, err
	}
	return resp.Environments, err
}

func (e *experimentCalculate) listExperiments(
	ctx context.Context,
	environmentId string,
) ([]*experiment.Experiment, error) {
	req := &experiment.ListExperimentsRequest{
		// Because the evaluation and goal events may be sent with a delay
		// for many reasons from the client side, we still calculate
		// the results for two days after it stopped.
		StopAt:        time.Now().In(e.location).Add(-2 * day).Unix(),
		PageSize:      0,
		Cursor:        "",
		EnvironmentId: environmentId,
		Statuses: []experiment.Experiment_Status{
			experiment.Experiment_RUNNING,
			experiment.Experiment_STOPPED,
		},
		Archived: wrapperspb.Bool(false),
	}
	resp, err := e.experimentClient.ListExperiments(ctx, req)
	if err != nil {
		return nil, err
	}
	return resp.Experiments, nil
}

func (e *experimentCalculate) listIterations(
	ctx context.Context,
	environmentID, experimentID string,
) ([]*experiment.ExperimentIteration, error) {
	return e.experimentStorage.ListExperimentIterations(ctx, experimentID, environmentID)
}
