import {
  holdoutGroupCoverageReportFetcher,
  HoldoutGroupCoverageReportFetcherParams
} from '@api/holdout-group';
import { useQuery } from '@tanstack/react-query';
import type { HoldoutGroupCoverageReport, QueryOptionsRespond } from '@types';

type QueryOptions = QueryOptionsRespond<HoldoutGroupCoverageReport> & {
  params?: HoldoutGroupCoverageReportFetcherParams;
};

export const HOLDOUT_GROUP_COVERAGE_REPORT_QUERY_KEY =
  'holdout-group-coverage-report';

export const useQueryHoldoutGroupCoverageReport = (options?: QueryOptions) => {
  const { params, ...queryOptions } = options || {};
  const query = useQuery({
    queryKey: [HOLDOUT_GROUP_COVERAGE_REPORT_QUERY_KEY, params],
    queryFn: async () => {
      return holdoutGroupCoverageReportFetcher(params);
    },
    ...queryOptions
  });
  return query;
};
