export type HoldoutGroupStatus =
  'WAITING' | 'RUNNING' | 'STOPPED' | 'FORCE_STOPPED' | 'ANALYSIS';

export type HoldoutGroupAssignmentType = 'HASH' | 'SEGMENT';

// MANUAL is what an administrator sends. SCHEDULED is what the batch job
// sends: it only succeeds once the saved timestamp has passed.
export type HoldoutGroupTransitionMode = 'MANUAL' | 'SCHEDULED';

export type HoldoutGroupOrderBy =
  'DEFAULT' | 'NAME' | 'CREATED_AT' | 'UPDATED_AT' | 'STATUS';

export interface HoldoutGroupFeature {
  id: string;
  holdoutGroupId: string;
  featureId: string;
  environmentId: string;
  holdoutVariationId: string;
  // Epoch seconds.
  addedAt: string;
  // Epoch seconds. '0' while the flag is a current target.
  removedAt: string;
}

export interface HoldoutGroup {
  id: string;
  environmentId: string;
  name: string;
  description: string;
  assignmentType: HoldoutGroupAssignmentType;
  // HASH only. Assigned by the server.
  samplingSeed: string;
  // HASH only. Start of the bucket range on [0, 100), assigned by the server.
  bucketStart: number;
  // HASH only. 0 < percentage <= 50.
  percentage: number;
  // SEGMENT only.
  segmentId: string;
  status: HoldoutGroupStatus;
  // Epoch seconds.
  startAt: string;
  stopAt: string;
  // Epoch seconds. '0' means no analysis period is scheduled.
  startAnalysisAt: string;
  // Epoch seconds. '0' means the analysis period has not started.
  analysisStartedAt: string;
  // Epoch seconds. '0' means the group has not stopped.
  stoppedAt: string;
  goalIds: string[];
  // Empty for a group that is not measured.
  experimentId: string;
  analysisExperimentId: string;
  createdBy: string;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
  archived: boolean;
  deleted: boolean;
  // The current target flags.
  features: HoldoutGroupFeature[];
}

export interface HoldoutGroupCollection {
  holdoutGroups: HoldoutGroup[];
  cursor: string;
  totalCount: string;
}

export interface HoldoutGroupResponse {
  holdoutGroup: HoldoutGroup;
}

export interface HoldoutGroupFeatureInput {
  featureId: string;
  holdoutVariationId: string;
}
