import { describe, expect, it } from 'vitest';
import { HoldoutGroupFeature } from '@types';
import {
  canSubmitHoldoutVariationChoices,
  getUnrecommendedHoldoutVariationChoices,
  sortHoldoutGroupFeatures
} from './features';

const target = (featureId: string, addedAt: string): HoldoutGroupFeature => ({
  id: `row-${featureId}`,
  holdoutGroupId: 'group-1',
  featureId,
  environmentId: 'env-1',
  holdoutVariationId: 'var-off',
  addedAt,
  removedAt: '0'
});

describe('sortHoldoutGroupFeatures', () => {
  it('lists the flag added last first and flags added together by ID', () => {
    expect(
      sortHoldoutGroupFeatures([
        target('flag-b', '100'),
        target('flag-c', '300'),
        target('flag-a', '100')
      ]).map(feature => feature.featureId)
    ).toEqual(['flag-c', 'flag-a', 'flag-b']);
  });

  it('does not change the list it is given', () => {
    const features = [target('flag-b', '100'), target('flag-a', '200')];
    sortHoldoutGroupFeatures(features);
    expect(features.map(feature => feature.featureId)).toEqual([
      'flag-b',
      'flag-a'
    ]);
    expect(sortHoldoutGroupFeatures(undefined)).toEqual([]);
  });
});

describe('holdout variation choices', () => {
  const recommended = {
    featureId: 'flag-a',
    holdoutVariationId: 'var-off',
    recommendedVariationId: 'var-off'
  };
  const other = {
    featureId: 'flag-b',
    holdoutVariationId: 'var-on',
    recommendedVariationId: 'var-off'
  };
  const withoutRecommendation = {
    featureId: 'flag-c',
    holdoutVariationId: 'var-on'
  };
  const unchosen = { featureId: 'flag-d', holdoutVariationId: '' };

  it('needs no confirmation for the recommended variation', () => {
    expect(getUnrecommendedHoldoutVariationChoices([recommended])).toEqual([]);
    expect(canSubmitHoldoutVariationChoices([recommended], false)).toBe(true);
  });

  it('needs a confirmation for any other variation', () => {
    expect(
      getUnrecommendedHoldoutVariationChoices([recommended, other])
    ).toEqual([other]);
    expect(canSubmitHoldoutVariationChoices([recommended, other], false)).toBe(
      false
    );
    expect(canSubmitHoldoutVariationChoices([recommended, other], true)).toBe(
      true
    );
  });

  it('needs a confirmation for a flag that has no recommended variation', () => {
    expect(
      getUnrecommendedHoldoutVariationChoices([withoutRecommendation])
    ).toEqual([withoutRecommendation]);
    expect(
      canSubmitHoldoutVariationChoices([withoutRecommendation], false)
    ).toBe(false);
  });

  it('cannot be submitted without a flag or without a variation', () => {
    expect(canSubmitHoldoutVariationChoices([], true)).toBe(false);
    expect(
      canSubmitHoldoutVariationChoices([recommended, unchosen], true)
    ).toBe(false);
  });
});
