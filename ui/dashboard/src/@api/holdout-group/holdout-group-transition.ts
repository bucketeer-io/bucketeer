import axiosClient from '@api/axios-client';
import { HoldoutGroupResponse, HoldoutGroupTransitionMode } from '@types';

export interface HoldoutGroupTransitionParams {
  id: string;
  environmentId: string;
  // Omitted means MANUAL.
  mode?: HoldoutGroupTransitionMode;
}

// WAITING to RUNNING.
export const holdoutGroupStarter = async (
  params: HoldoutGroupTransitionParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .post<HoldoutGroupResponse>('/v1/holdout_group/start', params)
    .then(response => response.data);
};

// RUNNING to ANALYSIS.
export const holdoutGroupAnalysisStarter = async (
  params: HoldoutGroupTransitionParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .post<HoldoutGroupResponse>('/v1/holdout_group/start_analysis', params)
    .then(response => response.data);
};

// RUNNING or ANALYSIS to FORCE_STOPPED when the mode is MANUAL.
export const holdoutGroupStopper = async (
  params: HoldoutGroupTransitionParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .post<HoldoutGroupResponse>('/v1/holdout_group/stop', params)
    .then(response => response.data);
};
