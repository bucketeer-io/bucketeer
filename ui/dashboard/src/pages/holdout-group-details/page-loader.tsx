import { Navigate, useNavigate, useParams } from 'react-router';
import { useQueryHoldoutGroupDetails } from '@queries/holdout-group-details';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_HOLDOUTS } from 'constants/routing';
import NotFoundPage from 'pages/not-found';
import HoldoutGroupStatusBadge from 'elements/holdout-group-status';
import PageDetailsHeader from 'elements/page-details-header';
import PageLayout from 'elements/page-layout';
import HeaderActions from './elements/header-actions';
import PageContent from './page-content';
import { HOLDOUT_GROUP_DEFAULT_TAB, HOLDOUT_GROUP_DETAILS_TABS } from './tabs';

// How often the group is read again while the batch job may move it to its
// next status.
const REFETCH_INTERVAL_MS = 60 * 1000;

const PageLoader = () => {
  const navigate = useNavigate();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  // Every write of a holdout group needs holdout_group:manage, which only
  // the organization admin roles grant.
  const isOrganizationAdmin = can(consoleAccount!, 'holdout_group:manage');
  const { holdoutGroupId, tab } = useParams();

  const listPath = `/${currentEnvironment.urlCode}${PAGE_PATH_HOLDOUTS}`;

  const { data, isLoading, isError, refetch } = useQueryHoldoutGroupDetails({
    params: {
      id: holdoutGroupId || '',
      environmentId: currentEnvironment.id
    },
    enabled: !!holdoutGroupId,
    refetchInterval: query => {
      const group = query.state.data?.holdoutGroup;
      return group &&
        !group.archived &&
        ['WAITING', 'RUNNING', 'ANALYSIS'].includes(group.status)
        ? REFETCH_INTERVAL_MS
        : false;
    }
  });

  const holdoutGroup = data?.holdoutGroup;

  if (!tab) {
    return (
      <Navigate
        to={`${listPath}/${holdoutGroupId}/${HOLDOUT_GROUP_DEFAULT_TAB}`}
        replace
      />
    );
  }
  if (!HOLDOUT_GROUP_DETAILS_TABS.some(item => item.value === tab))
    return <NotFoundPage />;

  if (isLoading) return <PageLayout.LoadingState />;
  if (isError || !holdoutGroup)
    return <PageLayout.ErrorState onRetry={refetch} />;

  return (
    <>
      <PageDetailsHeader
        onBack={() => navigate(listPath)}
        createdAt={holdoutGroup.createdAt}
        title={holdoutGroup.name}
        additionElement={
          <HoldoutGroupStatusBadge
            status={holdoutGroup.status}
            archived={holdoutGroup.archived}
          />
        }
      >
        <HeaderActions
          holdoutGroup={holdoutGroup}
          isOrganizationAdmin={isOrganizationAdmin}
          onDeleted={() => navigate(listPath)}
        />
      </PageDetailsHeader>
      <PageContent
        holdoutGroup={holdoutGroup}
        isOrganizationAdmin={isOrganizationAdmin}
      />
    </>
  );
};

export default PageLoader;
