import axiosClient from '@api/axios-client';
import { ExperimentIteration } from '@types';
import { EnrollmentTarget } from './experiment-creator';

export interface ExperimentIterationParams {
  id: string;
  environmentId: string;
}

export interface ExperimentIterationsResponse {
  iterations: ExperimentIteration[];
}

export interface ExperimentIterationResponse {
  iteration: ExperimentIteration;
}

export interface ExperimentIterationStarterParams extends ExperimentIterationParams {
  resetSamplingSeed: boolean;
  // Unset counts every user of the flag version.
  enrollmentTarget?: EnrollmentTarget;
}

export const experimentIterationsFetcher = async (
  params: ExperimentIterationParams
): Promise<ExperimentIterationsResponse> => {
  return axiosClient
    .get<ExperimentIterationsResponse>('/v1/experiment/iterations', { params })
    .then(response => response.data);
};

export const experimentIterationStarter = async (
  params: ExperimentIterationStarterParams
): Promise<ExperimentIterationResponse> => {
  return axiosClient
    .post<ExperimentIterationResponse>('/v1/experiment/iteration/start', params)
    .then(response => response.data);
};

export const experimentIterationStopper = async (
  params: ExperimentIterationParams
): Promise<ExperimentIterationResponse> => {
  return axiosClient
    .post<ExperimentIterationResponse>('/v1/experiment/iteration/stop', params)
    .then(response => response.data);
};
