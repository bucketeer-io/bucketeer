import axiosClient from '@api/axios-client';
import pickBy from 'lodash/pickBy';
import {
  HoldoutGroupCoverageDismissalResponse,
  HoldoutGroupCoverageReport
} from '@types';
import { isNotEmpty } from 'utils/data-type';
import { stringifyParams } from 'utils/search-params';

export interface HoldoutGroupCoverageReportFetcherParams {
  id: string;
  environmentId: string;
  // At most 100. Omitted means 100.
  pageSize?: number;
  cursor?: string;
  // Omitted means every entry, true the dismissed entries and false the
  // entries that are not dismissed.
  dismissed?: boolean;
}

export const holdoutGroupCoverageReportFetcher = async (
  params?: HoldoutGroupCoverageReportFetcherParams
): Promise<HoldoutGroupCoverageReport> => {
  const requestParams = stringifyParams(pickBy(params, v => isNotEmpty(v)));

  return axiosClient
    .get<HoldoutGroupCoverageReport>(
      `/v1/holdout_group/coverage_report?${requestParams}`
    )
    .then(response => response.data);
};

export interface HoldoutGroupCoverageEntryDismisserParams {
  id: string;
  environmentId: string;
  featureId: string;
  // Why the flag is left out of the group. Dismissing an entry that is
  // dismissed already replaces its note.
  note: string;
}

export const holdoutGroupCoverageEntryDismisser = async (
  params: HoldoutGroupCoverageEntryDismisserParams
): Promise<HoldoutGroupCoverageDismissalResponse> => {
  return axiosClient
    .post<HoldoutGroupCoverageDismissalResponse>(
      '/v1/holdout_group/coverage_report/dismiss',
      params
    )
    .then(response => response.data);
};

export interface HoldoutGroupCoverageEntryRestorerParams {
  id: string;
  environmentId: string;
  featureId: string;
}

// Undoes the dismissal of an entry.
export const holdoutGroupCoverageEntryRestorer = async (
  params: HoldoutGroupCoverageEntryRestorerParams
): Promise<void> => {
  return axiosClient
    .post('/v1/holdout_group/coverage_report/restore', params)
    .then(() => undefined);
};
