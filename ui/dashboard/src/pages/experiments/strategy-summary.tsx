import { Trans } from 'react-i18next';
import { FeatureRuleStrategy, FeatureVariation, StrategyType } from '@types';
import {
  audienceLeavesUsersOut,
  servedVariations,
  variationIndex,
  variationLabel,
  weightToPercent
} from 'utils/experiment-enrollment';
import { FlagVariationPolygon } from 'pages/feature-flags/collection-layout/elements';

export const VariationName = ({
  variations,
  id,
  suffix
}: {
  variations: FeatureVariation[];
  id: string;
  suffix?: string;
}) => (
  <span className="whitespace-nowrap">
    <FlagVariationPolygon
      index={variationIndex(variations, id)}
      className="!inline-block size-[9px] min-w-[9px] mr-1.5 align-middle"
    />
    {variationLabel(variations, id)}
    {suffix}
  </span>
);

// What a strategy of the flag serves, in one line.
export const StrategySummary = ({
  variations,
  strategy
}: {
  variations: FeatureVariation[];
  strategy: FeatureRuleStrategy | undefined;
}) => {
  if (strategy?.type !== StrategyType.ROLLOUT) {
    return (
      <VariationName
        variations={variations}
        id={strategy?.fixedStrategy?.variation ?? ''}
      />
    );
  }
  const rollout = strategy.rolloutStrategy;
  const split = (
    <>
      {servedVariations(rollout?.variations).map((item, index) => (
        <span key={item.variation}>
          {index > 0 && ' · '}
          <VariationName
            variations={variations}
            id={item.variation}
            suffix={` ${weightToPercent(item.weight)}%`}
          />
        </span>
      ))}
    </>
  );
  const percentage = Number(rollout?.audience?.percentage ?? 0);
  if (!audienceLeavesUsersOut(percentage)) return split;
  return (
    <Trans
      i18nKey="form:experiments.split-of-audience"
      values={{ percentage }}
      components={{ split }}
    />
  );
};
