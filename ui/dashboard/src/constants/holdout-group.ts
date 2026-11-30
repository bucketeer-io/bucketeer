import { HoldoutGroupStatus } from '@types';

// Limits the API enforces. They are repeated here to validate a form before
// it is submitted and to state the limit in the page.
export const HOLDOUT_GROUP_NAME_MAX_LENGTH = 511;
export const HOLDOUT_GROUP_PERCENTAGE_MAX = 50;
// The API rounds the percentage to this many decimal places.
export const HOLDOUT_GROUP_PERCENTAGE_DECIMALS = 3;
export const HOLDOUT_GROUP_PERCENTAGE_MIN = 0.001;
export const HOLDOUT_GROUP_SEGMENT_MAX_USERS = 100_000;
// Counted in characters, not in bytes.
export const HOLDOUT_GROUP_COVERAGE_NOTE_MAX_LENGTH = 1000;

// What the create form starts with.
export const HOLDOUT_GROUP_DEFAULT_PERCENTAGE = 5;
export const HOLDOUT_GROUP_DEFAULT_PERIOD_MONTHS = 3;

export const HOLDOUT_GROUP_STATUSES: readonly HoldoutGroupStatus[] = [
  'WAITING',
  'RUNNING',
  'ANALYSIS',
  'STOPPED',
  'FORCE_STOPPED'
];

// Rows of the target flag table per page. The name and the variations of a
// target flag are read with one request per flag, so the page size bounds the
// number of requests.
export const HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE = 20;

// Entries of the coverage report per page. The API returns at most 100.
export const HOLDOUT_GROUP_COVERAGE_PAGE_SIZE = 50;

// How often the coverage report of a group whose period has not begun is
// read again, in milliseconds.
export const HOLDOUT_GROUP_COVERAGE_REFETCH_INTERVAL_MS = 60 * 1000;
