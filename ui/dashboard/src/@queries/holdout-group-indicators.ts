import { allHoldoutGroupsFetcher } from '@api/holdout-group';
import { useQuery } from '@tanstack/react-query';
import { HOLDOUT_GROUPS_ENABLED } from 'configs';
import { HoldoutGroup } from '@types';
import { HOLDOUT_GROUP_ACTIVE_STATUSES } from 'utils/holdout-group';
import { HOLDOUT_GROUPS_QUERY_KEY } from './holdout-groups';

// The groups a page outside the holdout groups reads to say what a holdout
// does to its flags, segments, experiments and goals.
// ACTIVE: the groups that are waiting or serving. They are the ones that
// protect a flag, lock a segment and hold users out.
// ALL: every group, stopped and archived ones included. A goal stays in use
// by the internal experiments of a group after the group has stopped.
export type HoldoutIndicatorScope = 'ACTIVE' | 'ALL';

interface Options {
  environmentId?: string;
  scope: HoldoutIndicatorScope;
  // False keeps the page from asking, e.g. while its dialog is closed.
  enabled?: boolean;
}

// The query of the groups of a scope. Every page that reads a scope shares
// one cache entry, and a change of any group invalidates it, because its key
// starts with the key of the list of the groups. It is disabled, so no
// request is sent, while the console does not show holdout groups.
export const getHoldoutIndicatorGroupsQueryOptions = ({
  environmentId,
  scope,
  enabled = true
}: Options) => ({
  queryKey: [HOLDOUT_GROUPS_QUERY_KEY, 'indicators', scope, environmentId],
  queryFn: (): Promise<HoldoutGroup[]> =>
    allHoldoutGroupsFetcher({
      environmentId: environmentId!,
      statuses: scope === 'ACTIVE' ? [...HOLDOUT_GROUP_ACTIVE_STATUSES] : []
    }),
  enabled: HOLDOUT_GROUPS_ENABLED && !!environmentId && enabled
});

export const useQueryHoldoutIndicatorGroups = (options: Options) =>
  useQuery(getHoldoutIndicatorGroupsQueryOptions(options));

// The groups a page acts on. A read that failed leaves the groups of the
// read before it in the cache, and they may no longer hold. The page then
// gets none: it shows nothing and rules nothing out, and the API decides.
export const getReadHoldoutGroups = ({
  data,
  isError
}: {
  data: HoldoutGroup[] | undefined;
  isError: boolean;
}): HoldoutGroup[] | undefined => (isError ? undefined : data);

// How long a confirmation waits for the groups, however many requests the
// read takes.
export const HOLDOUT_CONFIRMATION_READ_TIMEOUT_MS = 5000;

// The query of a confirmation that has to know the waiting and the serving
// groups as they are when it opens. It shares nothing with the query of the
// pages, and every opening reads once. It does not retry and gives up after
// the timeout, so a confirmation waits a few seconds at most.
export const getHoldoutConfirmationGroupsQueryOptions = ({
  environmentId,
  enabled = true
}: Omit<Options, 'scope'>) => ({
  queryKey: [
    HOLDOUT_GROUPS_QUERY_KEY,
    'indicators',
    'CONFIRMATION',
    environmentId
  ],
  queryFn: (): Promise<HoldoutGroup[]> =>
    allHoldoutGroupsFetcher(
      {
        environmentId: environmentId!,
        statuses: [...HOLDOUT_GROUP_ACTIVE_STATUSES]
      },
      { timeout: HOLDOUT_CONFIRMATION_READ_TIMEOUT_MS }
    ),
  enabled: HOLDOUT_GROUPS_ENABLED && !!environmentId && enabled,
  staleTime: 0,
  gcTime: 0,
  retry: false,
  refetchOnWindowFocus: false,
  refetchOnReconnect: false
});

export const useQueryHoldoutConfirmationGroups = (
  options: Omit<Options, 'scope'>
) => useQuery(getHoldoutConfirmationGroupsQueryOptions(options));
