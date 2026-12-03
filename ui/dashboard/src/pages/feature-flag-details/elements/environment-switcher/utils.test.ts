import { FeatureEnvironment } from '@api/features';
import { ENVIRONMENT_WITH_EMPTY_ID } from 'constants/app';
import { describe, expect, it } from 'vitest';
import { Environment } from '@types';
import {
  getFlagPathInEnvironment,
  getSwitchableEnvironments,
  isSameEnvironment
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
