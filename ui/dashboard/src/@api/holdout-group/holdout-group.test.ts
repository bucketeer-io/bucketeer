import { resolveInvalidationKeys } from '@api/cache-invalidation-map';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  holdoutGroupAnalysisStarter,
  holdoutGroupArchiver,
  holdoutGroupCreator,
  holdoutGroupDeleter,
  holdoutGroupFeaturesAdder,
  holdoutGroupFeaturesRemover,
  holdoutGroupFetcher,
  holdoutGroupsFetcher,
  holdoutGroupStarter,
  holdoutGroupStopper,
  holdoutGroupUpdater
} from './index';

const client = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  patch: vi.fn(),
  delete: vi.fn()
}));

vi.mock('@api/axios-client', () => ({ default: client }));

const ID = { id: 'group-1', environmentId: 'env-1' };

beforeEach(() => {
  for (const method of Object.values(client)) {
    method.mockReset();
    method.mockResolvedValue({ data: { holdoutGroup: { id: 'group-1' } } });
  }
});

describe('holdout group requests', () => {
  it('lists with repeated statuses and without the empty filters', async () => {
    await holdoutGroupsFetcher({
      environmentId: 'env-1',
      pageSize: 50,
      cursor: '0',
      orderBy: 'NAME',
      orderDirection: 'ASC',
      statuses: ['RUNNING', 'ANALYSIS'],
      archived: false,
      searchKeyword: ''
    });
    expect(client.get).toHaveBeenCalledWith(
      '/v1/holdout_groups?archived=false&cursor=0&environmentId=env-1&orderBy=NAME&orderDirection=ASC&pageSize=50&statuses=RUNNING&statuses=ANALYSIS'
    );
  });

  it('gets one group', async () => {
    await holdoutGroupFetcher(ID);
    expect(client.get).toHaveBeenCalledWith('/v1/holdout_group', {
      params: ID
    });
  });

  it('creates a group', async () => {
    const params = {
      environmentId: 'env-1',
      name: 'Q1 program',
      assignmentType: 'HASH' as const,
      percentage: 5,
      startAt: '1800000000',
      stopAt: '1807776000'
    };
    await holdoutGroupCreator(params);
    expect(client.post).toHaveBeenCalledWith('/v1/holdout_group', params);
  });

  it('updates a group', async () => {
    const params = { ...ID, goalIds: { values: ['goal-1'] } };
    await holdoutGroupUpdater(params);
    expect(client.patch).toHaveBeenCalledWith('/v1/holdout_group', params);
  });

  it('starts, starts the analysis of and stops a group', async () => {
    await holdoutGroupStarter(ID);
    await holdoutGroupAnalysisStarter(ID);
    await holdoutGroupStopper(ID);
    expect(client.post.mock.calls).toEqual([
      ['/v1/holdout_group/start', ID],
      ['/v1/holdout_group/start_analysis', ID],
      ['/v1/holdout_group/stop', ID]
    ]);
  });

  it('archives a group', async () => {
    await holdoutGroupArchiver(ID);
    expect(client.post).toHaveBeenCalledWith('/v1/holdout_group/archive', ID);
  });

  it('deletes a group', async () => {
    await holdoutGroupDeleter(ID);
    expect(client.delete).toHaveBeenCalledWith(
      '/v1/holdout_group?environmentId=env-1&id=group-1'
    );
  });

  it('adds and removes target flags', async () => {
    const add = {
      ...ID,
      features: [{ featureId: 'flag-1', holdoutVariationId: 'var-off' }]
    };
    const remove = { ...ID, featureIds: ['flag-1'] };
    await holdoutGroupFeaturesAdder(add);
    await holdoutGroupFeaturesRemover(remove);
    expect(client.post.mock.calls).toEqual([
      ['/v1/holdout_group/features', add],
      ['/v1/holdout_group/remove_features', remove]
    ]);
  });
});

describe('holdout group cache invalidation', () => {
  const MUTATIONS = [
    '/v1/holdout_group',
    '/v1/holdout_group?environmentId=env-1&id=group-1',
    '/v1/holdout_group/start',
    '/v1/holdout_group/start_analysis',
    '/v1/holdout_group/stop',
    '/v1/holdout_group/archive',
    '/v1/holdout_group/features',
    '/v1/holdout_group/remove_features'
  ];

  it('invalidates the list and the details after every mutation', () => {
    for (const url of MUTATIONS) {
      expect(resolveInvalidationKeys(url)).toEqual(
        expect.arrayContaining(['holdout-groups', 'holdout-group-details'])
      );
    }
  });

  it('invalidates what a group changes outside itself', () => {
    for (const url of MUTATIONS) {
      expect(resolveInvalidationKeys(url)).toEqual(
        expect.arrayContaining([
          'experiments',
          'experiment-details',
          'experiment-result-details',
          'goals',
          'goal-details',
          'features',
          'feature-details',
          'user-segments',
          'segment-details',
          'histories',
          'audit-logs'
        ])
      );
    }
  });

  it('does not match the list endpoint', () => {
    expect(resolveInvalidationKeys('/v1/holdout_groups?cursor=0')).toEqual([]);
  });
});
