import { resolveInvalidationKeys } from '@api/cache-invalidation-map';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  holdoutGroupAnalysisStarter,
  holdoutGroupArchiver,
  holdoutGroupCoverageEntryDismisser,
  holdoutGroupCoverageEntryRestorer,
  holdoutGroupCoverageReportFetcher,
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

  it('reads a page of the coverage report', async () => {
    await holdoutGroupCoverageReportFetcher({
      ...ID,
      pageSize: 50,
      cursor: '50'
    });
    expect(client.get).toHaveBeenCalledWith(
      '/v1/holdout_group/coverage_report?cursor=50&environmentId=env-1&id=group-1&pageSize=50'
    );
  });

  it('asks the coverage report for the open or for the dismissed entries', async () => {
    await holdoutGroupCoverageReportFetcher({ ...ID, dismissed: false });
    await holdoutGroupCoverageReportFetcher({ ...ID, dismissed: true });
    expect(client.get.mock.calls).toEqual([
      [
        '/v1/holdout_group/coverage_report?dismissed=false&environmentId=env-1&id=group-1'
      ],
      [
        '/v1/holdout_group/coverage_report?dismissed=true&environmentId=env-1&id=group-1'
      ]
    ]);
  });

  it('dismisses and restores an entry of the coverage report', async () => {
    const dismiss = { ...ID, featureId: 'flag-1', note: 'internal tool' };
    const restore = { ...ID, featureId: 'flag-1' };
    await holdoutGroupCoverageEntryDismisser(dismiss);
    await holdoutGroupCoverageEntryRestorer(restore);
    expect(client.post.mock.calls).toEqual([
      ['/v1/holdout_group/coverage_report/dismiss', dismiss],
      ['/v1/holdout_group/coverage_report/restore', restore]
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

  it('invalidates the coverage report after every mutation of the group', () => {
    for (const url of MUTATIONS) {
      expect(resolveInvalidationKeys(url)).toContain(
        'holdout-group-coverage-report'
      );
    }
  });

  it('invalidates the coverage report after a flag write', () => {
    for (const url of [
      '/v1/feature',
      '/v1/feature/clone',
      '/v1/feature/bulk_clone'
    ]) {
      expect(resolveInvalidationKeys(url)).toContain(
        'holdout-group-coverage-report'
      );
    }
  });

  // Both write the flag: a scheduled change can rename, enable, disable or
  // archive it, and the first step of a rollout enables it.
  it('invalidates the coverage report after a scheduled flag change or a rollout step is executed', () => {
    for (const url of [
      '/v1/scheduled_flag_change/execute',
      '/v1/progressive_rollout/execute'
    ]) {
      const keys = resolveInvalidationKeys(url);
      expect(keys).toContain('holdout-group-coverage-report');
      // The flag caches are still invalidated with it.
      expect(keys).toEqual(expect.arrayContaining(['features', 'audit-logs']));
    }
  });

  it('leaves the coverage report alone when a schedule or a rollout is created, changed or deleted', () => {
    for (const url of [
      '/v1/scheduled_flag_change',
      '/v1/scheduled_flag_change?environmentId=env-1&id=change-1',
      '/v1/progressive_rollout',
      '/v1/progressive_rollout/stop',
      '/v1/progressive_rollout?environmentId=env-1&id=rollout-1'
    ]) {
      expect(resolveInvalidationKeys(url)).not.toContain(
        'holdout-group-coverage-report'
      );
    }
  });
});

describe('coverage report cache invalidation', () => {
  const MUTATIONS = [
    '/v1/holdout_group/coverage_report/dismiss',
    '/v1/holdout_group/coverage_report/restore'
  ];

  it('invalidates the report and the audit log after a dismissal and a restore', () => {
    for (const url of MUTATIONS) {
      expect(resolveInvalidationKeys(url).sort()).toEqual([
        'audit-logs',
        'histories',
        'holdout-group-coverage-report'
      ]);
    }
  });

  // A dismissal is a note. It changes neither the group nor what is
  // measured, for a group with goals and for one without.
  it('leaves the group, the experiments and the goals alone', () => {
    for (const url of MUTATIONS) {
      const keys = resolveInvalidationKeys(url);
      [
        'holdout-groups',
        'holdout-group-details',
        'experiments',
        'experiment-details',
        'experiment-result-details',
        'goals',
        'goal-details',
        'features',
        'feature-details'
      ].forEach(key => expect(keys).not.toContain(key));
    }
  });

  it('does not match the read of the report', () => {
    expect(
      resolveInvalidationKeys(
        '/v1/holdout_group/coverage_report?environmentId=env-1&id=group-1'
      )
    ).toEqual([]);
  });
});
