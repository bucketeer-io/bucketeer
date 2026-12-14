import { getCurrentEnvironment, useAuth } from 'auth';
import {
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES,
  PAGE_PATH_GOALS
} from 'constants/routing';
import { useTranslation } from 'i18n';
import { Experiment, Feature } from '@types';
import {
  audienceLeavesUsersOut,
  EnrollmentRolloutForm,
  hasEnrollment,
  servedVariations,
  storedAudiencePercentage,
  variationIndex,
  variationLabel,
  weightToPercent
} from 'utils/experiment-enrollment';
import EnrollmentPreview, {
  formatPeriod
} from 'pages/create-experiment/enrollment-preview';
import { useBoundRule } from './enrollment-panel';

export type PreviewOverrides = {
  name?: string;
  description?: string;
  startAt?: string;
  stopAt?: string;
  rollout?: EnrollmentRolloutForm;
};

const storedRollout = (
  experiment: Experiment
): EnrollmentRolloutForm | undefined => {
  const strategy = experiment.enrollment?.rolloutStrategy;
  if (!strategy) return undefined;
  return {
    variations: (strategy.variations ?? []).map(item => ({
      variation: item.variation,
      weight: weightToPercent(Number(item.weight))
    })),
    audience: {
      percentage: storedAudiencePercentage(strategy),
      defaultVariation: strategy.audience?.defaultVariation ?? ''
    }
  };
};

const ExperimentPreview = ({
  experiment,
  feature,
  getGoalName,
  overrides = {}
}: {
  experiment: Experiment;
  feature?: Feature;
  getGoalName: (id: string) => string;
  overrides?: PreviewOverrides;
}) => {
  const { t } = useTranslation(['form']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const rule = useBoundRule(experiment, feature);

  const isWaiting = experiment.status === 'WAITING';
  const variations = isWaiting
    ? (feature?.variations ?? experiment.variations)
    : experiment.variations?.length
      ? experiment.variations
      : feature?.variations;
  const rollout = overrides.rollout ?? storedRollout(experiment);
  const enrolled = hasEnrollment(experiment.enrollment) && rollout;
  const percentage = Number(rollout?.audience.percentage ?? 0);

  const splits = enrolled
    ? servedVariations(rollout.variations).map(item => ({
        id: item.variation,
        name: variationLabel(variations, item.variation),
        colorIndex: variationIndex(variations, item.variation),
        percent: Number(item.weight)
      }))
    : (variations ?? []).map((variation, index) => ({
        id: variation.id,
        name: variation.name || variation.value,
        colorIndex: index
      }));

  return (
    <EnrollmentPreview
      name={overrides.name ?? experiment.name}
      description={overrides.description ?? experiment.description}
      featureName={feature?.name || experiment.featureId}
      featurePath={`/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${experiment.featureId}${PAGE_PATH_FEATURE_TARGETING}`}
      audience={
        enrolled
          ? {
              ruleTitle: rule?.missing
                ? t('experiments.rule-missing')
                : (rule?.title ?? ''),
              isDefault: rule?.isDefault ?? false,
              percentage,
              outsideLabel: variationLabel(
                [...(variations ?? []), ...(feature?.variations ?? [])],
                rollout.audience.defaultVariation
              ),
              leavesUsersOut: audienceLeavesUsersOut(percentage)
            }
          : undefined
      }
      splits={splits}
      baselineId={experiment.baseVariationId}
      goals={(experiment.goalIds ?? []).map(id => ({
        id,
        name: getGoalName(id),
        path: `/${currentEnvironment.urlCode}${PAGE_PATH_GOALS}/${id}`
      }))}
      period={formatPeriod(
        overrides.startAt ?? experiment.startAt,
        overrides.stopAt ?? experiment.stopAt
      )}
    />
  );
};

export default ExperimentPreview;
