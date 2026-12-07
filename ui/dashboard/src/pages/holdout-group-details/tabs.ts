import { ComponentType } from 'react';
import { HoldoutGroup } from '@types';
import CoverageReport from './coverage-report';
import Overview from './overview';
import Results from './results';

export interface HoldoutGroupTabProps {
  holdoutGroup: HoldoutGroup;
  // Whether the account may change holdout groups.
  isOrganizationAdmin: boolean;
}

export interface HoldoutGroupDetailsTab {
  // The last segment of the URL of the tab.
  value: string;
  // The translation key of the label of the tab.
  labelKey: string;
  Component: ComponentType<HoldoutGroupTabProps>;
}

// The tabs of the page of a holdout group, in the order they are shown. A tab
// is added by adding an entry: the route, the tab list and the content are
// derived from this list.
export const HOLDOUT_GROUP_DETAILS_TABS: HoldoutGroupDetailsTab[] = [
  {
    value: 'overview',
    labelKey: 'holdout:tabs.overview',
    Component: Overview
  },
  {
    value: 'results',
    labelKey: 'holdout:tabs.results',
    Component: Results
  },
  {
    value: 'coverage-report',
    labelKey: 'holdout:tabs.coverage-report',
    Component: CoverageReport
  }
];

export const HOLDOUT_GROUP_DEFAULT_TAB = HOLDOUT_GROUP_DETAILS_TABS[0].value;
