import {
  holdoutGroupFetcher,
  HoldoutGroupFetcherParams
} from '@api/holdout-group';
import { useQuery } from '@tanstack/react-query';
import type { HoldoutGroupResponse, QueryOptionsRespond } from '@types';

type QueryOptions = QueryOptionsRespond<HoldoutGroupResponse> & {
  params?: HoldoutGroupFetcherParams;
};

export const HOLDOUT_GROUP_DETAILS_QUERY_KEY = 'holdout-group-details';

export const useQueryHoldoutGroupDetails = (options?: QueryOptions) => {
  const { params, ...queryOptions } = options || {};
  const query = useQuery({
    queryKey: [HOLDOUT_GROUP_DETAILS_QUERY_KEY, params],
    queryFn: async () => {
      return holdoutGroupFetcher(params);
    },
    ...queryOptions
  });
  return query;
};
