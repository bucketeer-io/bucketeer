import { HoldoutGroup, HoldoutGroupStatus } from '@types';
import {
  holdoutGroupsFetcher,
  HoldoutGroupsFetcherOptions
} from './holdout-groups-fetcher';

// The largest page the API returns.
export const HOLDOUT_GROUPS_MAX_PAGE_SIZE = 100;

export interface AllHoldoutGroupsFetcherParams {
  environmentId: string;
  // Empty means every status.
  statuses?: HoldoutGroupStatus[];
  // Omitted means archived and not archived groups together.
  archived?: boolean;
}

// Every group of the environment that matches, each with its current target
// flags. It asks for one page after another until it has them all: one
// request for up to 100 groups, the usual case. The options apply to each
// request.
export const allHoldoutGroupsFetcher = async (
  params: AllHoldoutGroupsFetcherParams,
  options?: HoldoutGroupsFetcherOptions
): Promise<HoldoutGroup[]> => {
  const groups: HoldoutGroup[] = [];
  for (;;) {
    const page = await holdoutGroupsFetcher(
      {
        ...params,
        pageSize: HOLDOUT_GROUPS_MAX_PAGE_SIZE,
        // The cursor of the API is the number of groups to skip.
        cursor: String(groups.length)
      },
      options
    );
    const received = page?.holdoutGroups || [];
    groups.push(...received);
    if (!received.length || groups.length >= Number(page.totalCount)) {
      return groups;
    }
  }
};
