import { Experiment, Goal, HoldoutGroup, HoldoutGroupStatus } from '@types';
import { isHoldoutGroupServing } from './access';

type GroupState = Pick<HoldoutGroup, 'status' | 'archived' | 'deleted'>;

const NO_TIMESTAMP = '0';

// The statuses at which the API protects the target flags of a group: a flag
// that is a current target cannot be archived, and the variation the group
// serves cannot be deleted.
export const HOLDOUT_GROUP_ACTIVE_STATUSES: readonly HoldoutGroupStatus[] = [
  'WAITING',
  'RUNNING',
  'ANALYSIS'
];

export const isHoldoutGroupActive = (group: GroupState): boolean =>
  !group.deleted &&
  !group.archived &&
  HOLDOUT_GROUP_ACTIVE_STATUSES.includes(group.status);

// SERVING: the group holds users out now.
// WAITING: the group has not started and holds users out from its start.
export type HoldoutGroupPhase = 'SERVING' | 'WAITING';

export const getHoldoutGroupPhase = (
  group: GroupState
): HoldoutGroupPhase | undefined => {
  if (!isHoldoutGroupActive(group)) return undefined;
  return isHoldoutGroupServing(group) ? 'SERVING' : 'WAITING';
};

// A flag as a current target of a group that is waiting or serving.
export interface HoldoutFlagTarget {
  group: HoldoutGroup;
  phase: HoldoutGroupPhase;
  // The variation of the flag the held-out users get.
  holdoutVariationId: string;
  // Epoch seconds.
  addedAt: string;
}

// The group that has the flag as a current target, among the groups that are
// waiting or serving. The API lets a flag be a current target of one such
// group at a time; should the list hold more, the serving group is returned,
// because it is the one evaluation applies.
export const findHoldoutFlagTarget = (
  groups: HoldoutGroup[] | undefined,
  featureId: string | undefined
): HoldoutFlagTarget | undefined => {
  if (!featureId) return undefined;
  let waiting: HoldoutFlagTarget | undefined;
  for (const group of groups || []) {
    const phase = getHoldoutGroupPhase(group);
    if (!phase) continue;
    const row = (group.features || []).find(
      feature =>
        feature.featureId === featureId &&
        (!feature.removedAt || feature.removedAt === NO_TIMESTAMP)
    );
    if (!row) continue;
    const target: HoldoutFlagTarget = {
      group,
      phase,
      holdoutVariationId: row.holdoutVariationId,
      addedAt: row.addedAt
    };
    if (phase === 'SERVING') return target;
    waiting = waiting || target;
  }
  return waiting;
};

// Whether the archive of the flag is not offered: the API rejects it while
// the flag is a current target of a waiting or serving group. A confirmation
// that reads the groups again does not offer it either until it has them
// (`isChecking`).
export const isFlagArchiveBlockedByHoldout = (
  target: HoldoutFlagTarget | undefined,
  isChecking = false
): boolean => !!target || isChecking;

// Whether the API rejects deleting the variation: it does while a waiting or
// serving group serves the variation to its held-out users.
export const isVariationDeleteBlockedByHoldout = (
  target: HoldoutFlagTarget | undefined,
  variationId: string
): boolean => !!target && target.holdoutVariationId === variationId;

// SERVING and WAITING as for the group. UNKNOWN: the groups could not be
// read, so the confirmation cannot say whether a group holds users out.
export type HoldoutFlagDisableWarningKind = HoldoutGroupPhase | 'UNKNOWN';

// What the confirmation of a flag change says about the held-out users, or
// undefined when the change does not turn the flag off or the flag is not a
// target. SERVING: they keep receiving the holdout variation. WAITING: they
// receive it from the start of the group, with the flag still off.
export const getHoldoutFlagDisableWarning = ({
  isDisabling,
  target,
  hasReadFailed = false
}: {
  isDisabling: boolean;
  target: HoldoutFlagTarget | undefined;
  hasReadFailed?: boolean;
}): HoldoutFlagDisableWarningKind | undefined => {
  if (!isDisabling) return undefined;
  if (hasReadFailed) return 'UNKNOWN';
  return target?.phase;
};

// Whether the confirmation of a flag change is held back: one that turns
// the flag off is not submitted before it has read the groups, so that it
// is never confirmed without the warning. The API accepts the change either
// way, so a read that has ended, with or without the groups, holds nothing
// back.
export const isFlagDisableConfirmationWaiting = ({
  isDisabling,
  isChecking
}: {
  isDisabling: boolean;
  isChecking: boolean;
}): boolean => isDisabling && isChecking;

// The API compares segment IDs without regard to case when it decides whether
// a segment is locked.
const isSameSegment = (a: string, b: string) =>
  a.toLowerCase() === b.toLowerCase();

// The serving SEGMENT group that holds out the users of the segment. While
// it serves, the API rejects every update of the segment, every upload of
// users to it, and its deletion. A group that has not started does not lock
// its segment.
export const findHoldoutSegmentLock = (
  groups: HoldoutGroup[] | undefined,
  segmentId: string | undefined
): HoldoutGroup | undefined => {
  if (!segmentId) return undefined;
  return (groups || []).find(
    group =>
      group.assignmentType === 'SEGMENT' &&
      !!group.segmentId &&
      isSameSegment(group.segmentId, segmentId) &&
      getHoldoutGroupPhase(group) === 'SERVING'
  );
};

// Whether the group has internal experiments. They are created when a group
// with goals starts, and they are what makes a goal of the group in use.
export const hasHoldoutGroupInternalExperiment = (
  group: Pick<HoldoutGroup, 'experimentId' | 'analysisExperimentId'>
): boolean => !!group.experimentId || !!group.analysisExperimentId;

// The groups that measure the goal, at any status and archived or not. A
// group without goals measures nothing and is never returned.
export const findHoldoutGroupsMeasuringGoal = (
  groups: HoldoutGroup[] | undefined,
  goalId: string | undefined
): HoldoutGroup[] => {
  if (!goalId) return [];
  return (groups || []).filter(
    group => !group.deleted && (group.goalIds || []).includes(goalId)
  );
};

// Whether the goal is in use although it lists no experiment and no auto
// operation, and a holdout group with internal experiments measures it. The
// goal does not list the internal experiments of a group.
export const isGoalInUseOnlyByHoldout = (
  goal: Pick<Goal, 'isInUseStatus' | 'experiments' | 'autoOpsRules'>,
  measuringGroups: HoldoutGroup[]
): boolean =>
  !!goal.isInUseStatus &&
  !goal.experiments?.length &&
  !goal.autoOpsRules?.length &&
  measuringGroups.some(hasHoldoutGroupInternalExperiment);

type ExperimentPeriod = Pick<
  Experiment,
  'featureId' | 'kind' | 'startAt' | 'stopAt' | 'stoppedAt'
>;

// The time from which the group holds users out of the flag: its start, or
// the time the flag was added when that is later.
const heldOutFrom = (target: HoldoutFlagTarget) =>
  Math.max(Number(target.group.startAt) || 0, Number(target.addedAt) || 0);

// The group that takes its held-out users out of an experiment: the flag of
// the experiment is a current target of a waiting or serving group, and the
// group holds users out of the flag during the period of the experiment. The
// experiment then counts only the users outside the holdout. Undefined for
// an internal experiment of a group, whose flag ID is the ID of the group.
export const findExperimentHoldoutTarget = (
  experiment: ExperimentPeriod,
  groups: HoldoutGroup[] | undefined
): HoldoutFlagTarget | undefined => {
  if (experiment.kind === 'HOLDOUT') return undefined;
  const target = findHoldoutFlagTarget(groups, experiment.featureId);
  if (!target) return undefined;

  // An experiment that has not been stopped carries the largest int64 as
  // the time it was stopped.
  const experimentEnd = Math.min(
    Number(experiment.stopAt) || Infinity,
    Number(experiment.stoppedAt) || Infinity
  );
  // The time both have in common. It is empty for an experiment that was
  // stopped before it started, which counted no users at all.
  const from = Math.max(heldOutFrom(target), Number(experiment.startAt) || 0);
  const until = Math.min(
    experimentEnd,
    Number(target.group.stopAt) || Infinity
  );
  return from < until ? target : undefined;
};

// The group a HOLDOUT evaluation reason names, when it is among the groups.
export const findHoldoutGroupOfReason = (
  reason: { type?: string; holdoutGroupId?: string } | undefined,
  groups: HoldoutGroup[] | undefined
): HoldoutGroup | undefined => {
  if (reason?.type !== 'HOLDOUT' || !reason.holdoutGroupId) return undefined;
  return (groups || []).find(group => group.id === reason.holdoutGroupId);
};
