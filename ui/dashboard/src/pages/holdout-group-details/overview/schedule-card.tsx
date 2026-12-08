import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import {
  formatHoldoutGroupDateTime,
  hasHoldoutGroupTimestamp
} from 'pages/holdout-groups/format';
import Card from 'elements/card';
import DetailRow from '../elements/detail-row';

const ScheduleCard = ({ holdoutGroup }: { holdoutGroup: HoldoutGroup }) => {
  const { t } = useTranslation(['holdout']);
  const { startAt, stopAt, startAnalysisAt, analysisStartedAt, stoppedAt } =
    holdoutGroup;

  return (
    <Card>
      <p className="typo-head-bold-small text-gray-800">{t('form.schedule')}</p>
      <div className="flex flex-col gap-y-3">
        <DetailRow label={t('form.start-at')}>
          {formatHoldoutGroupDateTime(startAt)}
        </DetailRow>
        <DetailRow label={t('form.start-analysis-at')}>
          {hasHoldoutGroupTimestamp(startAnalysisAt)
            ? formatHoldoutGroupDateTime(startAnalysisAt)
            : t('overview.no-analysis-period')}
        </DetailRow>
        <DetailRow label={t('form.stop-at')}>
          {formatHoldoutGroupDateTime(stopAt)}
        </DetailRow>
        {hasHoldoutGroupTimestamp(analysisStartedAt) && (
          <DetailRow label={t('overview.analysis-started-at')}>
            {formatHoldoutGroupDateTime(analysisStartedAt)}
          </DetailRow>
        )}
        {hasHoldoutGroupTimestamp(stoppedAt) && (
          <DetailRow label={t('overview.stopped-at')}>
            {formatHoldoutGroupDateTime(stoppedAt)}
          </DetailRow>
        )}
      </div>
    </Card>
  );
};

export default ScheduleCard;
