import { useEffect } from 'react';
import { useParams } from 'react-router';
import { useQueryExperimentResultDetails } from '@queries/experiment-result';
import { useQueryFeature } from '@queries/feature-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import { Experiment } from '@types';
import { HoldoutExperimentNotice } from 'elements/holdout-indicator/experiment-indicators';
import { ExperimentDetailsTab } from '../page-content';
import Results from './results';
import ExperimentSettings from './settings';
import ExperimentState from './settings/experiment-state';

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

  const {
    data: experimentResultCollection,
    isLoading,
    isRefetching,
    isError
  } = useQueryExperimentResultDetails({
    params: {
      experimentId: params?.experimentId || '',
      environmentId: currentEnvironment.id
    },
    retry: experiment.status !== 'WAITING' ? 3 : false
  });

  const experimentResult = experimentResultCollection?.experimentResult;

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

  const isErrorState = isError || !experimentResult || featureError;
  const shouldShowLoading = isLoading || (isRefetching && !isError);

  return (
    <div className="flex flex-col size-full gap-y-6">
      <ExperimentState
        experiment={experiment}
        experimentResult={experimentResult}
        feature={feature}
      />
      <HoldoutExperimentNotice experiment={experiment} />
      {currentTab === 'results' && (
        <Results
          isLoading={shouldShowLoading}
          isErrorState={isErrorState}
          experiment={experiment}
          experimentResult={experimentResult}
          feature={feature}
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
