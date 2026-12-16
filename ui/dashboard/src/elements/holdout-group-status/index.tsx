import { useTranslation } from 'i18n';
import { HoldoutGroupStatus } from '@types';
import { cn } from 'utils/style';

export const HOLDOUT_GROUP_STATUS_LABEL_KEYS: Record<
  HoldoutGroupStatus,
  string
> = {
  WAITING: 'holdout:status.waiting',
  RUNNING: 'holdout:status.running',
  ANALYSIS: 'holdout:status.analysis',
  STOPPED: 'holdout:status.stopped',
  FORCE_STOPPED: 'holdout:status.force-stopped'
};

const HoldoutGroupStatusBadge = ({
  status,
  archived,
  className
}: {
  status: HoldoutGroupStatus;
  archived?: boolean;
  className?: string;
}) => {
  const { t } = useTranslation(['holdout', 'common']);

  return (
    <div className={cn('flex items-center gap-x-2', className)}>
      <div
        className={cn(
          'flex-center w-fit px-2 py-1.5 typo-para-small rounded whitespace-nowrap',
          {
            'bg-accent-orange-50 text-accent-orange-500': status === 'WAITING',
            'bg-primary-50 text-primary-500': status === 'RUNNING',
            'bg-accent-blue-50 text-accent-blue-500': status === 'ANALYSIS',
            'bg-gray-200 text-gray-700': status === 'STOPPED',
            'bg-accent-red-50 text-accent-red-500': status === 'FORCE_STOPPED'
          }
        )}
      >
        {t(HOLDOUT_GROUP_STATUS_LABEL_KEYS[status])}
      </div>
      {archived && (
        <div className="flex-center w-fit px-2 py-1.5 typo-para-small rounded whitespace-nowrap bg-gray-200 text-gray-700">
          {t('common:archived')}
        </div>
      )}
    </div>
  );
};

export default HoldoutGroupStatusBadge;
