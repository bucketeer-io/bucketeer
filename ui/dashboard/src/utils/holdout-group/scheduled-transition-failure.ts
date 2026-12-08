import { HOLDOUT_GROUP_SEGMENT_MAX_USERS } from 'constants/holdout-group';
import {
  HoldoutGroup,
  HoldoutGroupScheduledTransitionFailureReason
} from '@types';
import { isHoldoutGroupStopped } from './access';

// What the last scheduled-transition failure of a group is about.
// START, START_ANALYSIS, STOP: the transition is still due, and the batch job
// requests it again on every run.
// START_MISSED: the start of a group that was stopped at its scheduled stop
// without ever starting. Nothing is retried.
// UNKNOWN: a transition this dashboard does not know.
export type HoldoutScheduledTransitionFailureKind =
  'START' | 'START_ANALYSIS' | 'STOP' | 'START_MISSED' | 'UNKNOWN';

export interface HoldoutScheduledTransitionFailureSummary {
  kind: HoldoutScheduledTransitionFailureKind;
  // INTERNAL for a reason this dashboard does not know.
  reason: HoldoutGroupScheduledTransitionFailureReason;
  // Epoch seconds.
  firstFailedAt: string;
  lastFailedAt: string;
  // How many times the transition has failed. At least 1.
  count: number;
  // Whether the batch job requests the transition again.
  isRetried: boolean;
  // Translation keys. The title names the transition on the page of the
  // group and the label names it in the list. The when text says when it
  // failed and interpolates `times`, `first` and `last`. The retry text says
  // what happens next without the administrator, the reason why the last
  // attempt failed, and the advice what the administrator can do.
  titleKey: string;
  labelKey: string;
  whenKey: string;
  retryKey: string;
  reasonKey: string;
  adviceKey: string;
  // What the reason and the advice interpolate.
  values: Record<string, string>;
}

const PREFIX = 'holdout:failure';

const KIND_KEYS: Record<HoldoutScheduledTransitionFailureKind, string> = {
  START: 'start',
  START_ANALYSIS: 'start-analysis',
  STOP: 'stop',
  START_MISSED: 'start-missed',
  UNKNOWN: 'unknown'
};

const REASON_KEYS: Record<
  HoldoutGroupScheduledTransitionFailureReason,
  string
> = {
  INTERNAL: 'internal',
  SEGMENT_NOT_FOUND: 'segment-not-found',
  SEGMENT_UPLOADING: 'segment-uploading',
  SEGMENT_TOO_LARGE: 'segment-too-large',
  SERVING_GROUP_EXISTS: 'serving-group-exists',
  PERIOD_OVERLAP: 'period-overlap',
  TIMED_OUT: 'timed-out'
};

const REASONS = Object.keys(
  REASON_KEYS
) as HoldoutGroupScheduledTransitionFailureReason[];

const toReason = (
  reason: unknown
): HoldoutGroupScheduledTransitionFailureReason =>
  REASONS.find(item => item === reason) ?? 'INTERNAL';

const toKind = (
  group: Pick<HoldoutGroup, 'status' | 'lastScheduledTransitionFailure'>
): HoldoutScheduledTransitionFailureKind => {
  switch (group.lastScheduledTransitionFailure?.transition) {
    case 'START':
      // The API keeps the failure of a start on a group that has stopped
      // only when the group was stopped without ever starting.
      return isHoldoutGroupStopped(group) ? 'START_MISSED' : 'START';
    case 'START_ANALYSIS':
      return 'START_ANALYSIS';
    case 'STOP':
      return 'STOP';
    default:
      return 'UNKNOWN';
  }
};

const toRetryKey = (kind: HoldoutScheduledTransitionFailureKind) => {
  switch (kind) {
    case 'START':
      return `${PREFIX}.retried-start`;
    case 'START_MISSED':
      return `${PREFIX}.not-retried`;
    default:
      return `${PREFIX}.retried`;
  }
};

// What the administrator can do depends on the reason only for a start: it
// is the one transition that fails for a reason of the group itself. A stop
// that failed for a group that has not started is the stop of a group whose
// whole period was missed, which cannot be stopped by hand.
const toAdviceKey = (
  kind: HoldoutScheduledTransitionFailureKind,
  reason: HoldoutGroupScheduledTransitionFailureReason,
  status: HoldoutGroup['status']
) => {
  switch (kind) {
    case 'START':
      return `${PREFIX}.advice.start.${REASON_KEYS[reason]}`;
    case 'STOP':
      return status === 'WAITING'
        ? `${PREFIX}.advice.stop-waiting`
        : `${PREFIX}.advice.stop`;
    default:
      return `${PREFIX}.advice.${KIND_KEYS[kind]}`;
  }
};

// The last scheduled-transition failure of a group as the dashboard shows
// it, or undefined for a group without one.
export const getHoldoutScheduledTransitionFailure = (
  group: Pick<HoldoutGroup, 'status' | 'lastScheduledTransitionFailure'>
): HoldoutScheduledTransitionFailureSummary | undefined => {
  const failure = group.lastScheduledTransitionFailure;
  if (!failure) return undefined;

  const kind = toKind(group);
  const reason = toReason(failure.reason);
  const count = Math.max(1, Math.floor(Number(failure.count)) || 1);
  return {
    kind,
    reason,
    firstFailedAt: failure.firstFailedAt,
    lastFailedAt: failure.lastFailedAt,
    count,
    isRetried: kind !== 'START_MISSED',
    titleKey: `${PREFIX}.title.${KIND_KEYS[kind]}`,
    labelKey: `${PREFIX}.label.${KIND_KEYS[kind]}`,
    whenKey:
      count > 1 ? `${PREFIX}.failed-repeatedly` : `${PREFIX}.failed-once`,
    retryKey: toRetryKey(kind),
    reasonKey: `${PREFIX}.reason.${REASON_KEYS[reason]}`,
    adviceKey: toAdviceKey(kind, reason, group.status),
    values: { limit: HOLDOUT_GROUP_SEGMENT_MAX_USERS.toLocaleString() }
  };
};

// What the dashboard says about a failure. The page of the group and the
// list say the same, the page under a heading for each part and the list in
// the tooltip of the label.
export interface HoldoutScheduledTransitionFailureTexts {
  // Which transition failed, as a sentence and as the label of the list.
  title: string;
  label: string;
  // When it failed, and what happens next without the administrator.
  when: string[];
  // Why the last attempt failed.
  why: string[];
  // What the administrator can do.
  whatToDo: string[];
}

export const toHoldoutScheduledTransitionFailureTexts = (
  failure: HoldoutScheduledTransitionFailureSummary,
  translate: (key: string, values?: Record<string, string>) => string,
  // Formats a time in epoch seconds.
  formatDateTime: (value: string) => string
): HoldoutScheduledTransitionFailureTexts => ({
  title: translate(failure.titleKey),
  label: translate(failure.labelKey),
  when: [
    translate(failure.whenKey, {
      times: failure.count.toLocaleString(),
      first: formatDateTime(failure.firstFailedAt),
      last: formatDateTime(failure.lastFailedAt)
    }),
    translate(failure.retryKey)
  ],
  why: [translate(failure.reasonKey, failure.values)],
  whatToDo: [translate(failure.adviceKey, failure.values)]
});
