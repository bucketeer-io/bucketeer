import { HOLDOUT_GROUPS_ENABLED } from 'configs';
import { PAGE_PATH_HOLDOUTS, PAGE_PATH_HOLDOUTS_NEW } from 'constants/routing';

export interface HoldoutGroupRoutePaths {
  // The list, the create form and the pages of a group.
  all: string;
  // The create form on its own, for an account whose other create URLs are
  // denied.
  create: string;
}

// The paths of the routes of the holdout groups in an environment, or null
// while the console does not show holdout groups. Without these routes a
// holdout URL is not a page of the console.
export const getHoldoutGroupRoutePaths = (): HoldoutGroupRoutePaths | null =>
  HOLDOUT_GROUPS_ENABLED
    ? { all: `${PAGE_PATH_HOLDOUTS}/*`, create: PAGE_PATH_HOLDOUTS_NEW }
    : null;

// The URL the sidebar entry of the holdout groups leads to, or null while the
// console does not show holdout groups.
export const getHoldoutGroupNavigationPath = (
  environmentUrlCode: string
): string | null =>
  HOLDOUT_GROUPS_ENABLED ? `/${environmentUrlCode}${PAGE_PATH_HOLDOUTS}` : null;

// The URL of the page of a holdout group, or null while the console does not
// show holdout groups.
export const getHoldoutGroupDetailsPath = (
  environmentUrlCode: string,
  holdoutGroupId: string
): string | null =>
  HOLDOUT_GROUPS_ENABLED
    ? `/${environmentUrlCode}${PAGE_PATH_HOLDOUTS}/${holdoutGroupId}/overview`
    : null;
