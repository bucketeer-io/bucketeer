import {
  holdoutGroupsFetcher,
  HoldoutGroupsFetcherParams
} from '@api/holdout-group';
import { useQuery } from '@tanstack/react-query';
import type { HoldoutGroupCollection, QueryOptionsRespond } from '@types';

type QueryOptions = QueryOptionsRespond<HoldoutGroupCollection> & {
  params?: HoldoutGroupsFetcherParams;
};

export const HOLDOUT_GROUPS_QUERY_KEY = 'holdout-groups';

export const useQueryHoldoutGroups = (options?: QueryOptions) => {
  const { params, ...queryOptions } = options || {};
  const query = useQuery({
    queryKey: [HOLDOUT_GROUPS_QUERY_KEY, params],
    queryFn: async () => {
      return holdoutGroupsFetcher(params);
    },
    ...queryOptions
  });
  return query;
};
