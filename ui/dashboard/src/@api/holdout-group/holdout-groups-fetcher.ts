import axiosClient from '@api/axios-client';
import pickBy from 'lodash/pickBy';
import {
  HoldoutGroupCollection,
  HoldoutGroupOrderBy,
  HoldoutGroupStatus,
  OrderDirection
} from '@types';
import { isNotEmpty } from 'utils/data-type';
import { stringifyParams } from 'utils/search-params';

export interface HoldoutGroupsFetcherParams {
  environmentId: string;
  pageSize?: number;
  cursor?: string;
  orderBy?: HoldoutGroupOrderBy;
  orderDirection?: OrderDirection;
  // Empty means every status.
  statuses?: HoldoutGroupStatus[];
  // Omitted means archived and not archived groups together.
  archived?: boolean;
  // Matches the name and the description.
  searchKeyword?: string;
}

export interface HoldoutGroupsFetcherOptions {
  // Milliseconds after which the request fails. Omitted means no limit.
  timeout?: number;
}

export const holdoutGroupsFetcher = async (
  params?: HoldoutGroupsFetcherParams,
  options?: HoldoutGroupsFetcherOptions
): Promise<HoldoutGroupCollection> => {
  const requestParams = stringifyParams(pickBy(params, v => isNotEmpty(v)));
  const url = `/v1/holdout_groups?${requestParams}`;

  return (
    options?.timeout
      ? axiosClient.get<HoldoutGroupCollection>(url, {
          timeout: options.timeout
        })
      : axiosClient.get<HoldoutGroupCollection>(url)
  ).then(response => response.data);
};
