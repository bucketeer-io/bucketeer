import { describe, expect, it, vi } from 'vitest';
import { ConsoleAccount } from '@types';
import {
  can,
  canInOrganization,
  getEnvironments,
  requiredAccess
} from './permissions';

vi.mock('storage/environment', () => ({
  getCurrentEnvIdStorage: () => 'env-2'
}));
vi.mock('storage/project-environment', () => ({
  getCurrentProjectEnvironmentStorage: () => null
}));

const role = (id: string, permissions: string[]) => ({
  environment: { id, projectId: 'project-' + id },
  project: { id: 'project-' + id },
  role: 'Environment_EDITOR',
  permissions
});

const account = {
  environmentRoles: [
    role('env-1', ['feature:read']),
    role('env-2', ['feature:read', 'feature:write'])
  ],
  organizationPermissions: ['account:read', 'audit_log:read']
} as unknown as ConsoleAccount;

describe('can', () => {
  it('reads the current environment', () => {
    expect(can(account, 'feature:write')).toBe(true);
    expect(can(account, 'segment:write')).toBe(false);
  });

  it('also accepts an organization permission', () => {
    expect(can(account, 'account:read')).toBe(true);
    expect(can(account, 'account:manage')).toBe(false);
  });
});

describe('canInOrganization', () => {
  it('ignores the environment permissions', () => {
    expect(canInOrganization(account, 'audit_log:read')).toBe(true);
    expect(canInOrganization(account, 'feature:write')).toBe(false);
  });
});

describe('requiredAccess', () => {
  it('names owner for the organization, admin for manage and editor otherwise', () => {
    expect(requiredAccess('organization:manage')).toBe('owner');
    expect(requiredAccess('account:manage')).toBe('admin');
    expect(requiredAccess('feature:write')).toBe('editor');
  });
});

describe('getEnvironments', () => {
  it('filters by permission', () => {
    const { environments, environmentIDs, projects } = getEnvironments(
      account,
      'feature:write'
    );
    expect(environmentIDs).toEqual(['env-2']);
    expect(environments.map(e => e.id)).toEqual(['env-2']);
    expect(projects.map(p => p.id)).toEqual(['project-env-2']);
  });

  it('lists every environment without a permission', () => {
    expect(getEnvironments(account).environmentIDs).toEqual(['env-1', 'env-2']);
  });
});
