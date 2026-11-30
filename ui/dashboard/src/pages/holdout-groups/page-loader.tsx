import { useCallback, useMemo } from 'react';
import { Navigate, useNavigate } from 'react-router';
import { getCurrentEnvironment, useAuth, useAuthAccess } from 'auth';
import useActionWithURL from 'hooks/use-action-with-url';
import { HoldoutGroup } from '@types';
import { isNotEmptyObject } from 'utils/data-type';
import { stringifyParams, useSearchParams } from 'utils/search-params';
import HoldoutGroupCreateModal from './create-modal';
import { getHoldoutGroupListPaths } from './list-params';
import PageContent from './page-content';

const PageLoader = () => {
  const navigate = useNavigate();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  // Every write of a holdout group needs the organization admin role. The
  // environment role is not part of that check.
  const { isOrganizationAdmin } = useAuthAccess();
  const { searchOptions } = useSearchParams();

  const queryString = useMemo(
    () =>
      isNotEmptyObject(searchOptions)
        ? `?${decodeURIComponent(stringifyParams(searchOptions))}`
        : '',
    [searchOptions]
  );

  const paths = useMemo(
    () => getHoldoutGroupListPaths(currentEnvironment.urlCode, queryString),
    [currentEnvironment.urlCode, queryString]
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
