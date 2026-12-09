import { useMemo } from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'i18n';
import {
  ExperimentEnrollment,
  FeatureRuleStrategy,
  FeatureVariation,
  StrategyType
} from '@types';
import {
  EnrollmentRolloutForm,
  initialEnrollmentRollout,
  rolloutToForm
} from 'utils/experiment-enrollment';
import { IconPercentage } from '@icons';
import Strategy from 'pages/feature-flag-details/targeting/segment-rule/strategy';
import { VariationOption } from 'pages/feature-flag-details/targeting/segment-rule/variation';
import VariationLabel from 'elements/variation-label';
import { EnrollmentEditorValue } from './form-schema';

export const ENROLLMENT_FIELD = 'enrollment';

export const editorValue = (
  rolloutStrategy: EnrollmentRolloutForm
): EnrollmentEditorValue => ({
  type: StrategyType.ROLLOUT,
  currentOption: StrategyType.ROLLOUT,
  rolloutStrategy
});

export const initialEditorValue = (
  variations: FeatureVariation[],
  strategy: FeatureRuleStrategy | undefined
) =>
  editorValue(
    initialEnrollmentRollout(
      variations.map(variation => variation.id),
      strategy
    )
  );

export const experimentEditorValue = (
  variations: FeatureVariation[],
  rollout: ExperimentEnrollment['rolloutStrategy'] | undefined
) =>
  editorValue(
    rolloutToForm(
      variations.map(variation => variation.id),
      rollout
    )
  );

// The rollout controls of the targeting page, without the choice between one
// variation and a split.
const EnrollmentRolloutEditor = ({
  variations,
  isDisabled
}: {
  variations: FeatureVariation[];
  isDisabled?: boolean;
}) => {
  const { t } = useTranslation(['form']);
  const { control } = useFormContext();
  const rollout = useWatch({
    control,
    name: `${ENROLLMENT_FIELD}.rolloutStrategy`
  }) as EnrollmentRolloutForm | undefined;

  const variationOptions: VariationOption[] = useMemo(
    () => [
      ...variations.map((item, index) => ({
        label: <VariationLabel label={item.name || item.value} index={index} />,
        value: item.id,
        type: StrategyType.FIXED,
        variationValue: item.value
      })),
      {
        label: t('manual-percentage'),
        value: StrategyType.ROLLOUT,
        type: StrategyType.ROLLOUT,
        icon: IconPercentage
      }
    ],
    [variations, t]
  );

  const percentageValueCount =
    rollout?.variations?.filter(item => Number(item.weight) > 0).length ?? 0;

  return (
    <div className="-mx-2">
      <Strategy
        rootName={ENROLLMENT_FIELD}
        strategyName="rolloutStrategy"
        variationOptions={variationOptions}
        percentageValueCount={percentageValueCount}
        isDisabled={isDisabled}
        showServe={false}
        handleSelectStrategy={() => {}}
      />
    </div>
  );
};

export default EnrollmentRolloutEditor;
