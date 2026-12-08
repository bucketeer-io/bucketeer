import { PAGE_PATH_HOLDOUTS, PAGE_PATH_HOLDOUTS_NEW } from 'constants/routing';

export interface HoldoutGroupRoutePaths {
  // The list, the create form and the pages of a group.
  all: string;
  // The create form on its own, for an account whose other create URLs are
  // denied.
  create: string;
}

// The paths of the routes of the holdout groups in an environment. The
// console always registers them.
export const getHoldoutGroupRoutePaths = (): HoldoutGroupRoutePaths => ({
  all: `${PAGE_PATH_HOLDOUTS}/*`,
  create: PAGE_PATH_HOLDOUTS_NEW
});

// The URL the sidebar entry of the holdout groups leads to.
export const getHoldoutGroupNavigationPath = (
  environmentUrlCode: string
): string => `/${environmentUrlCode}${PAGE_PATH_HOLDOUTS}`;

// The URL of the page of a holdout group.
export const getHoldoutGroupDetailsPath = (
  environmentUrlCode: string,
  holdoutGroupId: string
): string =>
  `/${environmentUrlCode}${PAGE_PATH_HOLDOUTS}/${holdoutGroupId}/overview`;
