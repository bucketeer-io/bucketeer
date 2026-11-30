import {
  HoldoutIndicatorScope,
  useQueryHoldoutIndicatorGroups
} from '@queries/holdout-group-indicators';
import { getCurrentEnvironment, useAuth } from 'auth';

interface Options {
  // False keeps the page from asking, e.g. while its dialog is closed.
  enabled?: boolean;
  // Asks again whenever the page or the dialog opens, however recent the
  // cached groups are. For a confirmation, which has to be current.
  refetchOnOpen?: boolean;
}

// The holdout groups of the current environment a page reads to say what a
// holdout does to what it shows. `groups` is undefined until they are read,
// and stays so while the console does not show holdout groups. `isLoading`
// is true only while the first request is on its way.
export const useHoldoutIndicatorGroups = (
  scope: HoldoutIndicatorScope,
  { enabled, refetchOnOpen }: Options = {}
) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  const { data, isLoading, isFetching } = useQueryHoldoutIndicatorGroups({
    environmentId: currentEnvironment?.id,
    scope,
    enabled,
    refetchOnMount: refetchOnOpen ? 'always' : undefined
  });

  return {
    groups: data,
    isLoading,
    // True while a confirmation that asks again has not got its answer.
    isRefreshing: !!refetchOnOpen && isFetching
  };
};
