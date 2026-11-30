import {
  holdoutGroupCoverageReportFetcher,
  HoldoutGroupCoverageReportFetcherParams
} from '@api/holdout-group';
import { QueryClient, useQuery } from '@tanstack/react-query';
import type { HoldoutGroupCoverageReport, QueryOptionsRespond } from '@types';

type QueryOptions = QueryOptionsRespond<HoldoutGroupCoverageReport> & {
  params?: HoldoutGroupCoverageReportFetcherParams;
  // What the report depends on besides the request: the values of the group
  // that decide its period. A report read for other values is not reused.
  periodKey?: string;
};

export const HOLDOUT_GROUP_COVERAGE_REPORT_QUERY_KEY =
  'holdout-group-coverage-report';

// The key of the query of one filter and page of a report.
export const toHoldoutGroupCoverageReportQueryKey = (
  params?: HoldoutGroupCoverageReportFetcherParams,
  periodKey?: string
) => [HOLDOUT_GROUP_COVERAGE_REPORT_QUERY_KEY, params, periodKey];

export const useQueryHoldoutGroupCoverageReport = (options?: QueryOptions) => {
  const { params, periodKey, ...queryOptions } = options || {};
  const query = useQuery({
    queryKey: toHoldoutGroupCoverageReportQueryKey(params, periodKey),
    queryFn: async () => {
      return holdoutGroupCoverageReportFetcher(params);
    },
    ...queryOptions
  });
  return query;
};

// Marks every report that was read as out of date, whatever its filter and
// page, and reads the one on the page again. A report that turns out to be
// out of date is so for every filter and page that was read with it.
export const invalidateHoldoutGroupCoverageReports = (
  queryClient: QueryClient
) =>
  queryClient.invalidateQueries({
    queryKey: [HOLDOUT_GROUP_COVERAGE_REPORT_QUERY_KEY]
  });
