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
  // takes and whatever else holds it up. Omitted means no limit.
  timeout?: number;
}

const READ_TOOK_TOO_LONG = 'Reading the holdout groups took too long';

// The time a request of a read may still take: what is left of the limit of
// the whole read, or undefined for a read without a limit. A read that has
// used its limit up fails before it sends another request.
export const getRemainingReadTime = (
  deadline: number | undefined,
  now: number
): number | undefined => {
  if (deadline === undefined) return undefined;
  const remaining = deadline - now;
  if (remaining <= 0) throw new Error(READ_TOOK_TOO_LONG);
  return remaining;
};

// The promise, failed once the time is up when it has not settled by then.
// The limit of a request ends the request only. This one also ends a wait
// that is not a request of the read, such as the client renewing the access
// token before it sends a request again.
export const failAfter = <T>(promise: Promise<T>, time: number): Promise<T> =>
  new Promise<T>((resolve, reject) => {
    const timer = setTimeout(() => reject(new Error(READ_TOOK_TOO_LONG)), time);
    promise.then(resolve, reject).finally(() => clearTimeout(timer));
  });

// Every group of the environment that matches, each with its current target
// flags. It asks for one page after another until it has them all: one
// request for up to 100 groups, the usual case.
export const allHoldoutGroupsFetcher = (
  params: AllHoldoutGroupsFetcherParams,
  options: AllHoldoutGroupsFetcherOptions = {}
): Promise<HoldoutGroup[]> => {
  if (!options.timeout) return readAllHoldoutGroups(params, undefined);
  return failAfter(
    readAllHoldoutGroups(params, Date.now() + options.timeout),
    options.timeout
  );
};

const readAllHoldoutGroups = async (
  params: AllHoldoutGroupsFetcherParams,
  deadline: number | undefined
): Promise<HoldoutGroup[]> => {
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
