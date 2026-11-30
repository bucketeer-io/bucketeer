import { memo, useCallback, useEffect, useMemo } from 'react';
import { useQueryHoldoutGroups } from '@queries/holdout-groups';
import { SortingState } from '@tanstack/react-table';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useUserSegmentsLoader } from 'hooks/use-user-segments-loading-more';
import { useTranslation } from 'i18n';
import Pagination from 'components/pagination';
import CollectionEmpty from 'elements/collection/collection-empty';
import { DataTable } from 'elements/data-table';
import PageLayout from 'elements/page-layout';
import TableListContent from 'elements/table-list-content';
import { useColumns } from '../collection-layout/data-collection';
import { EmptyCollection } from '../collection-layout/empty-collection';
import {
  HOLDOUT_GROUP_DEFAULT_FILTERS,
  HOLDOUT_GROUP_SORTABLE_COLUMNS,
  toHoldoutGroupsFetcherParams
} from '../list-params';
import { HoldoutGroupFilters } from '../types';

// How often the list is read again while it holds a group that the batch job
// may move to its next status.
const REFETCH_INTERVAL_MS = 60 * 1000;

const CollectionLoader = memo(
  ({
    isOrganizationAdmin,
    filters,
    setFilters,
    onAdd
  }: {
    isOrganizationAdmin: boolean;
    filters: HoldoutGroupFilters;
    setFilters: (values: Partial<HoldoutGroupFilters>) => void;
    onAdd: () => void;
  }) => {
    const { t } = useTranslation(['holdout']);
    const { consoleAccount } = useAuth();
    const currentEnvironment = getCurrentEnvironment(consoleAccount!);

    const {
      data: collection,
      isLoading,
      refetch,
      isError
    } = useQueryHoldoutGroups({
      params: toHoldoutGroupsFetcherParams(filters, currentEnvironment.id)
    });

    const holdoutGroups = collection?.holdoutGroups || [];
    const totalCount = Number(collection?.totalCount) || 0;

    const segmentIds = useMemo(
      () =>
        holdoutGroups
          .filter(group => group.assignmentType === 'SEGMENT')
          .map(group => group.segmentId)
          .filter(Boolean),
      [holdoutGroups]
    );

    const { selectedSegments } = useUserSegmentsLoader({
      environmentId: currentEnvironment.id,
      selectedSegmentIds: segmentIds,
      enabled: segmentIds.length > 0
    });

    const getSegmentName = useCallback(
      (segmentId: string) =>
        selectedSegments.find(segment => segment.id === segmentId)?.name,
      [selectedSegments]
    );

    const columns = useColumns({ getSegmentName });

    useEffect(() => {
      const hasScheduledTransition = holdoutGroups.some(group =>
        ['WAITING', 'RUNNING', 'ANALYSIS'].includes(group.status)
      );
      if (!hasScheduledTransition) return;
      const intervalId = setInterval(() => refetch(), REFETCH_INTERVAL_MS);
      return () => clearInterval(intervalId);
    }, [collection, refetch]);

    const onSortingChangeHandler = (sorting: SortingState) => {
      const orderBy = sorting.length
        ? HOLDOUT_GROUP_SORTABLE_COLUMNS[sorting[0].id]
        : undefined;
      setFilters(
        orderBy
          ? { orderBy, orderDirection: sorting[0]?.desc ? 'DESC' : 'ASC' }
          : {
              orderBy: HOLDOUT_GROUP_DEFAULT_FILTERS.orderBy,
              orderDirection: HOLDOUT_GROUP_DEFAULT_FILTERS.orderDirection
            }
      );
    };

    const emptyState = (
      <CollectionEmpty
        data={holdoutGroups}
        searchQuery={filters.searchQuery}
        isFilter={!!filters.statuses?.length}
        description={t('empty.no-match')}
        onClear={() => setFilters({ searchQuery: '', statuses: undefined })}
        empty={
          <EmptyCollection
            isArchivedTab={filters.status === 'ARCHIVED'}
            onAdd={onAdd}
          />
        }
      />
    );

    // The empty state offers to create a group. The role decides whether the
    // offer is enabled, so the table is rendered again when the role changes.
    return isError ? (
      <PageLayout.ErrorState onRetry={refetch} />
    ) : (
      <TableListContent key={String(isOrganizationAdmin)}>
        <DataTable
          isLoading={isLoading}
          data={holdoutGroups}
          columns={columns}
          onSortingChange={onSortingChangeHandler}
          emptyCollection={emptyState}
        />
        {!isLoading && (
          <Pagination
            page={Math.max(1, Number(filters.page) || 1)}
            totalCount={totalCount}
            onChange={page => setFilters({ page })}
          />
        )}
      </TableListContent>
    );
  }
);

export default CollectionLoader;
