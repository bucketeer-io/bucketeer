import axiosClient from '@api/axios-client';
import { HoldoutGroupResponse } from '@types';

export interface HoldoutGroupArchiverParams {
  id: string;
  environmentId: string;
}

export const holdoutGroupArchiver = async (
  params: HoldoutGroupArchiverParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .post<HoldoutGroupResponse>('/v1/holdout_group/archive', params)
    .then(response => response.data);
};
