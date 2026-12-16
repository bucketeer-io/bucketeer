import { HoldoutGroupTabProps } from '../tabs';
import AssignmentCard from './assignment-card';
import GoalsCard from './goals-card';
import ScheduleCard from './schedule-card';
import TargetFlagsCard from './target-flags-card';

const Overview = ({
  holdoutGroup,
  isOrganizationAdmin
}: HoldoutGroupTabProps) => (
  <div className="flex flex-col w-full gap-y-6 pt-6">
    {holdoutGroup.description && (
      <p className="typo-para-medium text-gray-700 whitespace-pre-wrap break-words">
        {holdoutGroup.description}
      </p>
    )}
    <div className="grid grid-cols-1 xl:grid-cols-2 gap-6">
      <AssignmentCard holdoutGroup={holdoutGroup} />
      <ScheduleCard holdoutGroup={holdoutGroup} />
    </div>
    <GoalsCard holdoutGroup={holdoutGroup} />
    <TargetFlagsCard
      holdoutGroup={holdoutGroup}
      isOrganizationAdmin={isOrganizationAdmin}
    />
  </div>
);

export default Overview;
