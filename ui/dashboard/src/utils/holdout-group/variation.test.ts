import { describe, expect, it } from 'vitest';
import { Feature, StrategyType } from '@types';
import { getRecommendedHoldoutVariationId } from './variation';

const variations = [
  { id: 'var-on', value: 'true', name: 'on' },
  { id: 'var-off', value: 'false', name: 'off' }
];

const feature = (
  overrides: Partial<Pick<Feature, 'offVariation' | 'defaultStrategy'>>
): Pick<Feature, 'variations' | 'offVariation' | 'defaultStrategy'> => ({
  variations,
  offVariation: '',
  defaultStrategy: {
    type: StrategyType.ROLLOUT,
    fixedStrategy: { variation: '' },
    rolloutStrategy: {
      variations: [],
      audience: { percentage: 0, defaultVariation: '' }
    }
  },
  ...overrides
});

const fixed = (variation: string): Feature['defaultStrategy'] => ({
  type: StrategyType.FIXED,
  fixedStrategy: { variation },
  rolloutStrategy: {
    variations: [],
    audience: { percentage: 0, defaultVariation: '' }
  }
});

describe('getRecommendedHoldoutVariationId', () => {
  it('recommends the off variation', () => {
    expect(
      getRecommendedHoldoutVariationId(
        feature({ offVariation: 'var-off', defaultStrategy: fixed('var-on') })
      )
    ).toBe('var-off');
  });

  it('recommends the variation of a fixed default strategy when there is no off variation', () => {
    expect(
      getRecommendedHoldoutVariationId(
        feature({ defaultStrategy: fixed('var-on') })
      )
    ).toBe('var-on');
  });

  it('recommends nothing when the default strategy is a rollout and there is no off variation', () => {
    expect(getRecommendedHoldoutVariationId(feature({}))).toBeUndefined();
  });

  it('ignores an off variation that is not on the flag', () => {
    expect(
      getRecommendedHoldoutVariationId(
        feature({ offVariation: 'var-gone', defaultStrategy: fixed('var-on') })
      )
    ).toBe('var-on');
    expect(
      getRecommendedHoldoutVariationId(feature({ offVariation: 'var-gone' }))
    ).toBeUndefined();
  });
});
