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
