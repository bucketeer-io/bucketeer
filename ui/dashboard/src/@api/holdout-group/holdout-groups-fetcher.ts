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

export const holdoutGroupsFetcher = async (
  params?: HoldoutGroupsFetcherParams
): Promise<HoldoutGroupCollection> => {
  const requestParams = stringifyParams(pickBy(params, v => isNotEmpty(v)));

  return axiosClient
    .get<HoldoutGroupCollection>(`/v1/holdout_groups?${requestParams}`)
    .then(response => response.data);
};
