import { useCallback } from 'react';
import {
  IconCloudDownloadOutlined,
  IconDeleteOutlined,
  IconEditOutlined
} from 'react-icons-material-design';
import type { ColumnDef } from '@tanstack/react-table';
import { useHoldoutIndicatorGroups } from 'hooks/use-holdout-indicator-groups';
import { useTranslation } from 'i18n';
import compact from 'lodash/compact';
import { UserSegment } from '@types';
import { useFormatDateTime } from 'utils/date-time';
import { findHoldoutSegmentLock } from 'utils/holdout-group';
import { cn } from 'utils/style';
import Spinner from 'components/spinner';
import DateTooltip from 'elements/date-tooltip';
import DisabledPopoverTooltip from 'elements/disabled-popover-tooltip';
import { HoldoutBadge } from 'elements/holdout-indicator';
import NameWithTooltip from 'elements/name-with-tooltip';
import { UserSegmentsActionsType } from '../types';

export const useColumns = ({
  segmentUploading,
  onActionHandler
}: {
  segmentUploading: UserSegment | null;
  onActionHandler: (value: UserSegment, type: UserSegmentsActionsType) => void;
}): ColumnDef<UserSegment>[] => {
  const { t } = useTranslation(['common', 'table', 'holdout']);
  const formatDateTime = useFormatDateTime();

  // The API rejects every change of a segment a serving holdout group
  // references, so its edit and delete actions are not offered.
  const { groups: holdoutGroups } = useHoldoutIndicatorGroups('ACTIVE');
  const getHoldoutLockTooltip = useCallback(
    (segment: UserSegment) => {
      const lockedBy = findHoldoutSegmentLock(holdoutGroups, segment.id);
      return lockedBy
        ? t('holdout:indicators.segment.locked-tooltip', {
            name: lockedBy.name
          })
        : '';
    },
    [holdoutGroups, t]
  );

  const getUploadingStatus = useCallback(
    (segment: UserSegment) => {
      if (segment.status === 'UPLOADING') return true;
      if (segmentUploading?.id === segment.id) return true;
    },
    [segmentUploading]
  );

  return [
    {
      accessorKey: 'name',
      header: `${t('name')}`,
      size: 350,
      cell: ({ row }) => {
        const segment = row.original;
        const { id, name } = segment;
        const isUploading = getUploadingStatus(segment);
        const holdoutLockTooltip = getHoldoutLockTooltip(segment);

        return (
          <div
            onClick={() =>
              onActionHandler(segment, isUploading ? 'UPLOADING' : 'EDIT')
            }
            className="flex items-center gap-x-2 cursor-pointer min-w-[300px]"
          >
            <NameWithTooltip
              id={id}
              content={<NameWithTooltip.Content content={name} id={id} />}
              trigger={<NameWithTooltip.Trigger id={id} name={name} />}
            />
            {holdoutLockTooltip && (
              <HoldoutBadge tooltip={holdoutLockTooltip} />
            )}
            {isUploading && <Spinner />}
          </div>
        );
      }
    },
    {
      accessorKey: 'users',
      header: `${t('users')}`,
      size: 200,
      cell: ({ row }) => {
        const segment = row.original;
        return (
          <div className="text-gray-700 typo-para-medium">
            {segment.includedUserCount}
          </div>
        );
      }
    },
    {
      accessorKey: 'rules',
      header: `${t('table:feature-flags.rules')}`,
      size: 120,
      enableSorting: false,
      cell: ({ row }) => {
        const segment = row.original;
        return (
          <div className="text-gray-700 typo-para-medium">
            {segment.rules?.length || 0}
          </div>
        );
      }
    },
    {
      accessorKey: 'connections',
      header: `${t('connections')}`,
      size: 200,
      cell: ({ row }) => {
        const segment = row.original;
        return (
          <div
            className={cn(
              'flex-center w-fit px-2 py-1.5 rounded bg-primary-50 text-primary-500 typo-para-medium',
              {
                'cursor-pointer': segment?.features?.length
              }
            )}
            onClick={() =>
              segment?.features?.length && onActionHandler(segment, 'FLAG')
            }
          >
            {segment?.features?.length}
            {` ${segment?.features?.length === 1 ? t('flag') : t('table:flags')}`}
          </div>
        );
      }
    },
    {
      accessorKey: 'status',
      header: `${t('status')}`,
      size: 150,
      minSize: 150,
      maxSize: 150,
      cell: ({ row }) => {
        const segment = row.original;
        const isUploading = getUploadingStatus(segment);
        return (
          <div
            className={cn(
              'typo-para-small text-accent-green-500 bg-accent-green-50 px-2 py-[3px] w-fit text-center whitespace-nowrap rounded',
              {
                'bg-gray-200 text-gray-600': !segment.isInUseStatus,
                'bg-accent-orange-50 text-accent-orange-500': isUploading
              }
            )}
          >
            {isUploading
              ? t('uploading')
              : segment.isInUseStatus
                ? t('in-use')
                : t('not-in-use')}
          </div>
        );
      }
    },
    {
      accessorKey: 'updatedAt',
      header: t('table:updated-at'),
      size: 200,
      cell: ({ row }) => {
        const segment = row.original;
        const isNever = Number(segment.updatedAt) === 0;
        return (
          <DateTooltip
            trigger={
              <div className="text-gray-700 typo-para-medium">
                {Number(segment.updatedAt) === 0
                  ? t('never')
                  : formatDateTime(segment.updatedAt)}
              </div>
            }
            date={isNever ? null : segment.updatedAt}
          />
        );
      }
    },
    {
      accessorKey: 'action',
      size: 60,
      header: '',
      meta: {
        align: 'center',
        style: { textAlign: 'center', fitContent: true }
      },
      enableSorting: false,
      cell: ({ row }) => {
        const segment = row.original;
        const holdoutLockTooltip = getHoldoutLockTooltip(segment);

        return (
          <DisabledPopoverTooltip
            permission="segment:write"
            options={compact([
              {
                label: `${t('table:popover.download-segment')}`,
                icon: IconCloudDownloadOutlined,
                value: 'DOWNLOAD',
                disabled: !Number(segment.includedUserCount)
              },
              !getUploadingStatus(segment) && {
                label: `${t('table:popover.edit-segment')}`,
                icon: IconEditOutlined,
                value: 'EDIT',
                disabled: !!holdoutLockTooltip,
                tooltip: holdoutLockTooltip
              },
              {
                label: `${t('table:popover.delete-segment')}`,
                icon: IconDeleteOutlined,
                value: 'DELETE',
                disabled: !!holdoutLockTooltip,
                tooltip: holdoutLockTooltip
              }
            ])}
            onClick={value =>
              onActionHandler(segment, value as UserSegmentsActionsType)
            }
            align="end"
          />
        );
      }
    }
  ];
};
