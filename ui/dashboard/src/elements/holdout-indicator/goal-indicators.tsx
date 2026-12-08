import { useMemo } from 'react';
import { useHoldoutIndicatorGroups } from 'hooks/use-holdout-indicator-groups';
import { HoldoutGroup } from '@types';
import { findHoldoutGroupsMeasuringGoal } from 'utils/holdout-group';
import { cn } from 'utils/style';
import HoldoutGroupStatusBadge from 'elements/holdout-group-status';
import { HoldoutGroupLink } from './index';

// The holdout groups that measure a goal, stopped and archived ones
// included: a goal stays in use by the internal experiments of a group, which
// the goal does not list, after the group has stopped.
export const useGoalHoldoutGroups = (goalId?: string): HoldoutGroup[] => {
  const { groups } = useHoldoutIndicatorGroups('ALL');
  return useMemo(
    () => findHoldoutGroupsMeasuringGoal(groups, goalId),
    [groups, goalId]
  );
};

// The groups, each by its name as a link to its page and with its status.
export const HoldoutGoalGroups = ({
  groups,
  className
}: {
  groups: HoldoutGroup[];
  className?: string;
}) => (
  <div className={cn('flex flex-col w-full gap-y-2', className)}>
    {groups.map(group => (
      <div
        key={group.id}
        className="flex items-center justify-between w-full gap-x-4"
      >
        <HoldoutGroupLink
          group={group}
          className="typo-para-medium line-clamp-1"
        />
        <HoldoutGroupStatusBadge
          status={group.status}
          archived={group.archived}
        />
      </div>
    ))}
  </div>
);
