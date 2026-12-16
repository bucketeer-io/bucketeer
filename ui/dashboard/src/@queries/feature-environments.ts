import {
  featureEnvironmentsFetcher,
  FeatureEnvironmentsFetcherParams,
  FeatureEnvironmentsResponse
} from '@api/features';
import { useQuery } from '@tanstack/react-query';
import type { ConsoleAccount, QueryOptionsRespond } from '@types';

// Who the environments are listed for, and with which roles.
export interface FeatureEnvironmentsScope {
  organizationId: string;
  email: string;
  isSystemAdmin: boolean;
  organizationRole: string;
  // The role in each environment of the project, as `<environment ID>:<role>`.
  environmentRoles: string[];
}

type QueryOptions = QueryOptionsRespond<FeatureEnvironmentsResponse> & {
  params?: FeatureEnvironmentsFetcherParams;
  scope: FeatureEnvironmentsScope;
};

export const FEATURE_ENVIRONMENTS_QUERY_KEY = 'feature-environments';

// The backend filters the environments by the caller's roles, so the same
// flag and environment give a different response to a different account, or
// to the same account once its roles change. The scope is part of the query
// key so that a response is only reused for the caller and the roles it was
// fetched with. The cache outlives a sign-out, so without it the next account
// to sign in could be shown the environments of the previous one.
export const getFeatureEnvironmentsScope = (
  account: ConsoleAccount,
  projectId: string
): FeatureEnvironmentsScope => ({
  organizationId: account.organization?.id ?? '',
  email: account.email,
  isSystemAdmin: !!account.isSystemAdmin,
  organizationRole: account.organizationRole,
  environmentRoles: account.environmentRoles
    .filter(item => item.environment.projectId === projectId)
    .map(item => `${item.environment.id}:${item.role}`)
    .sort()
});

export const getFeatureEnvironmentsQueryOptions = (
  scope: FeatureEnvironmentsScope,
  params?: FeatureEnvironmentsFetcherParams
) => ({
  queryKey: [FEATURE_ENVIRONMENTS_QUERY_KEY, scope, params],
  queryFn: async () => {
    return featureEnvironmentsFetcher(params);
  }
});

export const useQueryFeatureEnvironments = (options: QueryOptions) => {
  const { params, scope, ...queryOptions } = options;
  const query = useQuery({
    ...getFeatureEnvironmentsQueryOptions(scope, params),
    ...queryOptions
  });
  return query;
};
