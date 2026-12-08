import axiosClient from '@api/axios-client';
import { Experiment } from '@types';

export interface ExperimentCreatorParams {
  environmentId: string;
  featureId: string;
  startAt: string;
  stopAt: string;
  goalIds: string[];
  name: string;
  baseVariationId: string;
  description?: string;
  // Binds the experiment to one rollout of the flag. An empty ruleId selects
  // the default strategy.
  enrollmentTarget?: {
    ruleId: string;
  };
}

export interface ExperimentCreateUpdateResponse {
  experiment: Experiment;
}

export const experimentCreator = async (
  params?: ExperimentCreatorParams
): Promise<ExperimentCreateUpdateResponse> => {
  return axiosClient
    .post<ExperimentCreateUpdateResponse>('/v1/experiment', params)
    .then(response => response.data);
};
