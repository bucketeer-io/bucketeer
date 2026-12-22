import { ConsoleAccount, Permission } from '@types';
import { currentEnvironmentRole } from './utils';

// can reports whether the account holds permission in the current environment
// or in the organization.
export const can = (account: ConsoleAccount, permission: Permission): boolean =>
  currentEnvironmentRole(account).permissions.includes(permission) ||
  canInOrganization(account, permission);

// canInOrganization reports whether the account holds permission in the
// organization itself, not only through a role in the current environment.
export const canInOrganization = (
  account: ConsoleAccount,
  permission: Permission
): boolean => account.organizationPermissions.includes(permission);

// requiredAccess names the access that explains a missing permission: only
// the owner role grants organization:manage, the admin roles grant the other
// manage permissions, and the editor role the write ones.
export const requiredAccess = (
  permission: Permission
): 'editor' | 'admin' | 'owner' => {
  if (permission === 'organization:manage') return 'owner';
  return permission.endsWith(':manage') ? 'admin' : 'editor';
};

// getEnvironments lists the environments, and their projects, where the
// account holds permission, or every one it has a role in when permission is
// omitted.
export const getEnvironments = (
  account: ConsoleAccount,
  permission?: Permission
) => {
  const roles = account.environmentRoles.filter(
    role => !permission || role.permissions.includes(permission)
  );
  const environments = roles.map(role => role.environment);
  return {
    environments,
    environmentIDs: environments.map(environment => environment.id),
    projects: roles.map(role => role.project)
  };
};
