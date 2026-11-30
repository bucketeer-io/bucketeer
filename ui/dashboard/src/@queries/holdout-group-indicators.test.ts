import { resolveInvalidationKeys } from '@api/cache-invalidation-map';
import { QueryClient, QueryObserver } from '@tanstack/react-query';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  getHoldoutConfirmationGroupsQueryOptions,
  getHoldoutIndicatorGroupsQueryOptions,
  getReadHoldoutGroups,
  HOLDOUT_CONFIRMATION_READ_TIMEOUT_MS,
  HoldoutIndicatorScope
} from './holdout-group-indicators';

const config = vi.hoisted(() => ({ holdoutGroupsEnabled: false }));
const client = vi.hoisted(() => ({ get: vi.fn() }));

vi.mock('configs', () => ({
  get HOLDOUT_GROUPS_ENABLED() {
    return config.holdoutGroupsEnabled;
  }
}));
vi.mock('@api/axios-client', () => ({ default: client }));

const groupsOf = (count: number, from = 0) =>
  Array.from({ length: count }, (_, index) => ({
    id: `group-${from + index}`
  }));

// Reads the groups the way a page does: it subscribes to the query and waits
// for what the query settles on.
const read = async (
  scope: HoldoutIndicatorScope,
  environmentId: string | undefined = 'env-1',
  enabled?: boolean
) => {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } }
  });
  const observer = new QueryObserver(
    queryClient,
    getHoldoutIndicatorGroupsQueryOptions({ environmentId, scope, enabled })
  );
  const unsubscribe = observer.subscribe(() => {});
  await vi.waitFor(() =>
    expect(observer.getCurrentResult().isFetching).toBe(false)
  );
  const result = observer.getCurrentResult();
  unsubscribe();
  queryClient.clear();
  return result;
};

beforeEach(() => {
  client.get.mockReset();
  client.get.mockResolvedValue({
    data: { holdoutGroups: [], cursor: '0', totalCount: '0' }
  });
});

describe('the groups the indicators read', () => {
  describe('while the console does not show holdout groups', () => {
    beforeEach(() => {
      config.holdoutGroupsEnabled = false;
    });

    it('sends no request', async () => {
      for (const scope of ['ACTIVE', 'ALL'] as const) {
        const result = await read(scope);
        expect(result.data).toBeUndefined();
        expect(result.isLoading).toBe(false);
      }
      expect(client.get).not.toHaveBeenCalled();
    });
  });

  describe('once the console shows holdout groups', () => {
    beforeEach(() => {
      config.holdoutGroupsEnabled = true;
    });

    it('costs an environment without groups one request', async () => {
      const result = await read('ACTIVE');
      expect(result.data).toEqual([]);
      expect(client.get).toHaveBeenCalledTimes(1);
    });

    it('asks for the waiting and the serving groups', async () => {
      await read('ACTIVE');
      expect(client.get).toHaveBeenCalledWith(
        '/v1/holdout_groups?cursor=0&environmentId=env-1&pageSize=100&statuses=WAITING&statuses=RUNNING&statuses=ANALYSIS'
      );
    });

    it('asks for every group, stopped and archived ones included', async () => {
      await read('ALL');
      expect(client.get).toHaveBeenCalledWith(
        '/v1/holdout_groups?cursor=0&environmentId=env-1&pageSize=100'
      );
    });

    it('reads one page after another until it has every group', async () => {
      client.get
        .mockResolvedValueOnce({
          data: {
            holdoutGroups: groupsOf(100),
            cursor: '100',
            totalCount: '130'
          }
        })
        .mockResolvedValueOnce({
          data: {
            holdoutGroups: groupsOf(30, 100),
            cursor: '130',
            totalCount: '130'
          }
        });
      const result = await read('ALL');
      expect(result.data).toHaveLength(130);
      expect(client.get).toHaveBeenCalledTimes(2);
      expect(client.get).toHaveBeenLastCalledWith(
        '/v1/holdout_groups?cursor=100&environmentId=env-1&pageSize=100'
      );
    });

    it('stops at an empty page whatever the total says', async () => {
      client.get.mockResolvedValue({
        data: { holdoutGroups: [], cursor: '0', totalCount: '5' }
      });
      const result = await read('ALL');
      expect(result.data).toEqual([]);
      expect(client.get).toHaveBeenCalledTimes(1);
    });

    it('sends no request without an environment', async () => {
      await read('ACTIVE', '');
      expect(client.get).not.toHaveBeenCalled();
    });

    it('sends no request while the page does not ask', async () => {
      await read('ACTIVE', 'env-1', false);
      expect(client.get).not.toHaveBeenCalled();
    });

    it('keeps the scopes and the environments apart in the cache', () => {
      const keys = [
        getHoldoutIndicatorGroupsQueryOptions({
          environmentId: 'env-1',
          scope: 'ACTIVE'
        }),
        getHoldoutIndicatorGroupsQueryOptions({
          environmentId: 'env-1',
          scope: 'ALL'
        }),
        getHoldoutIndicatorGroupsQueryOptions({
          environmentId: 'env-2',
          scope: 'ACTIVE'
        })
      ].map(options => JSON.stringify(options.queryKey));
      expect(new Set(keys).size).toBe(3);
    });
  });

  it('are read again after any change of a group', () => {
    const [first] = getHoldoutIndicatorGroupsQueryOptions({
      environmentId: 'env-1',
      scope: 'ACTIVE'
    }).queryKey;
    for (const [method, url] of [
      ['POST', '/v1/holdout_group'],
      ['PATCH', '/v1/holdout_group'],
      ['DELETE', '/v1/holdout_group?id=group-1&environmentId=env-1'],
      ['POST', '/v1/holdout_group/start'],
      ['POST', '/v1/holdout_group/start_analysis'],
      ['POST', '/v1/holdout_group/stop'],
      ['POST', '/v1/holdout_group/archive'],
      ['POST', '/v1/holdout_group/features'],
      ['POST', '/v1/holdout_group/remove_features']
    ] as const) {
      expect(resolveInvalidationKeys(url, method)).toContain(first);
    }
  });
});

describe('the groups a page acts on', () => {
  beforeEach(() => {
    config.holdoutGroupsEnabled = true;
  });

  it('are none after a read that failed, whatever an earlier read found', async () => {
    client.get.mockResolvedValueOnce({
      data: { holdoutGroups: groupsOf(1), cursor: '1', totalCount: '1' }
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } }
    });
    const observer = new QueryObserver(
      queryClient,
      getHoldoutIndicatorGroupsQueryOptions({
        environmentId: 'env-1',
        scope: 'ACTIVE'
      })
    );
    const unsubscribe = observer.subscribe(() => {});
    await vi.waitFor(() =>
      expect(observer.getCurrentResult().isSuccess).toBe(true)
    );
    expect(getReadHoldoutGroups(observer.getCurrentResult())).toHaveLength(1);

    client.get.mockRejectedValue(new Error('unavailable'));
    await observer.refetch();
    const failed = observer.getCurrentResult();
    // The cache still holds the group of the first read.
    expect(failed.data).toHaveLength(1);
    expect(failed.isError).toBe(true);
    expect(getReadHoldoutGroups(failed)).toBeUndefined();

    unsubscribe();
    queryClient.clear();
  });
});

describe('the groups a confirmation reads', () => {
  // Opens and closes a confirmation: it subscribes to the query, waits for
  // the read to end, and unsubscribes.
  const open = async (queryClient: QueryClient) => {
    const observer = new QueryObserver(
      queryClient,
      getHoldoutConfirmationGroupsQueryOptions({ environmentId: 'env-1' })
    );
    const unsubscribe = observer.subscribe(() => {});
    await vi.waitFor(() =>
      expect(observer.getCurrentResult().isFetching).toBe(false)
    );
    const result = observer.getCurrentResult();
    unsubscribe();
    return result;
  };

  beforeEach(() => {
    config.holdoutGroupsEnabled = true;
  });

  it('are the waiting and the serving groups, asked for with a time limit', async () => {
    await open(new QueryClient());
    expect(client.get.mock.calls).toEqual([
      [
        '/v1/holdout_groups?cursor=0&environmentId=env-1&pageSize=100&statuses=WAITING&statuses=RUNNING&statuses=ANALYSIS',
        { timeout: HOLDOUT_CONFIRMATION_READ_TIMEOUT_MS }
      ]
    ]);
  });

  it('are read at every opening, however recent the last read is', async () => {
    const queryClient = new QueryClient();
    await open(queryClient);
    await open(queryClient);
    expect(client.get).toHaveBeenCalledTimes(2);
  });

  it('are not shared with the pages', async () => {
    const queryClient = new QueryClient();
    const pages = new QueryObserver(
      queryClient,
      getHoldoutIndicatorGroupsQueryOptions({
        environmentId: 'env-1',
        scope: 'ACTIVE'
      })
    );
    const unsubscribe = pages.subscribe(() => {});
    await vi.waitFor(() =>
      expect(pages.getCurrentResult().isSuccess).toBe(true)
    );
    await open(queryClient);
    // One request of the page and one of the confirmation.
    expect(client.get).toHaveBeenCalledTimes(2);
    unsubscribe();
    queryClient.clear();
  });

  it('are asked for once and left out when the read fails', async () => {
    client.get.mockRejectedValue(new Error('unavailable'));
    const result = await open(new QueryClient());
    // The defaults of the query client retry; the confirmation does not.
    expect(client.get).toHaveBeenCalledTimes(1);
    expect(result.isError).toBe(true);
    expect(getReadHoldoutGroups(result)).toBeUndefined();
  });

  it('do not survive a failed read of a later opening', async () => {
    const queryClient = new QueryClient();
    client.get.mockResolvedValueOnce({
      data: { holdoutGroups: groupsOf(1), cursor: '1', totalCount: '1' }
    });
    expect((await open(queryClient)).data).toHaveLength(1);

    client.get.mockRejectedValue(new Error('unavailable'));
    const result = await open(queryClient);
    expect(result.isError).toBe(true);
    expect(getReadHoldoutGroups(result)).toBeUndefined();
  });

  it('are not asked for while the console does not show holdout groups', async () => {
    config.holdoutGroupsEnabled = false;
    const result = await open(new QueryClient());
    expect(result.isFetching).toBe(false);
    expect(client.get).not.toHaveBeenCalled();
  });

  it('are not asked for while the confirmation does not need them', async () => {
    const queryClient = new QueryClient();
    const observer = new QueryObserver(
      queryClient,
      getHoldoutConfirmationGroupsQueryOptions({
        environmentId: 'env-1',
        enabled: false
      })
    );
    const unsubscribe = observer.subscribe(() => {});
    expect(observer.getCurrentResult().isFetching).toBe(false);
    unsubscribe();
    expect(client.get).not.toHaveBeenCalled();
  });

  it('are read again after any change of a group', () => {
    const [first] = getHoldoutConfirmationGroupsQueryOptions({
      environmentId: 'env-1'
    }).queryKey;
    expect(resolveInvalidationKeys('/v1/holdout_group/stop', 'POST')).toContain(
      first
    );
  });
});
