import { describe, expect, it, vi } from 'vitest';
import { APIKey } from '@types';
import {
  APIKeyDisableTarget,
  changeMemberAccount,
  disableAPIKeys,
  fetchAllMaintainerAPIKeys,
  getAPIKeyPageUrl,
  getAPIKeysToDisable,
  isAPIKeyDisabled,
  MemberAPIKeyAction,
  reconcileDisabledIds,
  resolveAPIKeyEnvironmentId,
  UnresolvedEnvironmentError
} from './utils';

const makeKey = (id: string, overrides: Partial<APIKey> = {}): APIKey => ({
  id,
  apiKey: '',
  apiKeyPrefix: '',
  name: `key-${id}`,
  role: 'SDK_CLIENT',
  disabled: false,
  description: '',
  environmentName: 'production',
  maintainer: 'member@example.com',
  createdAt: '0',
  updatedAt: '0',
  lastUsedAt: '0',
  ...overrides
});

const environments = [
  { id: 'env-prod', name: 'production' },
  { id: 'env-dev', name: 'development' },
  { id: 'env-a', name: 'shared' },
  { id: 'env-b', name: 'shared' }
];

describe('resolveAPIKeyEnvironmentId', () => {
  it.each([
    {
      desc: 'resolves a unique name',
      name: 'production',
      expected: 'env-prod'
    },
    {
      desc: 'returns undefined for an unknown name',
      name: 'missing',
      expected: undefined
    },
    {
      desc: 'returns undefined for an ambiguous name',
      name: 'shared',
      expected: undefined
    }
  ])('$desc', ({ name, expected }) => {
    expect(
      resolveAPIKeyEnvironmentId({ environmentName: name }, environments)
    ).toBe(expected);
  });
});

describe('getAPIKeysToDisable', () => {
  const keys = [
    makeKey('1'),
    makeKey('2', { environmentName: 'development' }),
    makeKey('3', { disabled: true }),
    makeKey('4'),
    makeKey('5', { environmentName: 'missing' })
  ];

  it.each([
    {
      desc: 'disables every enabled key by default',
      actions: {},
      alreadyDisabled: new Set<string>(),
      expected: [
        { id: '1', environmentId: 'env-prod' },
        { id: '2', environmentId: 'env-dev' },
        { id: '4', environmentId: 'env-prod' },
        { id: '5', environmentId: undefined }
      ]
    },
    {
      desc: 'skips keys the admin keeps',
      actions: { '1': 'KEEP', '5': 'KEEP' } as const,
      alreadyDisabled: new Set<string>(),
      expected: [
        { id: '2', environmentId: 'env-dev' },
        { id: '4', environmentId: 'env-prod' }
      ]
    },
    {
      desc: 'skips keys disabled by an earlier attempt',
      actions: {},
      alreadyDisabled: new Set(['1', '2']),
      expected: [
        { id: '4', environmentId: 'env-prod' },
        { id: '5', environmentId: undefined }
      ]
    }
  ])('$desc', ({ actions, alreadyDisabled, expected }) => {
    const targets = getAPIKeysToDisable(
      keys,
      actions as Record<string, MemberAPIKeyAction>,
      environments,
      alreadyDisabled
    );
    expect(
      targets.map(({ apiKey, environmentId }) => ({
        id: apiKey.id,
        environmentId
      }))
    ).toEqual(expected);
  });
});

describe('reconcileDisabledIds', () => {
  const ids: ReadonlySet<string> = new Set(['1', '2']);

  it.each([
    {
      desc: 'keeps the ids while the list was fetched before they were recorded',
      recordedAt: 200,
      keysUpdatedAt: 100,
      expected: ['1', '2']
    },
    {
      desc: 'keeps the ids while the list was not fetched again',
      recordedAt: 200,
      keysUpdatedAt: 200,
      expected: ['1', '2']
    },
    {
      desc: 'drops the ids once the list was fetched again',
      recordedAt: 200,
      keysUpdatedAt: 300,
      expected: []
    }
  ])('$desc', ({ recordedAt, keysUpdatedAt, expected }) => {
    expect([...reconcileDisabledIds(ids, recordedAt, keysUpdatedAt)]).toEqual(
      expected
    );
  });
});

describe('disableAPIKeys', () => {
  it('disables keys one after the other and reports failures', async () => {
    const calls: string[] = [];
    const updater = vi.fn(async ({ id }: { id: string }) => {
      calls.push(id);
      if (id === '2') throw new Error('boom');
      return {};
    });
    const targets: APIKeyDisableTarget[] = [
      { apiKey: makeKey('1'), environmentId: 'env-prod' },
      { apiKey: makeKey('2'), environmentId: 'env-prod' },
      { apiKey: makeKey('3'), environmentId: undefined },
      { apiKey: makeKey('4'), environmentId: 'env-dev' }
    ];

    const report = await disableAPIKeys(targets, updater);

    expect(calls).toEqual(['1', '2', '4']);
    expect(updater).toHaveBeenCalledWith({
      id: '4',
      environmentId: 'env-dev',
      disabled: true
    });
    expect(report.disabled.map(item => item.id)).toEqual(['1', '4']);
    expect(report.failed.map(item => item.apiKey.id)).toEqual(['2', '3']);
    expect(report.failed[1].error).toBeInstanceOf(UnresolvedEnvironmentError);
  });
});

describe('changeMemberAccount', () => {
  const targets: APIKeyDisableTarget[] = [
    { apiKey: makeKey('1'), environmentId: 'env-prod' },
    { apiKey: makeKey('2'), environmentId: 'env-prod' }
  ];

  it.each([
    {
      desc: 'changes the account after every key is disabled',
      failingId: undefined,
      targets,
      accountChanged: true
    },
    {
      desc: 'changes the account when there is no key to disable',
      failingId: undefined,
      targets: [],
      accountChanged: true
    },
    {
      desc: 'leaves the account unchanged when a key fails',
      failingId: '2',
      targets,
      accountChanged: false
    }
  ])('$desc', async ({ failingId, targets, accountChanged }) => {
    const onAccountChange = vi.fn(async () => ({}));
    const updater = vi.fn(async ({ id }: { id: string }) => {
      if (id === failingId) throw new Error('boom');
      return {};
    });

    const result = await changeMemberAccount({
      targets,
      updater,
      onAccountChange
    });

    expect(result.accountChanged).toBe(accountChanged);
    expect(onAccountChange).toHaveBeenCalledTimes(accountChanged ? 1 : 0);
    expect(updater).toHaveBeenCalledTimes(targets.length);
  });

  it('only retries keys that are still enabled', async () => {
    const keys = [makeKey('1'), makeKey('2')];
    const first = await changeMemberAccount({
      targets: getAPIKeysToDisable(keys, {}, environments),
      updater: async ({ id }) => {
        if (id === '2') throw new Error('boom');
        return {};
      },
      onAccountChange: async () => ({})
    });
    expect(first.accountChanged).toBe(false);

    const updater = vi.fn(async () => ({}));
    const retry = await changeMemberAccount({
      targets: getAPIKeysToDisable(
        keys,
        {},
        environments,
        new Set(first.report.disabled.map(item => item.id))
      ),
      updater,
      onAccountChange: async () => ({})
    });

    expect(updater).toHaveBeenCalledTimes(1);
    expect(updater).toHaveBeenCalledWith({
      id: '2',
      environmentId: 'env-prod',
      disabled: true
    });
    expect(retry.accountChanged).toBe(true);
  });
});

describe('fetchAllMaintainerAPIKeys', () => {
  it('reads every key in one request without a page limit', async () => {
    const fetcher = vi.fn(async () => ({
      apiKeys: [makeKey('1'), makeKey('2'), makeKey('3')],
      cursor: '3',
      totalCount: '3'
    }));

    const keys = await fetchAllMaintainerAPIKeys(fetcher, {
      organizationId: 'org',
      maintainerEmail: 'member@example.com'
    });

    expect(keys.map(item => item.id)).toEqual(['1', '2', '3']);
    expect(fetcher).toHaveBeenCalledTimes(1);
    expect(fetcher).toHaveBeenCalledWith({
      cursor: '0',
      pageSize: 0,
      organizationId: 'org',
      maintainerEmail: 'member@example.com'
    });
  });

  it('returns an empty list when the member has no keys', async () => {
    const fetcher = vi.fn(async () => ({
      apiKeys: [],
      cursor: '0',
      totalCount: '0'
    }));

    const keys = await fetchAllMaintainerAPIKeys(fetcher, {
      organizationId: 'org',
      maintainerEmail: 'member@example.com'
    });

    expect(keys).toEqual([]);
    expect(fetcher).toHaveBeenCalledTimes(1);
  });
});

describe('isAPIKeyDisabled', () => {
  it.each([
    {
      name: 'disabled on the server',
      apiKey: makeKey('1', { disabled: true }),
      disabledIds: new Set<string>(),
      expected: true
    },
    {
      name: 'disabled by an earlier attempt',
      apiKey: makeKey('1'),
      disabledIds: new Set(['1']),
      expected: true
    },
    {
      name: 'enabled',
      apiKey: makeKey('1'),
      disabledIds: new Set(['2']),
      expected: false
    }
  ])('$name', ({ apiKey, disabledIds, expected }) => {
    expect(isAPIKeyDisabled(apiKey, disabledIds)).toBe(expected);
  });
});

describe('getAPIKeyPageUrl', () => {
  const envsWithUrlCode = [
    { id: 'env-prod', name: 'production', urlCode: 'prod' },
    { id: 'env-dev', name: 'development', urlCode: 'dev' },
    { id: 'env-a', name: 'shared', urlCode: 'shared-a' },
    { id: 'env-b', name: 'shared', urlCode: 'shared-b' },
    { id: 'env/x y', name: 'special', urlCode: 'code/x y' },
    { id: 'env-none', name: 'no-code', urlCode: '' }
  ];

  it.each([
    {
      name: 'resolved environment',
      apiKey: makeKey('key-1', { environmentName: 'development' }),
      expected: '/dev/api-keys/key-1?environmentId=env-dev'
    },
    {
      name: 'unknown environment',
      apiKey: makeKey('key-1', { environmentName: 'missing' }),
      expected: undefined
    },
    {
      name: 'duplicate environment names',
      apiKey: makeKey('key-1', { environmentName: 'shared' }),
      expected: undefined
    },
    {
      name: 'environment without url code',
      apiKey: makeKey('key-1', { environmentName: 'no-code' }),
      expected: undefined
    },
    {
      name: 'encodes url code, id and environment id',
      apiKey: makeKey('a/b c', { environmentName: 'special' }),
      expected: '/code%2Fx%20y/api-keys/a%2Fb%20c?environmentId=env%2Fx%20y'
    }
  ])('$name', ({ apiKey, expected }) => {
    expect(getAPIKeyPageUrl(apiKey, envsWithUrlCode)).toBe(expected);
  });

  it('returns undefined when environments are not loaded', () => {
    expect(getAPIKeyPageUrl(makeKey('key-1'), [])).toBeUndefined();
  });
});
