import axiosClient from '@api/axios-client';
import { ExperimentStatus } from '@types';
import {
  EnrollmentTarget,
  ExperimentCreateUpdateResponse
} from './experiment-creator';

export interface ExperimentUpdaterParams {
  id?: string;
  environmentId: string;
  name?: string;
  description?: string;
  startAt?: string;
  stopAt?: string;
  archived?: boolean;
  status?: {
    status: ExperimentStatus;
  };
  // Replaces the rollout of a waiting experiment. The rule stays the same.
  enrollmentTarget?: EnrollmentTarget;
  // With FORCE_STOPPED: the one variation the bound strategy serves from the
  // stop on. Unset keeps the rollout of the experiment on the flag.
  ruleVariationId?: string;
}

export const experimentUpdater = async (
  params?: ExperimentUpdaterParams
): Promise<ExperimentCreateUpdateResponse> => {
  return axiosClient
    .patch<ExperimentCreateUpdateResponse>('/v1/experiment', params)
    .then(response => response.data);
};
