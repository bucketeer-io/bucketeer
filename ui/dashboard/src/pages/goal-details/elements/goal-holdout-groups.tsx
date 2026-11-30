import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import { cn } from 'utils/style';
import Divider from 'components/divider';
import HoldoutGroupStatusBadge from 'elements/holdout-group-status';
import { HoldoutGroupLink } from 'elements/holdout-indicator';

const headerCls =
    'typo-para-small font-medium text-gray-500 uppercase whitespace-nowrap',
  groupCls = 'col-span-4 min-w-[200px] truncate',
  statusCls = 'col-span-3 min-w-[150px]';

// The holdout groups that measure the goal. Their internal experiments keep
// the goal in use, and the goal does not list them among its experiments.
const GoalHoldoutGroups = ({ groups }: { groups: HoldoutGroup[] }) => {
  const { t } = useTranslation(['holdout', 'common']);

  return (
    <div className="flex flex-col w-full min-w-[780px] p-5 gap-y-5 shadow-card rounded-lg bg-white">
      <div className="flex flex-col gap-y-1">
        <p className="text-gray-800 typo-head-bold-small">
          {t('indicators.goal.connected')}
        </p>
        <p className="typo-para-small text-gray-500">
          {t('indicators.goal.in-use-desc')}
        </p>
      </div>
      <Divider />
      <div className="flex flex-col w-full gap-y-3">
        <div className="grid grid-cols-12 w-full gap-x-4">
          <div className={cn(headerCls, groupCls)}>
            {t('indicators.goal.group')}
          </div>
          <div className={cn(headerCls, statusCls)}>{t('common:status')}</div>
        </div>
        <div className="flex flex-col w-full gap-y-2">
          {groups.map(group => (
            <div key={group.id} className="grid grid-cols-12 w-full gap-x-4">
              <div className={groupCls}>
                <HoldoutGroupLink group={group} className="typo-para-medium" />
              </div>
              <div className={statusCls}>
                <HoldoutGroupStatusBadge
                  status={group.status}
                  archived={group.archived}
                />
              </div>
            </div>
          ))}
        </div>
      </div>
    </div>
  );
};

export default GoalHoldoutGroups;
