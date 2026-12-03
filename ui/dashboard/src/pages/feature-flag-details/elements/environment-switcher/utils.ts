import { FeatureEnvironment } from '@api/features';
import { PAGE_PATH_FEATURES } from 'constants/routing';
import { Environment } from '@types';
import { checkEnvironmentEmptyId } from 'utils/function';

// An environment the account can open that contains the flag, with the state
// of the flag in it.
export interface SwitchableEnvironment {
  environment: Environment;
  enabled: boolean;
  archived: boolean;
}

// Joins the environments where the flag exists with the environments of the
// account in the same project.
//
// The result follows the order of `accountEnvironments`, which is the order of
// the environment list in the sidebar. An environment the account does not
// list is left out: the dashboard resolves the current environment from the
// account, so it could not open one it does not know.
export const getSwitchableEnvironments = (
  featureEnvironments: FeatureEnvironment[],
  accountEnvironments: Environment[]
): SwitchableEnvironment[] => {
  const states = new Map(
    featureEnvironments.map(item => [
      environmentKey(item.projectId, item.environmentId),
      item
    ])
  );
  const switchable: SwitchableEnvironment[] = [];
  for (const environment of accountEnvironments) {
    const state = states.get(
      environmentKey(environment.projectId, environment.id)
    );
    if (!state) continue;
    switchable.push({
      environment,
      enabled: state.enabled,
      archived: state.archived
    });
  }
  return switchable;
};

// Makes sure the list contains the current environment, with the state of the
// flag the page is showing.
//
// The page holds a fresher state of the flag than the list, which can be up to
// five minutes old, and it knows the current environment before the list has
// loaded or when it failed to load. When the list does not have the current
// environment, it comes first.
export const withCurrentEnvironment = (
  environments: SwitchableEnvironment[],
  current: SwitchableEnvironment
): SwitchableEnvironment[] => {
  const isCurrent = (item: SwitchableEnvironment) =>
    isSameEnvironment(item.environment, current.environment);
  if (!environments.some(isCurrent)) return [current, ...environments];
  return environments.map(item => (isCurrent(item) ? current : item));
};

// Why the flag cannot be opened in another environment, as the key of the
// sentence shown to the user.
export type NoOtherEnvironmentReason = 'no-other-environment' | 'not-available';

// Picks the reason shown when the current environment is the only one the
// flag can be opened in.
//
// "The flag has not been created in another environment" is said only when it
// is known: the account sees every environment of the project, and the list
// holds no environment besides the current one. Otherwise the flag may be in
// an environment the account cannot open, so the reason only says that it is
// not available, which is true either way and says nothing about access.
export const getNoOtherEnvironmentReason = ({
  seesEveryEnvironment,
  featureEnvironments,
  current
}: {
  // System admins and the organization's admins and owners see every
  // environment. Members only see the environments they hold a role in.
  seesEveryEnvironment: boolean;
  featureEnvironments: FeatureEnvironment[];
  current: Environment;
}): NoOtherEnvironmentReason => {
  if (!seesEveryEnvironment) return 'not-available';
  const currentKey = environmentKey(current.projectId, current.id);
  // The list can hold an environment that the account does not list yet, for
  // example one created after the account was loaded.
  const isElsewhere = featureEnvironments.some(
    item => environmentKey(item.projectId, item.environmentId) !== currentKey
  );
  return isElsewhere ? 'not-available' : 'no-other-environment';
};

// The most environments shown as tabs before the rest goes under "More".
export const MAX_ENVIRONMENT_TABS = 5;

// Splits the environments between the ones shown as tabs and the ones listed
// under "More", keeping their order.
//
// Up to `maxTabs` environments are all tabs. Above that, "More" takes the
// place of a tab, so `maxTabs - 1` environments stay as tabs and "More" never
// holds a single environment. The current environment is always a tab: when
// it is not among the first ones, it takes the place of the last of them.
export const splitEnvironmentTabs = (
  environments: SwitchableEnvironment[],
  current: Environment,
  maxTabs: number = MAX_ENVIRONMENT_TABS
): { tabs: SwitchableEnvironment[]; more: SwitchableEnvironment[] } => {
  if (environments.length <= maxTabs) return { tabs: environments, more: [] };
  const tabCount = Math.max(maxTabs - 1, 1);
  const isCurrent = (item: SwitchableEnvironment) =>
    isSameEnvironment(item.environment, current);
  const currentIndex = environments.findIndex(isCurrent);
  if (currentIndex < tabCount) {
    return {
      tabs: environments.slice(0, tabCount),
      more: environments.slice(tabCount)
    };
  }
  return {
    tabs: [...environments.slice(0, tabCount - 1), environments[currentIndex]],
    more: environments.filter(
      (item, index) => index >= tabCount - 1 && !isCurrent(item)
    )
  };
};

// The legacy environment has an empty ID, which the dashboard may hold as a
// placeholder, so both forms have to map to the same key.
const environmentKey = (projectId: string, environmentId: string) =>
  `${projectId}/${checkEnvironmentEmptyId(environmentId ?? '')}`;

export const isSameEnvironment = (a: Environment, b: Environment) =>
  environmentKey(a.projectId, a.id) === environmentKey(b.projectId, b.id);

// Builds the path of the flag details page in another environment.
//
// `subPath` is what follows the flag ID in the current path, for example
// `history/abc`. Only the tab is kept: what comes after it can point to
// something that exists only in the current environment.
export const getFlagPathInEnvironment = ({
  urlCode,
  flagId,
  subPath
}: {
  urlCode: string;
  flagId: string;
  subPath?: string;
}) => {
  const tab = (subPath ?? '').split('/').find(segment => segment !== '');
  const flagPath = `/${urlCode}${PAGE_PATH_FEATURES}/${flagId}`;
  return tab ? `${flagPath}/${tab}` : flagPath;
};
