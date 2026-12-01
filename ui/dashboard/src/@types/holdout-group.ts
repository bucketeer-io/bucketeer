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

export type HoldoutGroupScheduledTransition =
  'TRANSITION_UNSPECIFIED' | 'START' | 'START_ANALYSIS' | 'STOP';

export type HoldoutGroupScheduledTransitionFailureReason =
  | 'INTERNAL'
  | 'SEGMENT_NOT_FOUND'
  | 'SEGMENT_UPLOADING'
  | 'SEGMENT_TOO_LARGE'
  | 'SERVING_GROUP_EXISTS'
  | 'PERIOD_OVERLAP'
  | 'TIMED_OUT';

// The last failed scheduled transition of a group. Only a transition the
// batch job requested leaves one.
export interface HoldoutGroupScheduledTransitionFailure {
  transition: HoldoutGroupScheduledTransition;
  // Why the last attempt failed.
  reason: HoldoutGroupScheduledTransitionFailureReason;
  // Epoch seconds. When the transition first failed for the time it is
  // scheduled at.
  firstFailedAt: string;
  // Epoch seconds. When the transition last failed.
  lastFailedAt: string;
  // How many times the transition has failed since firstFailedAt.
  count: number;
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
  // Set while the failure still describes the group: the group is in a
  // status the transition starts from and has the time the transition failed
  // at. Also set on a STOPPED group that was stopped without ever starting,
  // where it is the failure of the start. A web API that does not know the
  // field sends none.
  lastScheduledTransitionFailure?: HoldoutGroupScheduledTransitionFailure | null;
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

export interface HoldoutGroupCoverageDismissal {
  holdoutGroupId: string;
  featureId: string;
  environmentId: string;
  // Why the flag is left out of the group.
  note: string;
  // The email of the account that dismissed the entry.
  dismissedBy: string;
  // Epoch seconds.
  dismissedAt: string;
}

// A flag in the coverage report of a group: a flag created in the
// environment during the period of the group that is not archived and is not
// a current target of the group.
export interface HoldoutGroupCoverageEntry {
  featureId: string;
  featureName: string;
  // Epoch seconds.
  featureCreatedAt: string;
  // Whether the flag is enabled now.
  featureEnabled: boolean;
  featureMaintainer: string;
  // Epoch seconds. When the flag was last removed from the group. '0' means
  // the flag has never been a target of the group.
  removedAt: string;
  // Another waiting or serving group that has the flag as a current target.
  // Empty when there is none. The flag cannot be added while it is set.
  otherHoldoutGroupId: string;
  otherHoldoutGroupName: string;
  // Unset when the entry is not dismissed.
  dismissal?: HoldoutGroupCoverageDismissal | null;
}

export interface HoldoutGroupCoverageReport {
  // Epoch seconds. The report covers the flags created in
  // [periodStartAt, periodEndAt). The two are equal when the period has not
  // begun.
  periodStartAt: string;
  periodEndAt: string;
  // Newest flag first.
  entries: HoldoutGroupCoverageEntry[];
  cursor: string;
  totalCount: string;
}

export interface HoldoutGroupCoverageDismissalResponse {
  dismissal: HoldoutGroupCoverageDismissal;
}
