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

export interface AllHoldoutGroupsFetcherOptions {
  // Milliseconds after which the whole read fails, however many requests it
  // takes. Omitted means no limit.
  timeout?: number;
}

// The time a request of a read may still take: what is left of the limit of
// the whole read, or undefined for a read without a limit. A read that has
// used its limit up fails before it sends another request.
export const getRemainingReadTime = (
  deadline: number | undefined,
  now: number
): number | undefined => {
  if (deadline === undefined) return undefined;
  const remaining = deadline - now;
  if (remaining <= 0) {
    throw new Error('Reading the holdout groups took too long');
  }
  return remaining;
};

// Every group of the environment that matches, each with its current target
// flags. It asks for one page after another until it has them all: one
// request for up to 100 groups, the usual case.
export const allHoldoutGroupsFetcher = async (
  params: AllHoldoutGroupsFetcherParams,
  options: AllHoldoutGroupsFetcherOptions = {}
): Promise<HoldoutGroup[]> => {
  const deadline = options.timeout ? Date.now() + options.timeout : undefined;
  const groups: HoldoutGroup[] = [];
  for (;;) {
    const remaining = getRemainingReadTime(deadline, Date.now());
    const requestOptions: HoldoutGroupsFetcherOptions | undefined =
      remaining === undefined ? undefined : { timeout: remaining };
    const page = await holdoutGroupsFetcher(
      {
        ...params,
        pageSize: HOLDOUT_GROUPS_MAX_PAGE_SIZE,
        // The cursor of the API is the number of groups to skip.
        cursor: String(groups.length)
      },
      requestOptions
    );
    const received = page?.holdoutGroups || [];
    groups.push(...received);
    if (!received.length || groups.length >= Number(page.totalCount)) {
      return groups;
    }
  }
};
