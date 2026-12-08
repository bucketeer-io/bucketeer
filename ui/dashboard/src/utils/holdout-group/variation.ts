import { Feature, StrategyType } from '@types';

type FeatureServing = Pick<
  Feature,
  'variations' | 'offVariation' | 'defaultStrategy'
>;

// The variation the add-flags dialog preselects for a flag: the off variation
// of the flag, or else the variation its default strategy serves when that is
// a single one. Undefined when the flag has neither, in which case the
// administrator has to choose.
export const getRecommendedHoldoutVariationId = (
  feature: FeatureServing
): string | undefined => {
  const has = (id?: string) =>
    !!id && feature.variations.some(variation => variation.id === id);

  if (has(feature.offVariation)) return feature.offVariation;
  const { defaultStrategy } = feature;
  if (
    defaultStrategy?.type === StrategyType.FIXED &&
    has(defaultStrategy.fixedStrategy?.variation)
  ) {
    return defaultStrategy.fixedStrategy.variation;
  }
  return undefined;
};
