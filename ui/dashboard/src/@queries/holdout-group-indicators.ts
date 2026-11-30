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

export const useQueryHoldoutIndicatorGroups = ({
  refetchOnMount,
  ...options
}: Options & {
  // 'always' asks again whenever the page or the dialog opens, however
  // recent the cached groups are.
  refetchOnMount?: 'always';
}) =>
  useQuery({
    ...getHoldoutIndicatorGroupsQueryOptions(options),
    ...(refetchOnMount ? { refetchOnMount } : {})
  });
