import axiosClient from '@api/axios-client';
import { HoldoutGroupResponse } from '@types';

// Every field except the identifiers is optional: an omitted field is left
// unchanged, and the server rejects a request that changes nothing.
export interface HoldoutGroupUpdaterParams {
  id: string;
  environmentId: string;
  name?: string;
  description?: string;
  // Epoch seconds.
  startAt?: string;
  stopAt?: string;
  // Epoch seconds. '0' removes the scheduled analysis period.
  startAnalysisAt?: string;
  // Replaces the goals of the group.
  goalIds?: { values: string[] };
}

export const holdoutGroupUpdater = async (
  params: HoldoutGroupUpdaterParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .patch<HoldoutGroupResponse>('/v1/holdout_group', params)
    .then(response => response.data);
};
