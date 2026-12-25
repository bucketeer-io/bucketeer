import { useCallback, useMemo } from 'react';
import { Navigate, useLocation, useNavigate } from 'react-router';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import useActionWithURL from 'hooks/use-action-with-url';
import { HoldoutGroup } from '@types';
import HoldoutGroupCreateModal from './create-modal';
import { getHoldoutGroupListPaths } from './list-params';
import PageContent from './page-content';

const PageLoader = () => {
  const navigate = useNavigate();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  // Every write of a holdout group needs holdout_group:manage, which only
  // the organization admin roles grant.
  const isOrganizationAdmin = can(consoleAccount!, 'holdout_group:manage');
  const { search } = useLocation();

  const paths = useMemo(
    () => getHoldoutGroupListPaths(currentEnvironment.urlCode, search),
    [currentEnvironment.urlCode, search]
  );

  const { isAdd, onOpenAddModal, onCloseActionModal } = useActionWithURL({
    addPath: paths.create,
    closeModalPath: paths.list
  });

  // A new group has no target flags yet. They are added on its page.
  const onCreated = useCallback(
    (group: HoldoutGroup) => navigate(`${paths.base}/${group.id}/overview`),
    [paths.base, navigate]
  );

  if (isAdd && !isOrganizationAdmin) {
    return <Navigate to={paths.list} replace />;
  }

  return (
    <>
      <PageContent
        isOrganizationAdmin={isOrganizationAdmin}
        onAdd={onOpenAddModal}
      />
      {isAdd && (
        <HoldoutGroupCreateModal
          isOpen={isAdd}
          onClose={onCloseActionModal}
          onCreated={onCreated}
        />
      )}
    </>
  );
};

export default PageLoader;
