import { useEffect, useMemo } from 'react';
import { useParams } from 'react-router';
import { useQueryExperimentIterations } from '@queries/experiment-iterations';
import { useQueryExperimentResultDetails } from '@queries/experiment-result';
import { useQueryFeature } from '@queries/feature-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import { AxiosError } from 'axios';
import { EXPERIMENT_ITERATION_ENABLED } from 'configs';
import { Experiment } from '@types';
import { latestIteration } from 'utils/experiment-iteration';
import { HoldoutExperimentNotice } from 'elements/holdout-indicator/experiment-indicators';
import { ExperimentDetailsTab } from '../page-content';
import ExperimentIterations from './iterations';
import Results from './results';
import ExperimentSettings from './settings';
import ExperimentState from './settings/experiment-state';
import LegacyExperimentState from './settings/experiment-state/legacy';

// A result is created by the next calculation after an iteration starts.
const isResultNotFound = (error: unknown) =>
  (error as AxiosError | null)?.response?.status === 404;

const RESULT_POLL_INTERVAL = 30000;

const CollectionLoader = ({
  currentTab,
  experiment
}: {
  currentTab: ExperimentDetailsTab;
  experiment: Experiment;
}) => {
  const params = useParams();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  // Holdouts have no iterations; with iterations off, the page is as before them.
  const noIterations =
    experiment.kind === 'HOLDOUT' || !EXPERIMENT_ITERATION_ENABLED;
  const {
    data: iterationCollection,
    isLoading: isLoadingIterations,
    isError: iterationsError,
    refetch: refetchIterations
  } = useQueryExperimentIterations({
    params: { id: experiment.id, environmentId: currentEnvironment.id },
    enabled: !noIterations
  });
  const iterations = iterationCollection?.iterations;
  const latest = latestIteration(iterations);
  // Results are keyed by the latest iteration, once it is known.
  const iterationsReady = noIterations || !isLoadingIterations;

  const isCollecting =
    experiment.status === 'RUNNING' &&
    (noIterations || latest?.status === 'RUNNING');

  const {
    data: experimentResultCollection,
    isLoading,
    isRefetching,
    isError,
    error
  } = useQueryExperimentResultDetails({
    params: {
      experimentId: params?.experimentId || '',
      environmentId: currentEnvironment.id,
      iterationId: noIterations ? undefined : latest?.id
    },
    enabled: iterationsReady,
    retry: EXPERIMENT_ITERATION_ENABLED
      ? (count, error) =>
          experiment.status !== 'WAITING' &&
          !isResultNotFound(error) &&
          count < 3
      : experiment.status !== 'WAITING'
        ? 3
        : false,
    refetchInterval: query =>
      EXPERIMENT_ITERATION_ENABLED &&
      isCollecting &&
      isResultNotFound(query.state.error)
        ? RESULT_POLL_INTERVAL
        : false
  });
  const awaitingResult = isCollecting && isResultNotFound(error);
  const hasEnded =
    ['STOPPED', 'FORCE_STOPPED'].includes(experiment.status) ||
    (experiment.status === 'RUNNING' &&
      !!latest &&
      latest.status !== 'RUNNING');
  const endedWithoutResult =
    !noIterations && hasEnded && isResultNotFound(error);

  const experimentResult = experimentResultCollection?.experimentResult;

  // Iterations change with the experiment's status and stop time.
  useEffect(() => {
    if (!noIterations) refetchIterations({ cancelRefetch: false });
  }, [
    noIterations,
    experiment.status,
    experiment.updatedAt,
    refetchIterations
  ]);

  const {
    data: featureResultCollection,
    isError: featureError,
    refetch: refetchFeature
  } = useQueryFeature({
    params: {
      environmentId: currentEnvironment.id,
      id: experiment.featureId
    }
  });
  const feature = featureResultCollection?.feature;

  // The flag can change in another window while the experiment waits.
  useEffect(() => {
    const onFocus = () => refetchFeature({ cancelRefetch: false });
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [refetchFeature]);

  // Rule numbers follow the latest iteration, not edits made after it stopped.
  const resultFeature = useMemo(
    () =>
      feature && latest?.featureSnapshot
        ? { ...feature, rules: latest.featureSnapshot.rules ?? [] }
        : feature,
    [feature, latest]
  );

  const isErrorState = isError || !experimentResult || featureError;
  const shouldShowLoading =
    !iterationsReady || isLoading || (isRefetching && !isError);

  return (
    <div className="flex flex-col size-full gap-y-6">
      {!EXPERIMENT_ITERATION_ENABLED ? (
        <LegacyExperimentState
          experiment={experiment}
          experimentResult={experimentResult}
          feature={feature}
        />
      ) : (
        currentTab === 'results' && (
          <ExperimentState
            experiment={experiment}
            experimentResult={experimentResult}
            feature={feature}
            iterations={iterations}
          />
        )
      )}
      <HoldoutExperimentNotice experiment={experiment} />
      {currentTab === 'results' && (
        <Results
          isLoading={shouldShowLoading}
          isErrorState={isErrorState}
          {...(EXPERIMENT_ITERATION_ENABLED && {
            awaitingResult,
            endedWithoutResult
          })}
          hasEnded={hasEnded}
          experiment={experiment}
          experimentResult={experimentResult}
          feature={resultFeature}
        />
      )}
      {EXPERIMENT_ITERATION_ENABLED && currentTab === 'iterations' && (
        <ExperimentIterations
          experiment={experiment}
          feature={feature}
          iterations={iterations}
          isLoading={isLoadingIterations}
          isError={iterationsError}
          onRetry={refetchIterations}
        />
      )}
      {currentTab === 'settings' && (
        <ExperimentSettings
          experiment={experiment}
          feature={feature}
          featureError={featureError}
        />
      )}
    </div>
  );
};

export default CollectionLoader;
