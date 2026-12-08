import { useMemo } from 'react';
import { useQueryFeature } from '@queries/feature-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import {
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES
} from 'constants/routing';
import { useTranslation } from 'i18n';
import { Experiment } from '@types';
import {
  audienceLeavesUsersOut,
  hasEnrollment,
  servedVariations,
  variationLabel,
  weightToPercent
} from 'utils/experiment-enrollment';
import EnrollmentSummary from 'pages/experiments/enrollment-summary';

const EnrollmentPanel = ({ experiment }: { experiment: Experiment }) => {
  const { t } = useTranslation(['form', 'table']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const enrollment = experiment.enrollment;
  const { data, isError } = useQueryFeature({
    params: {
      id: experiment.featureId,
      environmentId: currentEnvironment.id
    },
    enabled: hasEnrollment(enrollment)
  });
  const feature = data?.feature;

  const rule = useMemo(() => {
    if (!hasEnrollment(enrollment) || !feature) return undefined;
    if (!enrollment.ruleId)
      return { missing: false, title: t('targeting.default-rule') };
    const index = feature.rules.findIndex(
      item => item.id === enrollment.ruleId
    );
    if (index < 0) return { missing: true, title: '' };
    return {
      missing: false,
      title: t('table:feature-flags.rule-index', { index: index + 1 })
    };
  }, [enrollment, feature, t]);

  if (!hasEnrollment(enrollment)) return null;

  const variations = feature?.variations ?? experiment.variations;
  const served = servedVariations(enrollment.rolloutStrategy?.variations);
  const percentage = enrollment.rolloutStrategy?.audience?.percentage ?? 0;
  const outsideId =
    enrollment.rolloutStrategy?.audience?.defaultVariation ?? '';
  const missing = isError || rule?.missing === true;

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
      <EnrollmentSummary
        percentage={percentage}
        outsideLabel={variationLabel(variations, outsideId)}
        leavesUsersOut={audienceLeavesUsersOut(percentage)}
        splits={served.map(item => ({
          id: item.variation,
          name: variationLabel(variations, item.variation),
          percent: weightToPercent(item.weight)
        }))}
        targetingPath={
          feature
            ? `/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${feature.id}${PAGE_PATH_FEATURE_TARGETING}`
            : undefined
        }
        footnote={t('experiments.enrollment-copy')}
      />
    </div>
  );
};

export default EnrollmentPanel;
