import axiosClient from '@api/axios-client';
import { HoldoutGroupAssignmentType, HoldoutGroupResponse } from '@types';

// The server assigns bucketStart and samplingSeed and rejects a request that
// sets either, so neither is part of the parameters.
export interface HoldoutGroupCreatorParams {
  environmentId: string;
  name: string;
  description?: string;
  assignmentType: HoldoutGroupAssignmentType;
  // HASH only. 0 < percentage <= 50.
  percentage?: number;
  // SEGMENT only.
  segmentId?: string;
  // Epoch seconds.
  startAt: string;
  stopAt: string;
  // Epoch seconds. Omitted means no analysis period.
  startAnalysisAt?: string;
  // Omitted or empty means the group is not measured.
  goalIds?: string[];
}

export const holdoutGroupCreator = async (
  params: HoldoutGroupCreatorParams
): Promise<HoldoutGroupResponse> => {
  return axiosClient
    .post<HoldoutGroupResponse>('/v1/holdout_group', params)
    .then(response => response.data);
};
