import { useEffect, useState } from 'react';
import { useNavigate, useParams } from 'react-router';
import { useQueryExperimentDetails } from '@queries/experiment-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import { EXPERIMENT_ITERATION_ENABLED } from 'configs';
import { PAGE_PATH_EXPERIMENTS } from 'constants/routing';
import { statusChangeDelay } from 'utils/experiment-enrollment';
import NotFoundPage from 'pages/not-found';
import PageDetailsHeader from 'elements/page-details-header';
import PageLayout from 'elements/page-layout';
import PageContent from './page-content';

const STATUS_POLL_MS = 30_000;
const MAX_TIMEOUT_MS = 2 ** 31 - 1;

const PageLoader = () => {
  const navigate = useNavigate();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const params = useParams();

  const {
    data: experimentCollection,
    isLoading,
    refetch
  } = useQueryExperimentDetails({
    params: {
      id: params?.experimentId || '',
      environmentId: currentEnvironment.id
    },
    staleTime: 0,
    refetchInterval: query => {
      const current = query.state.data?.experiment;
      return current && statusChangeDelay(current) === 0
        ? STATUS_POLL_MS
        : false;
    }
  });

  const experiment = experimentCollection?.experiment;

  // The status changes in the background when the start or stop time passes.
  // A timer cannot wait longer than MAX_TIMEOUT_MS, so a distant time is
  // reached in steps.
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!experiment) return;
    const delay = statusChangeDelay(experiment, Date.now());
    if (delay === undefined || delay === 0) return;
    const timer =
      delay > MAX_TIMEOUT_MS
        ? setTimeout(() => setNow(Date.now()), MAX_TIMEOUT_MS)
        : setTimeout(() => refetch(), delay);
    return () => clearTimeout(timer);
  }, [experiment, refetch, now]);

  useEffect(() => {
    const onFocus = () => refetch({ cancelRefetch: false });
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [refetch]);
  // A failed background refetch keeps the cached experiment, so the open
  // settings and their unsaved edits stay.
  const isErrorState = !experiment;

  const tabs =
    experiment?.kind === 'HOLDOUT' || !EXPERIMENT_ITERATION_ENABLED
      ? ['results', 'settings']
      : ['results', 'iterations', 'settings'];
  if (params?.tab && !tabs.includes(params.tab)) return <NotFoundPage />;

  return (
    <>
      {isLoading ? (
        <PageLayout.LoadingState />
      ) : isErrorState ? (
        <PageLayout.ErrorState onRetry={refetch} />
      ) : (
        <>
          <PageDetailsHeader
            onBack={() =>
              navigate(`/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}`)
            }
            createdAt={experiment?.createdAt}
            title={experiment?.name}
          />
          <PageContent experiment={experiment} />
        </>
      )}
    </>
  );
};

export default PageLoader;
