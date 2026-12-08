import { resolveInvalidationKeys } from '@api/cache-invalidation-map';
import { hashKey, QueryClient } from '@tanstack/react-query';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ConsoleAccount, EnvironmentRole } from '@types';
import {
  getFeatureEnvironmentsQueryOptions,
  getFeatureEnvironmentsScope
} from './feature-environments';

const client = vi.hoisted(() => ({ get: vi.fn() }));

vi.mock('@api/axios-client', () => ({ default: client }));

const role = (
  environmentId: string,
  roleType: EnvironmentRole['role'],
  projectId = 'project-1'
) =>
  ({
    environment: { id: environmentId, projectId },
    project: { id: projectId },
    role: roleType
  }) as EnvironmentRole;

const account = (overrides: Partial<ConsoleAccount> = {}) =>
  ({
    email: 'alice@example.com',
    isSystemAdmin: false,
    organization: { id: 'org-1' },
    organizationRole: 'Organization_MEMBER',
    environmentRoles: [
      role('env-1', 'Environment_EDITOR'),
      role('env-2', 'Environment_VIEWER')
    ],
    ...overrides
  }) as ConsoleAccount;

const params = { id: 'flag-1', environmentId: 'env-1' };

const optionsOf = (consoleAccount: ConsoleAccount, projectId = 'project-1') =>
  getFeatureEnvironmentsQueryOptions(
    getFeatureEnvironmentsScope(consoleAccount, projectId),
    params
  );

const keyOf = (consoleAccount: ConsoleAccount, projectId = 'project-1') =>
  hashKey(optionsOf(consoleAccount, projectId).queryKey);

describe('getFeatureEnvironmentsScope', () => {
  it('describes the caller and the roles in the project', () => {
    expect(getFeatureEnvironmentsScope(account(), 'project-1')).toEqual({
      organizationId: 'org-1',
      email: 'alice@example.com',
      isSystemAdmin: false,
      organizationRole: 'Organization_MEMBER',
      environmentRoles: ['env-1:Environment_EDITOR', 'env-2:Environment_VIEWER']
    });
  });

  it('leaves out the roles in other projects', () => {
    const scope = getFeatureEnvironmentsScope(
      account({
        environmentRoles: [
          role('env-1', 'Environment_EDITOR'),
          role('env-9', 'Environment_EDITOR', 'project-2')
        ]
      }),
      'project-1'
    );
    expect(scope.environmentRoles).toEqual(['env-1:Environment_EDITOR']);
  });
});

describe('the query key of the environments of a flag', () => {
  it('is the same for the same account, whatever the order of its roles', () => {
    const reordered = account({
      environmentRoles: [
        role('env-2', 'Environment_VIEWER'),
        role('env-1', 'Environment_EDITOR')
      ]
    });
    expect(keyOf(reordered)).toBe(keyOf(account()));
  });

  it('differs for another account with the same roles', () => {
    expect(keyOf(account({ email: 'bob@example.com' }))).not.toBe(
      keyOf(account())
    );
  });

  it('differs when a role in the project changes', () => {
    const unassigned = account({
      environmentRoles: [
        role('env-1', 'Environment_EDITOR'),
        role('env-2', 'Environment_UNASSIGNED')
      ]
    });
    expect(keyOf(unassigned)).not.toBe(keyOf(account()));
  });

  it('differs when the organization role changes', () => {
    expect(keyOf(account({ organizationRole: 'Organization_ADMIN' }))).not.toBe(
      keyOf(account())
    );
  });

  it('differs for a system admin', () => {
    expect(keyOf(account({ isSystemAdmin: true }))).not.toBe(keyOf(account()));
  });

  it('differs in another organization', () => {
    const other = account({
      organization: { id: 'org-2' } as ConsoleAccount['organization']
    });
    expect(keyOf(other)).not.toBe(keyOf(account()));
  });

  it('does not change with a role in another project', () => {
    const withOtherProject = account({
      environmentRoles: [
        ...account().environmentRoles,
        role('env-9', 'Environment_EDITOR', 'project-2')
      ]
    });
    expect(keyOf(withOtherProject)).toBe(keyOf(account()));
  });

  it('is invalidated by a flag write', () => {
    const [key] = optionsOf(account()).queryKey;
    expect(resolveInvalidationKeys('/v1/feature')).toContain(key);
  });
});

// The cache outlives a sign-out: the next account signs in on the same query
// client, within the time a response stays fresh.
describe('reading the environments of a flag from a shared cache', () => {
  const responseOf = (environmentIds: string[]) => ({
    data: {
      environments: environmentIds.map(environmentId => ({ environmentId }))
    }
  });
  let queryClient: QueryClient;

  beforeEach(() => {
    client.get.mockReset();
    queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false, staleTime: 5 * 60 * 1000 } }
    });
  });

  it('does not serve the response of one account to another', async () => {
    client.get
      .mockResolvedValueOnce(responseOf(['env-1', 'env-2']))
      .mockResolvedValueOnce(responseOf(['env-1']));

    const alice = await queryClient.fetchQuery(optionsOf(account()));
    const bob = await queryClient.fetchQuery(
      optionsOf(
        account({
          email: 'bob@example.com',
          environmentRoles: [
            role('env-1', 'Environment_EDITOR'),
            role('env-2', 'Environment_UNASSIGNED')
          ]
        })
      )
    );

    expect(client.get).toHaveBeenCalledTimes(2);
    expect(alice.environments.map(item => item.environmentId)).toEqual([
      'env-1',
      'env-2'
    ]);
    expect(bob.environments.map(item => item.environmentId)).toEqual(['env-1']);
  });

  it('asks again once a role of the same account changes', async () => {
    client.get
      .mockResolvedValueOnce(responseOf(['env-1', 'env-2']))
      .mockResolvedValueOnce(responseOf(['env-1']));

    await queryClient.fetchQuery(optionsOf(account()));
    const after = await queryClient.fetchQuery(
      optionsOf(
        account({
          environmentRoles: [
            role('env-1', 'Environment_EDITOR'),
            role('env-2', 'Environment_UNASSIGNED')
          ]
        })
      )
    );

    expect(client.get).toHaveBeenCalledTimes(2);
    expect(after.environments.map(item => item.environmentId)).toEqual([
      'env-1'
    ]);
  });

  it('reuses the response for the same account and roles', async () => {
    client.get.mockResolvedValueOnce(responseOf(['env-1', 'env-2']));

    await queryClient.fetchQuery(optionsOf(account()));
    await queryClient.fetchQuery(optionsOf(account()));

    expect(client.get).toHaveBeenCalledTimes(1);
  });
});
