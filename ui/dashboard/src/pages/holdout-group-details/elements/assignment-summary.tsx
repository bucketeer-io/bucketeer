import { Link } from 'react-router';
import { useQueryUserSegment } from '@queries/user-segment-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_USER_SEGMENTS } from 'constants/routing';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import { getHoldoutHashRingRanges, HashRingRange } from 'utils/holdout-group';
import DetailRow from './detail-row';

const formatRanges = (ranges: HashRingRange[]) =>
  ranges.map(({ from, to }) => `${from}% – ${to}%`).join(', ');

// Who the group holds out. Read-only: no update changes it.
const AssignmentSummary = ({
  holdoutGroup
}: {
  holdoutGroup: HoldoutGroup;
}) => {
  const { t } = useTranslation(['holdout']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { assignmentType, percentage, bucketStart, segmentId } = holdoutGroup;
  const isSegment = assignmentType === 'SEGMENT';

  const { data: segmentData } = useQueryUserSegment({
    params: { id: segmentId, environmentId: currentEnvironment.id },
    enabled: isSegment && !!segmentId
  });
  const segment = segmentData?.segment;

  if (isSegment) {
    return (
      <div className="flex flex-col gap-y-3">
        <DetailRow label={t('form.assignment-type')}>
          {t('assignment.segment')}
        </DetailRow>
        <DetailRow label={t('form.segment')}>
          <Link
            to={`/${currentEnvironment.urlCode}${PAGE_PATH_USER_SEGMENTS}/${segmentId}`}
            className="text-primary-500 underline"
          >
            {segment?.name || segmentId}
          </Link>
        </DetailRow>
        <DetailRow label={t('overview.segment-users')}>
          {segment
            ? Number(segment.includedUserCount || 0).toLocaleString()
            : '-'}
        </DetailRow>
      </div>
    );
  }

  const ranges = getHoldoutHashRingRanges(bucketStart, percentage);

  return (
    <div className="flex flex-col gap-y-3">
      <DetailRow label={t('form.assignment-type')}>
        {t('assignment.hash')}
      </DetailRow>
      <DetailRow label={t('form.percentage')}>{`${percentage}%`}</DetailRow>
      <DetailRow label={t('overview.hash-ring-start')}>
        {`${bucketStart}%`}
      </DetailRow>
      <DetailRow label={t('overview.holdout-range')}>
        {formatRanges(ranges.holdout)}
      </DetailRow>
      <DetailRow label={t('overview.comparison-range')}>
        {formatRanges(ranges.comparison)}
      </DetailRow>
    </div>
  );
};

export default AssignmentSummary;
