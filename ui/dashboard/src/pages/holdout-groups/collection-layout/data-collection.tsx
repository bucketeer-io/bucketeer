import { Link } from 'react-router';
import type { ColumnDef } from '@tanstack/react-table';
import { getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_HOLDOUTS } from 'constants/routing';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import DateTooltip from 'elements/date-tooltip';
import HoldoutGroupStatusBadge from 'elements/holdout-group-status';
import NameWithTooltip from 'elements/name-with-tooltip';
import { formatHoldoutGroupDateTime } from '../format';
import ScheduledTransitionFailureLabel from './scheduled-transition-failure-label';

export const useColumns = ({
  getSegmentName
}: {
  // The name of the segment of a SEGMENT group, or undefined while unknown.
  getSegmentName: (segmentId: string) => string | undefined;
}): ColumnDef<HoldoutGroup>[] => {
  const { t } = useTranslation(['holdout', 'common']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  return [
    {
      id: 'name',
      accessorKey: 'name',
      header: `${t('common:name')}`,
      size: 320,
      cell: ({ row }) => {
        const { id, name } = row.original;
        return (
          <NameWithTooltip
            id={id}
            content={<NameWithTooltip.Content content={name} id={id} />}
            trigger={
              <Link
                to={`/${currentEnvironment.urlCode}${PAGE_PATH_HOLDOUTS}/${id}/overview`}
              >
                <NameWithTooltip.Trigger
                  id={id}
                  name={name}
                  className="min-w-[220px]"
                />
              </Link>
            }
          />
        );
      }
    },
    {
      id: 'status',
      accessorKey: 'status',
      header: `${t('common:status')}`,
      size: 200,
      cell: ({ row }) => (
        <div className="flex flex-col gap-y-1.5">
          <HoldoutGroupStatusBadge status={row.original.status} />
          <ScheduledTransitionFailureLabel holdoutGroup={row.original} />
        </div>
      )
    },
    {
      id: 'assignment',
      accessorKey: 'assignmentType',
      header: `${t('table.assignment')}`,
      size: 170,
      enableSorting: false,
      cell: ({ row }) => (
        <div className="text-gray-700 typo-para-medium">
          {t(
            row.original.assignmentType === 'SEGMENT'
              ? 'assignment.segment-short'
              : 'assignment.hash-short'
          )}
        </div>
      )
    },
    {
      id: 'size',
      accessorKey: 'percentage',
      header: `${t('table.size')}`,
      size: 180,
      enableSorting: false,
      cell: ({ row }) => {
        const { assignmentType, percentage, segmentId } = row.original;
        return (
          <div className="text-gray-700 typo-para-medium break-all">
            {assignmentType === 'SEGMENT'
              ? t('table.size-segment', {
                  name: getSegmentName(segmentId) || segmentId
                })
              : t('table.size-percentage', { percentage })}
          </div>
        );
      }
    },
    {
      id: 'target_flags',
      accessorKey: 'features',
      header: `${t('table.target-flags')}`,
      size: 120,
      enableSorting: false,
      cell: ({ row }) => (
        <div className="text-gray-700 typo-para-medium">
          {row.original.features?.length || 0}
        </div>
      )
    },
    {
      id: 'goals',
      accessorKey: 'goalIds',
      header: `${t('common:goals')}`,
      size: 100,
      enableSorting: false,
      cell: ({ row }) => (
        <div className="text-gray-700 typo-para-medium">
          {row.original.goalIds?.length || 0}
        </div>
      )
    },
    {
      id: 'period',
      accessorKey: 'startAt',
      header: `${t('table.period')}`,
      size: 320,
      enableSorting: false,
      cell: ({ row }) => {
        const { startAt, stopAt } = row.original;
        return (
          <div className="flex items-center gap-x-1 text-gray-700 typo-para-medium whitespace-nowrap">
            <DateTooltip
              trigger={<span>{formatHoldoutGroupDateTime(startAt)}</span>}
              date={startAt}
            />
            <span>–</span>
            <DateTooltip
              trigger={<span>{formatHoldoutGroupDateTime(stopAt)}</span>}
              date={stopAt}
            />
          </div>
        );
      }
    }
  ];
};
