import {
  HoldoutGroupCreatorParams,
  HoldoutGroupUpdaterParams
} from '@api/holdout-group';
import {
  HOLDOUT_GROUP_DEFAULT_PERCENTAGE,
  HOLDOUT_GROUP_DEFAULT_PERIOD_MONTHS
} from 'constants/holdout-group';
import { HoldoutGroup } from '@types';
import { HoldoutGroupEditableFields } from 'utils/holdout-group';
import { HoldoutGroupFormValues } from './form-schema';

const NO_TIMESTAMP = '0';

const toEpochSeconds = (date: Date) =>
  String(Math.floor(date.getTime() / 1000));

const hasTimestamp = (value?: string) => !!value && value !== NO_TIMESTAMP;

const sameIds = (a: string[], b: string[]) =>
  a.length === b.length && a.every(id => b.includes(id));

// The same day and time `months` later, or the last day of that month when
// it has no such day.
const addMonths = (date: Date, months: number) => {
  const result = new Date(date);
  const day = result.getDate();
  result.setDate(1);
  result.setMonth(result.getMonth() + months);
  const lastDay = new Date(
    result.getFullYear(),
    result.getMonth() + 1,
    0
  ).getDate();
  result.setDate(Math.min(day, lastDay));
  return result;
};

// What the create form starts with: a HASH group of the default percentage
// that starts at the next full hour and lasts the default period.
export const getHoldoutGroupCreateDefaultValues = (
  now: Date = new Date()
): HoldoutGroupFormValues => {
  const startAt = new Date(now);
  startAt.setMinutes(0, 0, 0);
  startAt.setHours(startAt.getHours() + 1);
  const stopAt = addMonths(startAt, HOLDOUT_GROUP_DEFAULT_PERIOD_MONTHS);

  return {
    name: '',
    description: '',
    assignmentType: 'HASH',
    percentage: String(HOLDOUT_GROUP_DEFAULT_PERCENTAGE),
    segmentId: '',
    startAt: toEpochSeconds(startAt),
    stopAt: toEpochSeconds(stopAt),
    hasAnalysisPeriod: false,
    startAnalysisAt: '',
    measurement: 'BUCKETEER',
    goalIds: []
  };
};

// The request that creates the group of the form. Only the field of the
// chosen assignment type is sent, and the goals only when the group is to be
// measured in Bucketeer: a group that is analyzed externally is created
// without goals whatever the goal picker held before.
export const toHoldoutGroupCreatorParams = (
  values: HoldoutGroupFormValues,
  environmentId: string
): HoldoutGroupCreatorParams => {
  const params: HoldoutGroupCreatorParams = {
    environmentId,
    name: values.name.trim(),
    description: values.description,
    assignmentType: values.assignmentType,
    startAt: values.startAt,
    stopAt: values.stopAt
  };
  if (values.assignmentType === 'HASH') {
    params.percentage = Number(values.percentage);
  } else {
    params.segmentId = values.segmentId;
  }
  if (values.hasAnalysisPeriod && hasTimestamp(values.startAnalysisAt)) {
    params.startAnalysisAt = values.startAnalysisAt;
  }
  if (values.measurement === 'BUCKETEER' && values.goalIds.length) {
    params.goalIds = [...values.goalIds];
  }
  return params;
};

// The values the edit form starts with.
export const toHoldoutGroupFormValues = (
  group: HoldoutGroup
): HoldoutGroupFormValues => ({
  name: group.name,
  description: group.description || '',
  assignmentType: group.assignmentType,
  percentage: group.assignmentType === 'HASH' ? String(group.percentage) : '',
  segmentId: group.segmentId || '',
  startAt: group.startAt,
  stopAt: group.stopAt,
  hasAnalysisPeriod: hasTimestamp(group.startAnalysisAt),
  startAnalysisAt: hasTimestamp(group.startAnalysisAt)
    ? group.startAnalysisAt
    : '',
  measurement: group.goalIds?.length ? 'BUCKETEER' : 'EXTERNAL',
  goalIds: [...(group.goalIds || [])]
});

// The request that updates the group to the values of the form, or null when
// the form changes nothing. A field is sent only when it changed and the
// status of the group lets an update change it.
export const toHoldoutGroupUpdaterParams = (
  group: HoldoutGroup,
  values: HoldoutGroupFormValues,
  editable: HoldoutGroupEditableFields
): HoldoutGroupUpdaterParams | null => {
  const params: HoldoutGroupUpdaterParams = {
    id: group.id,
    environmentId: group.environmentId
  };
  let changed = false;

  const name = values.name.trim();
  if (editable.name && name !== group.name) {
    params.name = name;
    changed = true;
  }
  if (
    editable.description &&
    values.description !== (group.description || '')
  ) {
    params.description = values.description;
    changed = true;
  }
  if (editable.startAt && values.startAt !== group.startAt) {
    params.startAt = values.startAt;
    changed = true;
  }
  if (editable.stopAt && values.stopAt !== group.stopAt) {
    params.stopAt = values.stopAt;
    changed = true;
  }
  if (editable.startAnalysisAt) {
    const current = hasTimestamp(group.startAnalysisAt)
      ? group.startAnalysisAt
      : NO_TIMESTAMP;
    const next =
      values.hasAnalysisPeriod && hasTimestamp(values.startAnalysisAt)
        ? values.startAnalysisAt
        : NO_TIMESTAMP;
    const clears = next === NO_TIMESTAMP;
    if (next !== current && (!clears || editable.clearStartAnalysisAt)) {
      params.startAnalysisAt = next;
      changed = true;
    }
  }
  if (editable.goals !== 'LOCKED') {
    const current = group.goalIds || [];
    // While the group serves, its goals are kept whatever the form holds.
    const next =
      editable.goals === 'ADD_ONLY'
        ? [...current, ...values.goalIds.filter(id => !current.includes(id))]
        : [...values.goalIds];
    if (!sameIds(next, current)) {
      params.goalIds = { values: next };
      changed = true;
    }
  }

  return changed ? params : null;
};
