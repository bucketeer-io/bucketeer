import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import Card from 'elements/card';

// What the numbers of the results stand for: who is compared with whom,
// which of the two is the baseline, and which users the measurement counts.
const ReadingCard = ({ holdoutGroup }: { holdoutGroup: HoldoutGroup }) => {
  const { t } = useTranslation(['holdout']);
  const isSegment = holdoutGroup.assignmentType === 'SEGMENT';

  return (
    <Card className="gap-y-3">
      <p className="typo-head-bold-small text-gray-800">
        {t('results.reading.title')}
      </p>
      <ul className="flex flex-col gap-y-2 list-disc pl-5 typo-para-small text-gray-700">
        <li>
          {t(
            isSegment
              ? 'results.reading.comparison-segment'
              : 'results.reading.comparison-hash'
          )}
        </li>
        <li>{t('results.reading.baseline')}</li>
        <li>
          {t('results.reading.sdk')}{' '}
          {t(
            isSegment
              ? 'results.reading.sdk-segment'
              : 'results.reading.sdk-hash'
          )}
        </li>
      </ul>
    </Card>
  );
};

export default ReadingCard;
