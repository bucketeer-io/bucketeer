import {
  experimentIterationsFetcher,
  ExperimentIterationParams,
  ExperimentIterationsResponse
} from '@api/experiment';
import { useQuery } from '@tanstack/react-query';
import type { QueryOptionsRespond } from '@types';

type QueryOptions = QueryOptionsRespond<ExperimentIterationsResponse> & {
  params: ExperimentIterationParams;
};

export const EXPERIMENT_ITERATIONS_QUERY_KEY = 'experiment-iterations';

export const useQueryExperimentIterations = (options: QueryOptions) => {
  const { params, ...queryOptions } = options;
  return useQuery({
    queryKey: [EXPERIMENT_ITERATIONS_QUERY_KEY, params],
    queryFn: async () => experimentIterationsFetcher(params),
    // Another tab can stop or start an iteration without changing the experiment.
    staleTime: 0,
    ...queryOptions
  });
};
