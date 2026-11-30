import {
  getReadHoldoutGroups,
  HoldoutIndicatorScope,
  useQueryHoldoutConfirmationGroups,
  useQueryHoldoutIndicatorGroups
} from '@queries/holdout-group-indicators';
import { getCurrentEnvironment, useAuth } from 'auth';

interface Options {
  // False keeps the page from asking, e.g. while its dialog is closed.
  enabled?: boolean;
}

// The holdout groups of the current environment a page reads to say what a
// holdout does to what it shows. `groups` is undefined until they are read,
// after a read that failed, and while the console does not show holdout
// groups.
export const useHoldoutIndicatorGroups = (
  scope: HoldoutIndicatorScope,
  { enabled }: Options = {}
) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  const { data, isError } = useQueryHoldoutIndicatorGroups({
    environmentId: currentEnvironment?.id,
    scope,
    enabled
  });

  return { groups: getReadHoldoutGroups({ data, isError }) };
};

// The waiting and the serving groups as they are when a confirmation opens.
// The confirmation reads them itself, once per opening, because it decides
// something. `isChecking` is true until that read has ended; `hasFailed`
// says that it ended without the groups.
export const useHoldoutConfirmationGroups = ({ enabled }: Options = {}) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  const { data, isFetching, isError } = useQueryHoldoutConfirmationGroups({
    environmentId: currentEnvironment?.id,
    enabled
  });

  return {
    groups: getReadHoldoutGroups({ data, isError }),
    isChecking: isFetching,
    hasFailed: isError
  };
};
