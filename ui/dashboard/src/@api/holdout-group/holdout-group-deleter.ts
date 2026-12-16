import axiosClient from '@api/axios-client';
import pickBy from 'lodash/pickBy';
import { isNotEmpty } from 'utils/data-type';
import { stringifyParams } from 'utils/search-params';

export interface HoldoutGroupDeleterParams {
  id: string;
  environmentId: string;
}

export const holdoutGroupDeleter = async (
  params: HoldoutGroupDeleterParams
) => {
  const requestParams = stringifyParams(pickBy(params, v => isNotEmpty(v)));

  return axiosClient
    .delete(`/v1/holdout_group?${requestParams}`)
    .then(response => response.data);
};
