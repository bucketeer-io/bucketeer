import axiosClient from '@api/axios-client';
import pickBy from 'lodash/pickBy';
import { HoldoutGroupResponse } from '@types';
import { isNotEmpty } from 'utils/data-type';

export interface HoldoutGroupFetcherParams {
  id: string;
  environmentId: string;
}

export const holdoutGroupFetcher = async (
  params?: HoldoutGroupFetcherParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .get<HoldoutGroupResponse>('/v1/holdout_group', {
      params: pickBy(params, v => isNotEmpty(v))
    })
    .then(response => response.data);
};
