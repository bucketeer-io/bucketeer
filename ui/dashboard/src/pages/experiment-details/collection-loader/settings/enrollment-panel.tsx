import { useMemo } from 'react';
import { Trans } from 'react-i18next';
import { getCurrentEnvironment, useAuth } from 'auth';
import {
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES
} from 'constants/routing';
import { useTranslation } from 'i18n';
import { Experiment, Feature } from '@types';
import {
  audienceLeavesUsersOut,
  hasEnrollment,
  servedVariations,
  storedAudiencePercentage,
  variationIndex,
  variationLabel,
  weightToPercent
} from 'utils/experiment-enrollment';
import EnrollmentRolloutEditor from 'pages/experiments/enrollment-rollout-editor';
import EnrollmentSummary from 'pages/experiments/enrollment-summary';
import { StrategySummary } from 'pages/experiments/strategy-summary';

export const useBoundRule = (experiment: Experiment, feature?: Feature) => {
  const { t } = useTranslation(['form', 'table']);
  const enrollment = experiment.enrollment;
  return useMemo(() => {
    if (!hasEnrollment(enrollment) || !feature) return undefined;
    if (!enrollment.ruleId) {
      return {
        missing: false,
        isDefault: true,
        title: t('targeting.default-rule'),
        strategy: feature.defaultStrategy
      };
    }
    const index = feature.rules.findIndex(
      item => item.id === enrollment.ruleId
    );
    if (index < 0)
      return {
        missing: true,
        isDefault: false,
        title: '',
        strategy: undefined
      };
    return {
      missing: false,
      isDefault: false,
      title: t('table:feature-flags.rule-index', { index: index + 1 }),
      strategy: feature.rules[index].strategy
    };
  }, [enrollment, feature, t]);
};

const EnrollmentPanel = ({
  experiment,
  feature,
  isError,
  isEditing,
  isDisabled
}: {
  experiment: Experiment;
  feature?: Feature;
  isError?: boolean;
  isEditing: boolean;
  isDisabled?: boolean;
}) => {
  const { t } = useTranslation(['form', 'table']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const enrollment = experiment.enrollment;
  const rule = useBoundRule(experiment, feature);

  if (!hasEnrollment(enrollment)) return null;

  const variations = feature?.variations ?? experiment.variations;
  const served = servedVariations(enrollment.rolloutStrategy?.variations);
  const percentage = storedAudiencePercentage(enrollment.rolloutStrategy);
  const outsideId =
    enrollment.rolloutStrategy?.audience?.defaultVariation ?? '';
  const missing = isError || rule?.missing === true;
  const isWaiting = experiment.status === 'WAITING';

  return (
    <div className="flex flex-col w-full gap-y-4 p-5 shadow-card rounded-lg bg-white">
      <p className="text-gray-800 typo-head-bold-small">
        {t('experiments.targeting-rule')}
      </p>
      {missing ? (
        <p className="typo-para-small text-gray-600">
          {t('experiments.rule-missing')}
        </p>
      ) : (
        <p className="typo-para-medium text-gray-800">{rule?.title}</p>
      )}
      <p className="typo-para-small text-gray-500">
        {t('experiments.rule-locked')}
      </p>
      {isWaiting && rule && !rule.missing && (
        <p className="typo-para-small text-gray-600">
          <Trans
            i18nKey="form:experiments.serves-now"
            components={{
              value: (
                <StrategySummary
                  variations={feature?.variations ?? []}
                  strategy={rule.strategy}
                />
              )
            }}
          />
        </p>
      )}
      {isWaiting && rule && !rule.missing && (
        <p className="typo-para-small text-gray-600">
          {t('experiments.serves-from-start', { rule: rule.title })}
        </p>
      )}
      {isEditing && feature ? (
        <div className="flex flex-col gap-y-3 rounded-lg bg-gray-100 p-4">
          <p className="typo-para-medium text-gray-800">
            {t('experiments.rollout-of-experiment')}
          </p>
          <EnrollmentRolloutEditor
            variations={feature.variations}
            isDisabled={isDisabled}
          />
        </div>
      ) : (
        <EnrollmentSummary
          percentage={percentage}
          outsideLabel={variationLabel(variations, outsideId)}
          leavesUsersOut={audienceLeavesUsersOut(percentage)}
          splits={served.map(item => ({
            id: item.variation,
            name: variationLabel(variations, item.variation),
            colorIndex: variationIndex(variations, item.variation),
            percent: weightToPercent(item.weight)
          }))}
          targetingPath={
            feature
              ? `/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${feature.id}${PAGE_PATH_FEATURE_TARGETING}`
              : undefined
          }
          footnote={t(
            experiment.status === 'RUNNING'
              ? 'experiments.rollout-running'
              : isWaiting
                ? 'experiments.rollout-waiting'
                : 'experiments.rollout-measured'
          )}
        />
      )}
    </div>
  );
};

export default EnrollmentPanel;
