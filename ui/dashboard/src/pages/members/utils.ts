import { APIKeysFetcherParams, APIKeyUpdaterPayload } from '@api/api-key';
import { PAGE_PATH_APIKEYS } from 'constants/routing';
import { APIKey, APIKeyCollection, APIKeyRole, Environment } from '@types';

// MemberAPIKeyAction is what the admin chose for a key the member maintains,
// before the member is disabled or deleted.
export type MemberAPIKeyAction = 'KEEP' | 'DISABLE';

export const DEFAULT_MEMBER_API_KEY_ACTION: MemberAPIKeyAction = 'DISABLE';

export type APIKeyDisableTarget = {
  apiKey: APIKey;
  // Empty when the environment of the key could not be resolved from its name.
  environmentId?: string;
};

export type APIKeyDisableFailure = {
  apiKey: APIKey;
  error: unknown;
};

export type APIKeyDisableReport = {
  disabled: APIKey[];
  failed: APIKeyDisableFailure[];
};

export type MemberAccountChangeResult = {
  report: APIKeyDisableReport;
  accountChanged: boolean;
};

export class UnresolvedEnvironmentError extends Error {
  constructor(environmentName: string) {
    super(`environment "${environmentName}" could not be resolved`);
    this.name = 'UnresolvedEnvironmentError';
  }
}

// fetchAllMaintainerAPIKeys lists every API key the member maintains in the
// organization in one request. A page size of 0 asks the server for every
// key, so no key can be skipped across page boundaries.
export const fetchAllMaintainerAPIKeys = async (
  fetcher: (params: APIKeysFetcherParams) => Promise<APIKeyCollection>,
  {
    organizationId,
    maintainerEmail
  }: { organizationId: string; maintainerEmail: string }
): Promise<APIKey[]> => {
  const response = await fetcher({
    cursor: '0',
    pageSize: 0,
    organizationId,
    maintainerEmail
  });
  return response.apiKeys ?? [];
};

// resolveAPIKeyEnvironmentId returns the id of the environment the key belongs
// to. Keys carry only the environment name, so the id is found by name; it is
// left empty when no environment, or more than one, has that name.
export const resolveAPIKeyEnvironmentId = (
  apiKey: Pick<APIKey, 'environmentName'>,
  environments: Pick<Environment, 'id' | 'name'>[]
): string | undefined => {
  const matches = environments.filter(
    item => item.name === apiKey.environmentName
  );
  return matches.length === 1 ? matches[0].id : undefined;
};

// isAPIKeyDisabled reports whether the key is off, either on the server or
// because an earlier attempt disabled it and the key list does not reflect it
// yet.
export const isAPIKeyDisabled = (
  apiKey: Pick<APIKey, 'id' | 'disabled'>,
  disabledIds: ReadonlySet<string>
): boolean => apiKey.disabled || disabledIds.has(apiKey.id);

// getAPIKeyPageUrl returns the URL of the key on the API Keys page, in the
// environment the key belongs to. It is undefined when that environment cannot
// be resolved from the key's environment name.
export const getAPIKeyPageUrl = (
  apiKey: Pick<APIKey, 'id' | 'environmentName'>,
  environments: Pick<Environment, 'id' | 'name' | 'urlCode'>[]
): string | undefined => {
  const environmentId = resolveAPIKeyEnvironmentId(apiKey, environments);
  const environment = environments.find(item => item.id === environmentId);
  if (!environmentId || !environment?.urlCode) {
    return undefined;
  }
  return `/${encodeURIComponent(environment.urlCode)}${PAGE_PATH_APIKEYS}/${encodeURIComponent(apiKey.id)}?environmentId=${encodeURIComponent(environmentId)}`;
};

// getAPIKeysToDisable returns the enabled keys the admin chose to disable.
// Keys already disabled, including those disabled by an earlier attempt, are
// skipped so a retry only touches keys that are still enabled.
export const getAPIKeysToDisable = (
  apiKeys: APIKey[],
  actions: Record<string, MemberAPIKeyAction>,
  environments: Pick<Environment, 'id' | 'name'>[],
  alreadyDisabledIds: ReadonlySet<string> = new Set()
): APIKeyDisableTarget[] =>
  apiKeys
    .filter(
      apiKey =>
        !apiKey.disabled &&
        !alreadyDisabledIds.has(apiKey.id) &&
        (actions[apiKey.id] ?? DEFAULT_MEMBER_API_KEY_ACTION) === 'DISABLE'
    )
    .map(apiKey => ({
      apiKey,
      environmentId: resolveAPIKeyEnvironmentId(apiKey, environments)
    }));

// reconcileDisabledIds returns the ids of keys disabled by an earlier attempt
// that the key list does not reflect yet. Once the list has been fetched again
// after those keys were recorded, the server state wins, so a key re-enabled
// in the meantime is shown and handled as enabled again.
export const reconcileDisabledIds = (
  disabledIds: ReadonlySet<string>,
  recordedAt: number,
  keysUpdatedAt: number
): ReadonlySet<string> =>
  keysUpdatedAt > recordedAt ? new Set() : disabledIds;

// disableAPIKeys disables the keys one after the other, so a large number of
// keys does not send many requests at once, and reports which succeeded and
// which failed.
export const disableAPIKeys = async (
  targets: APIKeyDisableTarget[],
  updater: (payload: APIKeyUpdaterPayload) => Promise<unknown>
): Promise<APIKeyDisableReport> => {
  const report: APIKeyDisableReport = { disabled: [], failed: [] };
  for (const { apiKey, environmentId } of targets) {
    if (!environmentId) {
      report.failed.push({
        apiKey,
        error: new UnresolvedEnvironmentError(apiKey.environmentName)
      });
      continue;
    }
    try {
      await updater({ id: apiKey.id, environmentId, disabled: true });
      report.disabled.push(apiKey);
    } catch (error) {
      report.failed.push({ apiKey, error });
    }
  }
  return report;
};

// changeMemberAccount disables the chosen keys first and changes the account
// (disable or delete) only when every key was disabled. When a key fails, the
// account is left unchanged so the admin can retry.
export const changeMemberAccount = async ({
  targets,
  updater,
  onAccountChange
}: {
  targets: APIKeyDisableTarget[];
  updater: (payload: APIKeyUpdaterPayload) => Promise<unknown>;
  onAccountChange: () => Promise<unknown>;
}): Promise<MemberAccountChangeResult> => {
  const report = await disableAPIKeys(targets, updater);
  if (report.failed.length > 0) {
    return { report, accountChanged: false };
  }
  await onAccountChange();
  return { report, accountChanged: true };
};

// getAPIKeyRoleLabelKey returns the translation key of the role, as the API
// keys page shows it.
export const getAPIKeyRoleLabelKey = (role: APIKeyRole): string => {
  switch (role) {
    case 'SDK_CLIENT':
      return 'table:api-keys.client-sdk';
    case 'SDK_SERVER':
      return 'table:api-keys.server-sdk';
    case 'PUBLIC_API_READ_ONLY':
      return 'table:api-keys.public-read-only';
    case 'PUBLIC_API_WRITE':
      return 'table:api-keys.public-read-write';
    case 'PUBLIC_API_ADMIN':
      return 'table:api-keys.public-admin';
    case 'UNKNOWN':
    default:
      return 'form:unknown';
  }
};
