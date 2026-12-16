import axiosClient from '@api/axios-client';
import { HoldoutGroupFeatureInput, HoldoutGroupResponse } from '@types';

export interface HoldoutGroupFeaturesAdderParams {
  id: string;
  environmentId: string;
  features: HoldoutGroupFeatureInput[];
}

export const holdoutGroupFeaturesAdder = async (
  params: HoldoutGroupFeaturesAdderParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .post<HoldoutGroupResponse>('/v1/holdout_group/features', params)
    .then(response => response.data);
};

export interface HoldoutGroupFeaturesRemoverParams {
  id: string;
  environmentId: string;
  featureIds: string[];
}

export const holdoutGroupFeaturesRemover = async (
  params: HoldoutGroupFeaturesRemoverParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .post<HoldoutGroupResponse>('/v1/holdout_group/remove_features', params)
    .then(response => response.data);
};
