import { experimentIterationsFetcher } from '@api/experiment';
import { EXPERIMENT_ITERATIONS_QUERY_KEY } from '@queries/experiment-iterations';
import { useQueries } from '@tanstack/react-query';
import { EXPERIMENT_ITERATION_ENABLED } from 'configs';
import { Experiment } from '@types';
import { splitRunningExperiments } from 'utils/experiment-iteration';

// Splits running experiments into those with an active iteration, which lock
// the flag, and those between iterations, which lock it like a waiting one.
export const useRunningExperiments = (
  running: Experiment[],
  environmentId: string
) => {
  const results = useQueries({
    // With iterations off, every running experiment locks the flag.
    queries: (EXPERIMENT_ITERATION_ENABLED ? running : []).map(experiment => {
      const params = { id: experiment.id, environmentId };
      return {
        queryKey: [EXPERIMENT_ITERATIONS_QUERY_KEY, params],
        queryFn: () => experimentIterationsFetcher(params),
        staleTime: 0
      };
    })
  });
  return splitRunningExperiments(
    running,
    Object.fromEntries(
      running.map((experiment, i) => [
        experiment.id,
        results[i]?.data?.iterations
      ])
    )
  );
};
