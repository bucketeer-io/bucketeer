import { describe, expect, it } from 'vitest';
import { HoldoutGroupFeature } from '@types';
import {
  canSubmitHoldoutVariationChoices,
  getUnrecommendedHoldoutVariationChoices,
  sortHoldoutGroupFeatures,
  toHoldoutFlagChoices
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

describe('toHoldoutFlagChoices', () => {
  const flag = (id: string, enabled = true) => ({
    id,
    name: `Flag ${id}`,
    enabled
  });

  it('marks the flags that are targets of the group already', () => {
    expect(
      toHoldoutFlagChoices([flag('a'), flag('b', false)], ['b', 'c'])
    ).toEqual([
      { id: 'a', name: 'Flag a', enabled: true, isTarget: false },
      { id: 'b', name: 'Flag b', enabled: false, isTarget: true }
    ]);
  });

  it('keeps a loaded page that holds targets only, so the list can load the next one', () => {
    const page = [flag('a'), flag('b'), flag('c')];
    const choices = toHoldoutFlagChoices(page, ['a', 'b', 'c']);
    expect(choices).toHaveLength(page.length);
    expect(choices.every(choice => choice.isTarget)).toBe(true);
  });
});
