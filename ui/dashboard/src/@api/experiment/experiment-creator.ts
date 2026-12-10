import axiosClient from '@api/axios-client';
import { Experiment, ExperimentEnrollment } from '@types';

// An empty ruleId selects the default strategy. The bound strategy serves the
// rollout from the start of the experiment.
export interface EnrollmentTarget {
  ruleId: string;
  rolloutStrategy?: ExperimentEnrollment['rolloutStrategy'];
}

export interface ExperimentCreatorParams {
  environmentId: string;
  featureId: string;
  startAt: string;
  stopAt: string;
  goalIds: string[];
  name: string;
  baseVariationId: string;
  description?: string;
  enrollmentTarget?: EnrollmentTarget;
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
