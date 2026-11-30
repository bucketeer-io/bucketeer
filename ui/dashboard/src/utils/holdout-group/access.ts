import { HoldoutGroup } from '@types';

type GroupState = Pick<HoldoutGroup, 'status' | 'archived' | 'deleted'>;

const NO_TIMESTAMP = '0';

export type HoldoutGroupAction =
  | 'UPDATE'
  | 'START'
  | 'START_ANALYSIS'
  | 'STOP'
  | 'ARCHIVE'
  | 'DELETE'
  | 'ADD_FEATURES'
  | 'REMOVE_FEATURES';

// ENABLED: the API accepts the action from this account for this group.
// NEEDS_ADMIN: the status of the group allows the action, the role of the
// account does not.
// UNAVAILABLE: the API rejects the action for this group from any account.
export type HoldoutGroupActionAvailability =
  'ENABLED' | 'NEEDS_ADMIN' | 'UNAVAILABLE';

export const isHoldoutGroupServing = ({ status }: Pick<GroupState, 'status'>) =>
  status === 'RUNNING' || status === 'ANALYSIS';

export const isHoldoutGroupStopped = ({ status }: Pick<GroupState, 'status'>) =>
  status === 'STOPPED' || status === 'FORCE_STOPPED';

// Whether the status of the group allows the action, whoever asks.
export const isHoldoutGroupActionAllowedByStatus = (
  action: HoldoutGroupAction,
  group: GroupState
): boolean => {
  if (group.deleted || group.archived) return false;
  const { status } = group;
  switch (action) {
    case 'UPDATE':
      // The name and the description stay editable after the stop.
      return true;
    case 'START':
    case 'DELETE':
      return status === 'WAITING';
    case 'START_ANALYSIS':
      return status === 'RUNNING';
    case 'STOP':
      return isHoldoutGroupServing(group);
    case 'ARCHIVE':
      return isHoldoutGroupStopped(group);
    case 'ADD_FEATURES':
      // The target flags are frozen during the analysis period.
      return status === 'WAITING' || status === 'RUNNING';
    case 'REMOVE_FEATURES':
      return status === 'WAITING' || isHoldoutGroupServing(group);
  }
};

export const getHoldoutGroupActionAvailability = (
  action: HoldoutGroupAction,
  group: GroupState,
  isOrganizationAdmin: boolean
): HoldoutGroupActionAvailability => {
  if (!isHoldoutGroupActionAllowedByStatus(action, group)) return 'UNAVAILABLE';
  return isOrganizationAdmin ? 'ENABLED' : 'NEEDS_ADMIN';
};

// REPLACE: goals can be added and removed.
// ADD_ONLY: goals can be added, the current ones cannot be removed.
// LOCKED: the goals cannot be changed.
export type HoldoutGroupGoalsEditMode = 'REPLACE' | 'ADD_ONLY' | 'LOCKED';

export interface HoldoutGroupEditableFields {
  name: boolean;
  description: boolean;
  startAt: boolean;
  stopAt: boolean;
  startAnalysisAt: boolean;
  // Whether a scheduled analysis period can be removed.
  clearStartAnalysisAt: boolean;
  goals: HoldoutGroupGoalsEditMode;
}

// The fields an update of the group may change at its status. The assignment
// of a group (type, percentage, segment, seed, bucket range) is not listed:
// no update changes it at any status.
export const getHoldoutGroupEditableFields = (
  group: GroupState
): HoldoutGroupEditableFields => {
  const none: HoldoutGroupEditableFields = {
    name: false,
    description: false,
    startAt: false,
    stopAt: false,
    startAnalysisAt: false,
    clearStartAnalysisAt: false,
    goals: 'LOCKED'
  };
  if (group.deleted || group.archived) return none;
  switch (group.status) {
    case 'WAITING':
      return {
        name: true,
        description: true,
        startAt: true,
        stopAt: true,
        startAnalysisAt: true,
        clearStartAnalysisAt: true,
        goals: 'REPLACE'
      };
    case 'RUNNING':
      return {
        name: true,
        description: true,
        startAt: false,
        stopAt: true,
        startAnalysisAt: true,
        clearStartAnalysisAt: true,
        goals: 'ADD_ONLY'
      };
    case 'ANALYSIS':
      return {
        name: true,
        description: true,
        startAt: false,
        stopAt: true,
        startAnalysisAt: true,
        clearStartAnalysisAt: false,
        goals: 'ADD_ONLY'
      };
    case 'STOPPED':
    case 'FORCE_STOPPED':
      return { ...none, name: true, description: true };
    default:
      return none;
  }
};

// Whether an update may switch the analysis period of the group on or off.
// A scheduled analysis period that the status does not let an update remove
// cannot be switched off. A group without one can have it switched on, and
// off again before the update is sent.
export const canToggleHoldoutGroupAnalysisPeriod = (
  group: GroupState & Pick<HoldoutGroup, 'startAnalysisAt'>
): boolean => {
  const editable = getHoldoutGroupEditableFields(group);
  if (!editable.startAnalysisAt) return false;
  const isScheduled =
    !!group.startAnalysisAt && group.startAnalysisAt !== NO_TIMESTAMP;
  return !isScheduled || editable.clearStartAnalysisAt;
};
