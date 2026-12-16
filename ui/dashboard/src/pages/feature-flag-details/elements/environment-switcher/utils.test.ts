import { FeatureEnvironment } from '@api/features';
import { ENVIRONMENT_WITH_EMPTY_ID } from 'constants/app';
import { describe, expect, it } from 'vitest';
import { Environment } from '@types';
import {
  getFlagPathInEnvironment,
  getNoOtherEnvironmentReason,
  getSwitchableEnvironments,
  isSameEnvironment,
  MAX_ENVIRONMENT_TABS,
  splitEnvironmentTabs,
  SwitchableEnvironment,
  withCurrentEnvironment
} from './utils';

const environment = (
  id: string,
  overrides: Partial<Environment> = {}
): Environment => ({
  archived: false,
  createdAt: '0',
  description: '',
  id,
  name: id,
  organizationId: 'org-1',
  projectId: 'project-1',
  requireComment: false,
  featureFlagCount: 0,
  updatedAt: '0',
  urlCode: id,
  autoArchiveEnabled: false,
  autoArchiveUnusedDays: 0,
  autoArchiveCheckCodeRefs: false,
  ...overrides
});

const featureEnvironment = (
  environmentId: string,
  overrides: Partial<FeatureEnvironment> = {}
): FeatureEnvironment => ({
  environmentId,
  environmentName: environmentId,
  environmentUrlCode: environmentId,
  projectId: 'project-1',
  enabled: false,
  archived: false,
  ...overrides
});

describe('getSwitchableEnvironments', () => {
  it('follows the order of the account environments, not of the response', () => {
    const result = getSwitchableEnvironments(
      [
        featureEnvironment('dev'),
        featureEnvironment('prod'),
        featureEnvironment('staging')
      ],
      [environment('prod'), environment('staging'), environment('dev')]
    );
    expect(result.map(item => item.environment.id)).toEqual([
      'prod',
      'staging',
      'dev'
    ]);
  });

  it('carries the state of the flag in each environment', () => {
    const result = getSwitchableEnvironments(
      [
        featureEnvironment('dev', { enabled: true }),
        featureEnvironment('prod', { archived: true })
      ],
      [environment('dev'), environment('prod')]
    );
    expect(result).toEqual([
      { environment: environment('dev'), enabled: true, archived: false },
      { environment: environment('prod'), enabled: false, archived: true }
    ]);
  });

  it('leaves out an account environment where the flag does not exist', () => {
    const result = getSwitchableEnvironments(
      [featureEnvironment('dev')],
      [environment('dev'), environment('prod')]
    );
    expect(result.map(item => item.environment.id)).toEqual(['dev']);
  });

  it('leaves out an environment the account does not list', () => {
    const result = getSwitchableEnvironments(
      [featureEnvironment('dev'), featureEnvironment('prod')],
      [environment('dev')]
    );
    expect(result.map(item => item.environment.id)).toEqual(['dev']);
  });

  it('does not match an environment with the same ID in another project', () => {
    const result = getSwitchableEnvironments(
      [featureEnvironment('dev', { projectId: 'project-2' })],
      [environment('dev')]
    );
    expect(result).toEqual([]);
  });

  it('matches the environment with the empty ID in both of its forms', () => {
    const states = [featureEnvironment('', { enabled: true })];
    for (const id of ['', ENVIRONMENT_WITH_EMPTY_ID]) {
      const result = getSwitchableEnvironments(states, [
        environment(id, { urlCode: 'legacy' })
      ]);
      expect(result).toHaveLength(1);
      expect(result[0].enabled).toBe(true);
    }
  });

  it('returns nothing when there is no environment', () => {
    expect(getSwitchableEnvironments([], [environment('dev')])).toEqual([]);
    expect(getSwitchableEnvironments([featureEnvironment('dev')], [])).toEqual(
      []
    );
  });
});

describe('getNoOtherEnvironmentReason', () => {
  const current = environment('dev');

  it('says the flag was not created elsewhere when the account sees every environment', () => {
    for (const featureEnvironments of [[], [featureEnvironment('dev')]]) {
      expect(
        getNoOtherEnvironmentReason({
          seesEveryEnvironment: true,
          featureEnvironments,
          current
        })
      ).toBe('no-other-environment');
    }
  });

  it('only says the flag is not available when the account may not see every environment', () => {
    expect(
      getNoOtherEnvironmentReason({
        seesEveryEnvironment: false,
        featureEnvironments: [featureEnvironment('dev')],
        current
      })
    ).toBe('not-available');
  });

  it('only says the flag is not available when it is in an environment the account does not list', () => {
    expect(
      getNoOtherEnvironmentReason({
        seesEveryEnvironment: true,
        featureEnvironments: [
          featureEnvironment('dev'),
          featureEnvironment('prod')
        ],
        current
      })
    ).toBe('not-available');
  });

  it('matches the current environment by both forms of the empty ID', () => {
    for (const id of ['', ENVIRONMENT_WITH_EMPTY_ID]) {
      expect(
        getNoOtherEnvironmentReason({
          seesEveryEnvironment: true,
          featureEnvironments: [featureEnvironment('')],
          current: environment(id)
        })
      ).toBe('no-other-environment');
    }
  });

  it('does not take the same ID in another project for the current environment', () => {
    expect(
      getNoOtherEnvironmentReason({
        seesEveryEnvironment: true,
        featureEnvironments: [
          featureEnvironment('dev', { projectId: 'project-2' })
        ],
        current
      })
    ).toBe('not-available');
  });
});

describe('isSameEnvironment', () => {
  it('compares the environment and the project', () => {
    expect(isSameEnvironment(environment('dev'), environment('dev'))).toBe(
      true
    );
    expect(isSameEnvironment(environment('dev'), environment('prod'))).toBe(
      false
    );
    expect(
      isSameEnvironment(
        environment('dev'),
        environment('dev', { projectId: 'project-2' })
      )
    ).toBe(false);
  });

  it('treats both forms of the empty ID as the same environment', () => {
    expect(
      isSameEnvironment(environment(''), environment(ENVIRONMENT_WITH_EMPTY_ID))
    ).toBe(true);
  });
});

const switchable = (
  id: string,
  overrides: Partial<SwitchableEnvironment> = {}
): SwitchableEnvironment => ({
  environment: environment(id),
  enabled: false,
  archived: false,
  ...overrides
});

const ids = (items: SwitchableEnvironment[]) =>
  items.map(item => item.environment.id);

describe('withCurrentEnvironment', () => {
  it('replaces the state of the current environment and keeps the order', () => {
    const result = withCurrentEnvironment(
      [switchable('prod'), switchable('staging'), switchable('dev')],
      switchable('staging', { enabled: true })
    );
    expect(ids(result)).toEqual(['prod', 'staging', 'dev']);
    expect(result.map(item => item.enabled)).toEqual([false, true, false]);
  });

  it('puts the current environment first when the list does not have it', () => {
    expect(
      ids(withCurrentEnvironment([switchable('prod')], switchable('dev')))
    ).toEqual(['dev', 'prod']);
    expect(ids(withCurrentEnvironment([], switchable('dev')))).toEqual(['dev']);
  });

  it('matches the current environment by both forms of the empty ID', () => {
    const result = withCurrentEnvironment([switchable(''), switchable('dev')], {
      environment: environment(ENVIRONMENT_WITH_EMPTY_ID),
      enabled: true,
      archived: false
    });
    expect(result).toHaveLength(2);
    expect(result[0].enabled).toBe(true);
  });
});

describe('splitEnvironmentTabs', () => {
  const list = (count: number) =>
    Array.from({ length: count }, (_, index) => switchable(`env-${index + 1}`));

  it('shows every environment as a tab up to the limit', () => {
    for (const count of [1, 3, 5]) {
      const { tabs, more } = splitEnvironmentTabs(
        list(count),
        environment('env-1'),
        5
      );
      expect(tabs).toHaveLength(count);
      expect(more).toEqual([]);
    }
  });

  it('gives "More" the place of a tab above the limit', () => {
    const { tabs, more } = splitEnvironmentTabs(
      list(6),
      environment('env-2'),
      5
    );
    expect(ids(tabs)).toEqual(['env-1', 'env-2', 'env-3', 'env-4']);
    expect(ids(more)).toEqual(['env-5', 'env-6']);
  });

  it('keeps the current environment as the last tab when it is further down', () => {
    const { tabs, more } = splitEnvironmentTabs(
      list(8),
      environment('env-7'),
      5
    );
    expect(ids(tabs)).toEqual(['env-1', 'env-2', 'env-3', 'env-7']);
    expect(ids(more)).toEqual(['env-4', 'env-5', 'env-6', 'env-8']);
  });

  it('does not move the current environment when it is the last of the tabs', () => {
    const { tabs, more } = splitEnvironmentTabs(
      list(6),
      environment('env-4'),
      5
    );
    expect(ids(tabs)).toEqual(['env-1', 'env-2', 'env-3', 'env-4']);
    expect(ids(more)).toEqual(['env-5', 'env-6']);
  });

  it('never loses or repeats an environment', () => {
    for (let count = 1; count <= 12; count++) {
      for (let current = 1; current <= count; current++) {
        const { tabs, more } = splitEnvironmentTabs(
          list(count),
          environment(`env-${current}`)
        );
        expect([...ids(tabs), ...ids(more)].sort()).toEqual(
          ids(list(count)).sort()
        );
        expect(ids(tabs)).toContain(`env-${current}`);
        expect(tabs.length).toBeLessThanOrEqual(MAX_ENVIRONMENT_TABS);
        expect(more.length === 1).toBe(false);
      }
    }
  });

  it('falls back to the first environments when the current one is not listed', () => {
    const { tabs, more } = splitEnvironmentTabs(
      list(6),
      environment('other'),
      5
    );
    expect(ids(tabs)).toEqual(['env-1', 'env-2', 'env-3', 'env-4']);
    expect(ids(more)).toEqual(['env-5', 'env-6']);
  });
});

describe('getFlagPathInEnvironment', () => {
  const base = { urlCode: 'prod', flagId: 'flag-1' };

  it('keeps the tab', () => {
    expect(getFlagPathInEnvironment({ ...base, subPath: 'targeting' })).toBe(
      '/prod/features/flag-1/targeting'
    );
    expect(getFlagPathInEnvironment({ ...base, subPath: 'settings' })).toBe(
      '/prod/features/flag-1/settings'
    );
  });

  it('drops what follows the tab', () => {
    expect(
      getFlagPathInEnvironment({ ...base, subPath: 'history/audit-log-1' })
    ).toBe('/prod/features/flag-1/history');
    expect(
      getFlagPathInEnvironment({ ...base, subPath: 'autoops/rollout/abc/' })
    ).toBe('/prod/features/flag-1/autoops');
  });

  it('ignores empty segments', () => {
    expect(getFlagPathInEnvironment({ ...base, subPath: '/triggers/' })).toBe(
      '/prod/features/flag-1/triggers'
    );
  });

  it('points to the flag when there is no tab', () => {
    for (const subPath of [undefined, '', '/']) {
      expect(getFlagPathInEnvironment({ ...base, subPath })).toBe(
        '/prod/features/flag-1'
      );
    }
  });
});
