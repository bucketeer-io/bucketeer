import { useCallback, useEffect, useState } from 'react';
import { holdoutGroupCoverageEntryRestorer } from '@api/holdout-group';
import {
  invalidateHoldoutGroupCoverageReports,
  useQueryHoldoutGroupCoverageReport
} from '@queries/holdout-group-coverage-report';
import {
  keepPreviousData,
  useMutation,
  useQueryClient
} from '@tanstack/react-query';
import { HOLDOUT_GROUP_COVERAGE_PAGE_SIZE } from 'constants/holdout-group';
import { useToast } from 'hooks';
import { useHoldoutErrorNotify } from 'hooks/use-holdout-error-notify';
import { useTranslation } from 'i18n';
import { HoldoutGroupCoverageEntry } from '@types';
import {
  getHoldoutCoverageLastPage,
  getHoldoutCoveragePeriodKey,
  getHoldoutCoverageRefetchInterval,
  getHoldoutCoverageReportLimit,
  HOLDOUT_COVERAGE_FILTERS,
  HoldoutCoverageFilter,
  isHoldoutCoverageEntryGone,
  isHoldoutCoverageGroupNeverStarted,
  isHoldoutCoveragePeriodEmpty,
  toHoldoutCoverageReportParams
} from 'utils/holdout-group';
import { cn } from 'utils/style';
import { formatHoldoutGroupDateTime } from 'pages/holdout-groups/format';
import InfoMessage from 'components/info-message';
import Pagination from 'components/pagination';
import Card from 'elements/card';
import ConfirmModal from 'elements/confirm-modal';
import PageLayout from 'elements/page-layout';
import AddFlagsModal from '../overview/add-flags-modal';
import { HoldoutGroupTabProps } from '../tabs';
import DismissModal from './dismiss-modal';
import EntriesTable from './entries-table';

const FILTER_LABEL_KEYS: Record<HoldoutCoverageFilter, string> = {
  OPEN: 'coverage.filter.open',
  DISMISSED: 'coverage.filter.dismissed',
  ALL: 'coverage.filter.all'
};

const EMPTY_KEYS: Record<HoldoutCoverageFilter, string> = {
  OPEN: 'coverage.empty.open',
  DISMISSED: 'coverage.empty.dismissed',
  ALL: 'coverage.empty.all'
};

const LIMIT_KEYS = {
  ANALYSIS: 'coverage.limit.analysis',
  STOPPED: 'coverage.limit.stopped',
  NEVER_STARTED: 'coverage.limit.never-started',
  ARCHIVED: 'coverage.limit.archived'
};

const Report = ({
  holdoutGroup,
  isOrganizationAdmin
}: HoldoutGroupTabProps) => {
  const { t } = useTranslation(['holdout', 'common']);
  const { notify } = useToast();
  const holdoutErrorNotify = useHoldoutErrorNotify();
  const queryClient = useQueryClient();

  const [filter, setFilter] = useState<HoldoutCoverageFilter>('OPEN');
  const [page, setPage] = useState(1);
  const [adding, setAdding] = useState<HoldoutGroupCoverageEntry>();
  const [dismissing, setDismissing] = useState<HoldoutGroupCoverageEntry>();
  const [restoring, setRestoring] = useState<HoldoutGroupCoverageEntry>();

  // While another filter or page is read, the report read before stays as
  // the data: its period is the one of the group, whatever entries are
  // asked for. Its entries are not shown.
  //
  // The page reads the group again while the batch job can move it, so a
  // start, a stop or a new period arrives here as a changed group. The
  // report is read again for it.
  const {
    data: report,
    isLoading,
    isPlaceholderData,
    isError,
    refetch
  } = useQueryHoldoutGroupCoverageReport({
    params: toHoldoutCoverageReportParams(holdoutGroup, filter, page),
    periodKey: getHoldoutCoveragePeriodKey(holdoutGroup),
    placeholderData: keepPreviousData,
    refetchInterval: query =>
      getHoldoutCoverageRefetchInterval(holdoutGroup, query.state.data)
  });

  const isReading = isLoading || isPlaceholderData;
  const entries = report?.entries || [];
  const totalCount = Number(report?.totalCount) || 0;

  // The page that is shown disappears when its last entry is added,
  // dismissed or restored.
  useEffect(() => {
    if (!report || isPlaceholderData) return;
    const lastPage = getHoldoutCoverageLastPage(totalCount);
    if (page > lastPage) setPage(lastPage);
  }, [report, isPlaceholderData, totalCount, page]);

  // A dismiss or restore request that names an entry the report no longer
  // has says that the report is out of date, under every filter and on
  // every page that was read.
  const onEntryError = useCallback(
    (error: unknown) => {
      if (!isHoldoutCoverageEntryGone(error)) return holdoutErrorNotify(error);
      notify({ messageType: 'error', message: t('coverage.entry-gone') });
      setDismissing(undefined);
      setRestoring(undefined);
      invalidateHoldoutGroupCoverageReports(queryClient);
    },
    [holdoutErrorNotify, notify, queryClient, t]
  );

  const restoreMutation = useMutation({
    mutationFn: (entry: HoldoutGroupCoverageEntry) =>
      holdoutGroupCoverageEntryRestorer({
        id: holdoutGroup.id,
        environmentId: holdoutGroup.environmentId,
        featureId: entry.featureId
      }),
    onSuccess: () => {
      setRestoring(undefined);
      notify({ message: t('done.entry-restored') });
    },
    onError: onEntryError
  });

  const limit = getHoldoutCoverageReportLimit(holdoutGroup, report);
  // A group that never started held no user out, so the tab does not say
  // that the flags of its report reached held-out users.
  const neverStarted = isHoldoutCoverageGroupNeverStarted(holdoutGroup, report);
  const isPeriodEmpty = !!report && isHoldoutCoveragePeriodEmpty(report);
  // The report of a group that never started lists nothing when its period
  // is empty, whichever flags were created meanwhile.
  const listsNothing = neverStarted && isPeriodEmpty;

  return (
    <div className="flex flex-col w-full gap-y-6 pt-6">
      <Card>
        <div className="flex flex-col gap-y-2">
          <p className="typo-head-bold-small text-gray-800">
            {t('coverage.title')}
          </p>
          {neverStarted ? (
            <p className="typo-para-medium text-gray-700">
              {t('coverage.never-started')}
            </p>
          ) : (
            <>
              <p className="typo-para-medium text-gray-700">
                {t('coverage.why')}
              </p>
              <p className="typo-para-medium text-gray-700">
                {t('coverage.what-to-do')}
              </p>
            </>
          )}
          {report && !isPeriodEmpty && (
            <p className="typo-para-small text-gray-600">
              {t('coverage.period', {
                from: formatHoldoutGroupDateTime(report.periodStartAt),
                to: formatHoldoutGroupDateTime(report.periodEndAt)
              })}
            </p>
          )}
          {isPeriodEmpty && !neverStarted && (
            <p className="typo-para-small text-gray-600">
              {t('coverage.period-not-begun')}
            </p>
          )}
          {!listsNothing && (
            <p className="typo-para-small text-gray-600">
              {t('coverage.not-listed')}
            </p>
          )}
        </div>
        {limit && (
          <InfoMessage isToggleable={false} title={t(LIMIT_KEYS[limit])} />
        )}
        <div
          role="group"
          aria-label={t('coverage.filter.label')}
          className="flex w-fit rounded-lg shadow-border-gray-300 overflow-hidden"
        >
          {HOLDOUT_COVERAGE_FILTERS.map(item => (
            <button
              key={item}
              type="button"
              aria-pressed={item === filter}
              className={cn(
                'px-4 py-2 typo-para-small text-gray-700',
                'border-r border-gray-300 last:border-r-0 hover:bg-gray-100',
                {
                  'bg-primary-50 text-primary-500 hover:bg-primary-50':
                    item === filter
                }
              )}
              onClick={() => {
                setFilter(item);
                setPage(1);
              }}
            >
              {t(FILTER_LABEL_KEYS[item])}
            </button>
          ))}
        </div>
        {isError ? (
          <PageLayout.ErrorState onRetry={refetch} />
        ) : isReading ? (
          <PageLayout.LoadingState />
        ) : entries.length ? (
          <EntriesTable
            holdoutGroup={holdoutGroup}
            isOrganizationAdmin={isOrganizationAdmin}
            entries={entries}
            onAdd={setAdding}
            onDismiss={setDismissing}
            onRestore={setRestoring}
          />
        ) : (
          <p className="typo-para-medium text-gray-600">
            {t(
              listsNothing ? 'coverage.empty.never-started' : EMPTY_KEYS[filter]
            )}
          </p>
        )}
        {!isError && !isReading && (
          <Pagination
            page={page}
            pageSize={HOLDOUT_GROUP_COVERAGE_PAGE_SIZE}
            totalCount={totalCount}
            onChange={setPage}
          />
        )}
      </Card>

      {adding && (
        <AddFlagsModal
          isOpen
          holdoutGroup={holdoutGroup}
          initialFlagIds={[adding.featureId]}
          notice={
            adding.dismissal
              ? t('coverage.add-dismissed-notice', {
                  flag: adding.featureName || adding.featureId
                })
              : undefined
          }
          onClose={() => setAdding(undefined)}
        />
      )}
      {dismissing && (
        <DismissModal
          holdoutGroup={holdoutGroup}
          entry={dismissing}
          onClose={() => setDismissing(undefined)}
          onError={onEntryError}
        />
      )}
      {restoring && (
        <ConfirmModal
          isOpen
          title={t('coverage.restore-title')}
          submitText={t('coverage.restore')}
          loading={restoreMutation.isPending}
          onClose={() => setRestoring(undefined)}
          onSubmit={() => restoreMutation.mutate(restoring)}
          description={
            <div className="flex flex-col gap-y-3">
              <p className="break-words">
                {t('coverage.restore-desc', {
                  flag: restoring.featureName || restoring.featureId
                })}
              </p>
              <p>{t('coverage.restore-note-deleted')}</p>
            </div>
          }
        />
      )}
    </div>
  );
};

// The coverage report of a holdout group: the flags created during the
// period of the group that are not its target flags. An entry can be added
// to the group or dismissed with a note, as far as the status of the group
// and the role of the account allow.
//
// The filter, the page and an open dialog belong to one group, so the report
// starts over when the page shows another group.
const CoverageReport = (props: HoldoutGroupTabProps) => (
  <Report key={props.holdoutGroup.id} {...props} />
);

export default CoverageReport;
