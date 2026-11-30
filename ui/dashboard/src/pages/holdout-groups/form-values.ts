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

// The value of a timestamp field for what its date picker holds: epoch
// seconds, or nothing once the date is cleared, so that a required field
// that was emptied fails validation instead of keeping its last date.
export const toHoldoutGroupTimestampValue = (date: Date | null): string =>
  date ? toEpochSeconds(date) : '';

const sameIds = (a: string[], b: string[]) =>
  a.length === b.length && a.every(id => b.includes(id));

// The goals the group has now with what the form added and removed since it
// was opened. While the group serves, no goal is removed whatever the form
// holds.
const mergeGoalIds = (
  formGoalIds: string[],
  openedGoalIds: string[],
  currentGoalIds: string[],
  mode: HoldoutGroupEditableFields['goals']
): string[] => {
  if (mode === 'LOCKED') return [...currentGoalIds];
  const added = formGoalIds.filter(id => !openedGoalIds.includes(id));
  const removed =
    mode === 'REPLACE'
      ? openedGoalIds.filter(id => !formGoalIds.includes(id))
      : [];
  return [
    ...currentGoalIds.filter(id => !removed.includes(id)),
    ...added.filter(id => !currentGoalIds.includes(id))
  ];
};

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

// The values of an open edit form once the group was changed elsewhere:
// `opened` is the group the form was filled from and `current` the group as
// it is now. A field the form left alone takes the value the group has now,
// so the form shows it and validates against it. A field the form changed
// keeps its value, unless the status of the group no longer lets an update
// change it.
export const rebaseHoldoutGroupFormValues = (
  values: HoldoutGroupFormValues,
  opened: HoldoutGroup,
  current: HoldoutGroup,
  editable: HoldoutGroupEditableFields
): HoldoutGroupFormValues => {
  const from = toHoldoutGroupFormValues(opened);
  const to = toHoldoutGroupFormValues(current);
  const pick = <K extends keyof HoldoutGroupFormValues>(
    key: K,
    canEdit: boolean
  ): HoldoutGroupFormValues[K] =>
    canEdit && values[key] !== from[key] ? values[key] : to[key];

  // The switch of the analysis period and its time are one choice, and the
  // time counts only while the switch is on: a time that was chosen and then
  // switched off again is not a change.
  const changedAnalysisPeriod =
    values.hasAnalysisPeriod !== from.hasAnalysisPeriod ||
    (values.hasAnalysisPeriod &&
      values.startAnalysisAt !== from.startAnalysisAt);
  const keepsAnalysisPeriod =
    editable.startAnalysisAt &&
    changedAnalysisPeriod &&
    (values.hasAnalysisPeriod || editable.clearStartAnalysisAt);

  return {
    ...to,
    name: pick('name', editable.name),
    description: pick('description', editable.description),
    startAt: pick('startAt', editable.startAt),
    stopAt: pick('stopAt', editable.stopAt),
    hasAnalysisPeriod: keepsAnalysisPeriod
      ? values.hasAnalysisPeriod
      : to.hasAnalysisPeriod,
    startAnalysisAt: keepsAnalysisPeriod
      ? values.startAnalysisAt
      : to.startAnalysisAt,
    goalIds: mergeGoalIds(
      values.goalIds,
      from.goalIds,
      to.goalIds,
      editable.goals
    )
  };
};

// The request that updates the group to what the form changed, or null when
// the form changes nothing. `opened` is the group the form was filled from and
// `group` is the group as it is now; they differ when the group was changed
// elsewhere while the form was open. A field is sent only when the form
// changed it from the value it was opened with, the group does not hold that
// value already, and the status of the group lets an update change it. A
// field the form left alone is never sent, so it cannot undo a change made
// elsewhere.
export const toHoldoutGroupUpdaterParams = (
  group: HoldoutGroup,
  values: HoldoutGroupFormValues,
  editable: HoldoutGroupEditableFields,
  opened: HoldoutGroup = group
): HoldoutGroupUpdaterParams | null => {
  const params: HoldoutGroupUpdaterParams = {
    id: group.id,
    environmentId: group.environmentId
  };
  let changed = false;

  const isEdited = <T>(value: T, openedValue: T, currentValue: T) =>
    value !== openedValue && value !== currentValue;
  const analysisStartOf = (source: HoldoutGroup) =>
    hasTimestamp(source.startAnalysisAt)
      ? source.startAnalysisAt
      : NO_TIMESTAMP;

  const name = values.name.trim();
  if (editable.name && isEdited(name, opened.name, group.name)) {
    params.name = name;
    changed = true;
  }
  if (
    editable.description &&
    isEdited(
      values.description,
      opened.description || '',
      group.description || ''
    )
  ) {
    params.description = values.description;
    changed = true;
  }
  if (
    editable.startAt &&
    isEdited(values.startAt, opened.startAt, group.startAt)
  ) {
    params.startAt = values.startAt;
    changed = true;
  }
  if (editable.stopAt && isEdited(values.stopAt, opened.stopAt, group.stopAt)) {
    params.stopAt = values.stopAt;
    changed = true;
  }
  if (editable.startAnalysisAt) {
    const next =
      values.hasAnalysisPeriod && hasTimestamp(values.startAnalysisAt)
        ? values.startAnalysisAt
        : NO_TIMESTAMP;
    const clears = next === NO_TIMESTAMP;
    if (
      isEdited(next, analysisStartOf(opened), analysisStartOf(group)) &&
      (!clears || editable.clearStartAnalysisAt)
    ) {
      params.startAnalysisAt = next;
      changed = true;
    }
  }
  if (editable.goals !== 'LOCKED') {
    const current = group.goalIds || [];
    const next = mergeGoalIds(
      values.goalIds,
      opened.goalIds || [],
      current,
      editable.goals
    );
    if (!sameIds(next, current)) {
      params.goalIds = { values: next };
      changed = true;
    }
  }

  return changed ? params : null;
};
