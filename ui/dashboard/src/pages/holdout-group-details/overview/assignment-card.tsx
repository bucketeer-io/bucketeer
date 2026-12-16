import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import Card from 'elements/card';
import AssignmentSummary from '../elements/assignment-summary';

const AssignmentCard = ({ holdoutGroup }: { holdoutGroup: HoldoutGroup }) => {
  const { t } = useTranslation(['holdout']);
  const isSegment = holdoutGroup.assignmentType === 'SEGMENT';

  return (
    <Card>
      <p className="typo-head-bold-small text-gray-800">
        {t('form.assignment')}
      </p>
      <AssignmentSummary holdoutGroup={holdoutGroup} />
      <p className="typo-para-small text-gray-600">
        {t(isSegment ? 'overview.segment-note' : 'overview.hash-ring-note')}
      </p>
    </Card>
  );
};

export default AssignmentCard;
