import type { HoldoutGroupCoverageReportFetcherParams } from '@api/holdout-group';
import {
  HOLDOUT_GROUP_COVERAGE_NOTE_MAX_LENGTH,
  HOLDOUT_GROUP_COVERAGE_PAGE_SIZE,
  HOLDOUT_GROUP_COVERAGE_REFETCH_INTERVAL_MS
} from 'constants/holdout-group';
import {
  HoldoutGroup,
  HoldoutGroupCoverageEntry,
  HoldoutGroupCoverageReport
} from '@types';
import {
  getHoldoutGroupActionAvailability,
  HoldoutGroupActionAvailability,
  isHoldoutGroupActionAllowedByStatus,
  isHoldoutGroupStopped
} from './access';
import { parseHoldoutError } from './errors';
import { getHoldoutScheduledTransitionFailure } from './scheduled-transition-failure';

type GroupState = Pick<HoldoutGroup, 'status' | 'archived' | 'deleted'>;

// OPEN: the entries that are not dismissed. DISMISSED: the dismissed
// entries. ALL: both.
export type HoldoutCoverageFilter = 'OPEN' | 'DISMISSED' | 'ALL';

export const HOLDOUT_COVERAGE_FILTERS: readonly HoldoutCoverageFilter[] = [
  'OPEN',
  'DISMISSED',
  'ALL'
];

// The request for a page of the coverage report of a group. Pages count
// from 1.
export const toHoldoutCoverageReportParams = (
  group: Pick<HoldoutGroup, 'id' | 'environmentId'>,
  filter: HoldoutCoverageFilter,
  page: number
): HoldoutGroupCoverageReportFetcherParams => ({
  id: group.id,
  environmentId: group.environmentId,
  pageSize: HOLDOUT_GROUP_COVERAGE_PAGE_SIZE,
  cursor: String(
    (Math.max(1, Math.floor(page) || 1) - 1) * HOLDOUT_GROUP_COVERAGE_PAGE_SIZE
  ),
  ...(filter === 'ALL' ? {} : { dismissed: filter === 'DISMISSED' })
});

// The last page of a report with this many entries. A report without
// entries has one page. The page that is shown can lie beyond it after its
// last entry was added, dismissed or restored.
export const getHoldoutCoverageLastPage = (totalCount: number): number =>
  Math.max(1, Math.ceil((totalCount || 0) / HOLDOUT_GROUP_COVERAGE_PAGE_SIZE));

// Whether the period the report was read for is empty: the group has not
// reached its start, so no flag can have been created in its period.
export const isHoldoutCoveragePeriodEmpty = (
  report: Pick<HoldoutGroupCoverageReport, 'periodStartAt' | 'periodEndAt'>
): boolean => Number(report.periodEndAt) <= Number(report.periodStartAt);

// The values of a group that decide the period of its coverage report: the
// period begins at the start and ends at the scheduled stop, at the time of
// the stop for a group that was stopped before it, and no later than now
// while the group is not stopped. A report that was read for other values
// is out of date.
export const getHoldoutCoveragePeriodKey = (
  group: Pick<HoldoutGroup, 'status' | 'startAt' | 'stopAt' | 'stoppedAt'>
): string =>
  [group.status, group.startAt, group.stopAt, group.stoppedAt].join(':');

// How often the report is read again without a request of the account, in
// milliseconds, or false when it is not.
//
// A report that was read before the start of the group has an empty period.
// The period begins at the start, whether or not the group is started then,
// and nothing on the group changes at that moment, so such a report is read
// again until its period has begun. A group that is stopped does not begin.
export const getHoldoutCoverageRefetchInterval = (
  group: GroupState,
  report?: Pick<HoldoutGroupCoverageReport, 'periodStartAt' | 'periodEndAt'>
): number | false => {
  if (!report || !isHoldoutCoveragePeriodEmpty(report)) return false;
  if (group.archived || group.deleted) return false;
  return ['WAITING', 'RUNNING', 'ANALYSIS'].includes(group.status)
    ? HOLDOUT_GROUP_COVERAGE_REFETCH_INTERVAL_MS
    : false;
};

export interface HoldoutCoverageEntryActions {
  // Add the flag to the group as a target flag.
  add: HoldoutGroupActionAvailability;
  // Dismiss an entry that is not dismissed.
  dismiss: HoldoutGroupActionAvailability;
  // Replace the note of a dismissed entry.
  editNote: HoldoutGroupActionAvailability;
  // Undo the dismissal of a dismissed entry.
  restore: HoldoutGroupActionAvailability;
}

// What the API accepts for an entry of the coverage report of a group, from
// an account with or without the organization admin role.
//
// A flag is added with the request that adds target flags, so adding
// follows the status rule of target flags, and a flag that is a target of
// another waiting or serving group cannot be added at all. A dismissed
// entry can still be added: that deletes its dismissal.
export const getHoldoutCoverageEntryActions = (
  entry: Pick<HoldoutGroupCoverageEntry, 'otherHoldoutGroupId' | 'dismissal'>,
  group: GroupState,
  isOrganizationAdmin: boolean
): HoldoutCoverageEntryActions => {
  const isDismissed = !!entry.dismissal;
  const dismiss = getHoldoutGroupActionAvailability(
    'DISMISS_COVERAGE_ENTRY',
    group,
    isOrganizationAdmin
  );
  return {
    add: entry.otherHoldoutGroupId
      ? 'UNAVAILABLE'
      : getHoldoutGroupActionAvailability(
          'ADD_FEATURES',
          group,
          isOrganizationAdmin
        ),
    dismiss: isDismissed ? 'UNAVAILABLE' : dismiss,
    editNote: isDismissed ? dismiss : 'UNAVAILABLE',
    restore: isDismissed
      ? getHoldoutGroupActionAvailability(
          'RESTORE_COVERAGE_ENTRY',
          group,
          isOrganizationAdmin
        )
      : 'UNAVAILABLE'
  };
};

// Whether the group was stopped without having started, so that it never
// held a user out. No flag reached a held-out user of such a group, whatever
// its report lists.
//
// The group does not say so itself. Such a group carries the failure of its
// start when one was recorded, and its report has an empty period when the
// API leaves the period of such a group empty. A group that started has
// neither: its period lasts from its start to its stop.
//
// A group whose start was never tried carries no failure. While the API
// returns a period for it, it is told apart from a group that started by
// nothing the dashboard reads, and is taken for one that started.
export const isHoldoutCoverageGroupNeverStarted = (
  group: Pick<HoldoutGroup, 'status' | 'lastScheduledTransitionFailure'>,
  report?: Pick<HoldoutGroupCoverageReport, 'periodStartAt' | 'periodEndAt'>
): boolean =>
  getHoldoutScheduledTransitionFailure(group)?.kind === 'START_MISSED' ||
  (group.status === 'STOPPED' &&
    !!report &&
    isHoldoutCoveragePeriodEmpty(report));

// Why the report offers less than adding and dismissing.
// ANALYSIS: the target flags are frozen, an entry can only be dismissed.
// STOPPED: the group has stopped, an entry can only be dismissed.
// NEVER_STARTED: the group was stopped without having started, an entry can
// only be dismissed.
// ARCHIVED: the report can no longer be changed.
export type HoldoutCoverageReportLimit =
  'ANALYSIS' | 'STOPPED' | 'NEVER_STARTED' | 'ARCHIVED';

// Undefined while an entry can be added and dismissed, and for a group that
// never started whose report has an empty period: it has no entry to
// dismiss.
export const getHoldoutCoverageReportLimit = (
  group: GroupState & Pick<HoldoutGroup, 'lastScheduledTransitionFailure'>,
  report?: Pick<HoldoutGroupCoverageReport, 'periodStartAt' | 'periodEndAt'>
): HoldoutCoverageReportLimit | undefined => {
  if (!isHoldoutGroupActionAllowedByStatus('DISMISS_COVERAGE_ENTRY', group)) {
    return 'ARCHIVED';
  }
  if (isHoldoutGroupActionAllowedByStatus('ADD_FEATURES', group)) {
    return undefined;
  }
  if (group.status === 'ANALYSIS') return 'ANALYSIS';
  if (!isHoldoutCoverageGroupNeverStarted(group, report)) return 'STOPPED';
  return report && isHoldoutCoveragePeriodEmpty(report)
    ? undefined
    : 'NEVER_STARTED';
};

// The text of the dialog that dismisses an entry or replaces its note. A
// group that has stopped holds no user out, so its text does not say that
// the flag keeps reaching held-out users.
export const getHoldoutCoverageDismissTextKey = (
  entry: Pick<HoldoutGroupCoverageEntry, 'dismissal'>,
  group: Pick<HoldoutGroup, 'status'>
): string => {
  if (entry.dismissal) return 'holdout:coverage.edit-note-desc';
  return isHoldoutGroupStopped(group)
    ? 'holdout:coverage.dismiss-desc-stopped'
    : 'holdout:coverage.dismiss-desc';
};

// The note of a dismissal as it is sent: the API stores it without the
// whitespace around it.
export const normalizeHoldoutCoverageNote = (note: string): string =>
  note.trim();

// The length of a note as the API counts it: in characters, so a character
// outside the basic plane counts once.
export const countHoldoutCoverageNoteCharacters = (note: string): number =>
  Array.from(normalizeHoldoutCoverageNote(note)).length;

export type HoldoutCoverageNoteError = 'REQUIRED' | 'TOO_LONG';

// Why the API would reject the note of a dismissal, or undefined when it
// accepts it.
export const getHoldoutCoverageNoteError = (
  note: string
): HoldoutCoverageNoteError | undefined => {
  const length = countHoldoutCoverageNoteCharacters(note);
  if (!length) return 'REQUIRED';
  if (length > HOLDOUT_GROUP_COVERAGE_NOTE_MAX_LENGTH) return 'TOO_LONG';
  return undefined;
};

const ENTRY_GONE = /^coverage (report entry|dismissal) not found\b/;

// Whether a dismiss or restore request failed because the flag is no longer
// what the report showed: it is not an entry any more (it became a target,
// was archived, or the period no longer covers it), or it is not dismissed
// any more. The report the page holds is out of date then.
export const isHoldoutCoverageEntryGone = (error: unknown): boolean => {
  const status = (error as { response?: { status?: number } } | undefined)
    ?.response?.status;
  if (status !== 404) return false;
  const { serverMessage } = parseHoldoutError(error);
  return !!serverMessage && ENTRY_GONE.test(serverMessage);
};
