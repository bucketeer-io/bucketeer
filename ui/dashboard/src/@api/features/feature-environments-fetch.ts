import axiosClient from '@api/axios-client';
import pickBy from 'lodash/pickBy';
import { isNotEmpty } from 'utils/data-type';
import { stringifyParams } from 'utils/search-params';

export interface FeatureEnvironmentsFetcherParams {
  id: string;
  environmentId: string;
}

// The state of a feature flag in one environment.
export interface FeatureEnvironment {
  environmentId: string;
  environmentName: string;
  environmentUrlCode: string;
  projectId: string;
  enabled: boolean;
  archived: boolean;
}

export interface FeatureEnvironmentsResponse {
  environments: FeatureEnvironment[];
}

// Lists the environments in the project of `environmentId` where the flag
// exists and the current account has access.
export const featureEnvironmentsFetcher = async (
  params?: FeatureEnvironmentsFetcherParams
): Promise<FeatureEnvironmentsResponse> => {
  const requestParams = stringifyParams(pickBy(params, v => isNotEmpty(v)));

  return axiosClient
    .get<FeatureEnvironmentsResponse>(
      `/v1/feature/environments?${requestParams}`
    )
    .then(response => response.data);
};
