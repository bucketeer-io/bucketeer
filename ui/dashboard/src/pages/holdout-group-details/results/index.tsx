import { useTranslation } from 'i18n';
import {
  getHoldoutGroupEditableFields,
  getHoldoutGroupResults,
  isHoldoutGroupServing
} from 'utils/holdout-group';
import { cn } from 'utils/style';
import InfoMessage from 'components/info-message';
import Card from 'elements/card';
import { HoldoutGroupTabProps } from '../tabs';
import ReadingCard from './reading-card';
import ResultPanel from './result-panel';
import TargetFlags from './target-flags';

// The results of a holdout group: the result of the whole period and the
// result of the analysis period, next to each other when the group has both.
// A group without a result says why it has none.
const Results = ({ holdoutGroup }: HoldoutGroupTabProps) => {
  const { t } = useTranslation(['holdout']);
  const { state, results, missingPeriod } =
    getHoldoutGroupResults(holdoutGroup);
  const isServing = isHoldoutGroupServing(holdoutGroup);

  if (state === 'NOT_MEASURED') {
    return (
      <div className="flex flex-col w-full pt-6">
        <Card className="gap-y-3">
          <p className="typo-head-bold-small text-gray-800">
            {t('results.not-measured.title')}
          </p>
          <p className="typo-para-medium text-gray-700">
            {t('results.not-measured.desc')}
          </p>
          <p className="typo-para-medium text-gray-700">
            {t('results.not-measured.how')}
          </p>
          <p className="typo-para-medium text-gray-700">
            {t('results.not-measured.sdk')}
          </p>
          {getHoldoutGroupEditableFields(holdoutGroup).goals !== 'LOCKED' && (
            <p className="typo-para-medium text-gray-700">
              {t('results.not-measured.add-goals')}
            </p>
          )}
        </Card>
      </div>
    );
  }

  if (state === 'NOT_STARTED' || state === 'NO_EXPERIMENT') {
    return (
      <div className="flex flex-col w-full pt-6">
        <Card className="gap-y-3">
          <p className="typo-head-bold-small text-gray-800">
            {t(
              state === 'NOT_STARTED'
                ? 'results.not-started.title'
                : 'results.no-experiment.title'
            )}
          </p>
          <p className="typo-para-medium text-gray-700">
            {t(
              state === 'NOT_STARTED'
                ? 'results.not-started.desc'
                : isServing
                  ? 'results.no-experiment.serving'
                  : 'results.no-experiment.stopped'
            )}
          </p>
        </Card>
      </div>
    );
  }

  return (
    <div className="flex flex-col w-full gap-y-6 pt-6">
      {holdoutGroup.assignmentType === 'SEGMENT' && (
        <InfoMessage
          typeOfIcon="warning"
          title={t('results.observational.title')}
          description={t('results.observational.desc')}
          isToggleable={false}
        />
      )}
      {missingPeriod && (
        <InfoMessage
          title={t(
            missingPeriod === 'WHOLE_PERIOD'
              ? 'results.missing.whole-period'
              : isServing
                ? 'results.missing.analysis-period-serving'
                : 'results.missing.analysis-period-stopped'
          )}
          isToggleable={false}
        />
      )}
      <ReadingCard holdoutGroup={holdoutGroup} />
      <div
        className={cn('grid grid-cols-1 gap-6', {
          'xxl:grid-cols-2': results.length > 1
        })}
      >
        {results.map(result => (
          <ResultPanel
            key={result.experimentId}
            holdoutGroup={holdoutGroup}
            result={result}
          />
        ))}
      </div>
      <TargetFlags holdoutGroup={holdoutGroup} />
    </div>
  );
};

export default Results;
