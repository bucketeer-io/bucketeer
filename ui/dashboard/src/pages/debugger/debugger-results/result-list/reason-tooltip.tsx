import { useMemo } from 'react';
import { useHoldoutIndicatorGroups } from 'hooks/use-holdout-indicator-groups';
import { useTranslation } from 'i18n';
import { EvaluationReason } from '@types';
import { findHoldoutGroupOfReason } from 'utils/holdout-group';
import { IconInfoFilled } from '@icons';
import Icon from 'components/icon';
import { Tooltip } from 'components/tooltip';
import { HoldoutGroupLink } from 'elements/holdout-indicator';

const ReasonTooltip = ({ reason }: { reason: EvaluationReason }) => {
  const { t } = useTranslation(['table', 'holdout']);
  const isHoldout = reason.type === 'HOLDOUT';

  // The reason carries the ID of the group that holds the user out. The
  // groups are read only for a result with that reason, to name the group.
  const { groups: holdoutGroups } = useHoldoutIndicatorGroups('ACTIVE', {
    enabled: isHoldout
  });
  const holdoutGroup = findHoldoutGroupOfReason(reason, holdoutGroups);

  const reasonContentKey = useMemo(() => {
    switch (reason.type) {
      case 'TARGET':
        return 'reason-target-tooltip';
      case 'RULE':
        return 'reason-rule-tooltip';
      case 'OFF_VARIATION':
        return 'reason-offVariation-tooltip';
      case 'PREREQUISITE':
        return 'reason-prerequisite-tooltip';
      case 'DEFAULT':
      default:
        return 'reason-default-tooltip';
    }
  }, [reason]);

  if (isHoldout) {
    return (
      <div className="flex flex-col w-fit gap-y-1">
        <Tooltip
          align="end"
          className="max-w-[350px]"
          content={
            holdoutGroup
              ? t('holdout:indicators.debugger.reason-tooltip', {
                  name: holdoutGroup.name
                })
              : t('holdout:indicators.debugger.reason-tooltip-unknown')
          }
          trigger={
            <div className="flex items-center w-fit gap-x-2">
              <p className="typo-para-medium text-gray-700">
                {t('holdout:indicators.debugger.reason')}
              </p>
              <Icon icon={IconInfoFilled} color="gray-500" />
            </div>
          }
        />
        {holdoutGroup && (
          <HoldoutGroupLink group={holdoutGroup} className="typo-para-small" />
        )}
      </div>
    );
  }

  return (
    <Tooltip
      align="end"
      content={t(reasonContentKey)}
      trigger={
        <div className="flex items-center w-fit gap-x-2">
          <p className="typo-para-medium text-gray-700 capitalize">
            {(reason.type || 'DEFAULT')?.replace('_', ' ')?.toLowerCase()}
          </p>
          <Icon icon={IconInfoFilled} color="gray-500" />
        </div>
      }
    />
  );
};

export default ReasonTooltip;
