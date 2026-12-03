import {
  featureEnvironmentsFetcher,
  FeatureEnvironmentsFetcherParams,
  FeatureEnvironmentsResponse
} from '@api/features';
import { useQuery } from '@tanstack/react-query';
import type { QueryOptionsRespond } from '@types';

type QueryOptions = QueryOptionsRespond<FeatureEnvironmentsResponse> & {
  params?: FeatureEnvironmentsFetcherParams;
};

export const FEATURE_ENVIRONMENTS_QUERY_KEY = 'feature-environments';

export const useQueryFeatureEnvironments = (options?: QueryOptions) => {
  const { params, ...queryOptions } = options || {};
  const query = useQuery({
    queryKey: [FEATURE_ENVIRONMENTS_QUERY_KEY, params],
    queryFn: async () => {
      return featureEnvironmentsFetcher(params);
    },
    ...queryOptions
  });
  return query;
};
