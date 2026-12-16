import { describe, expect, it } from 'vitest';
import { Feature, HoldoutGroupFeature, StrategyType } from '@types';
import {
  canSubmitHoldoutVariationChoices,
  getHoldoutSelectedFlagState,
  getUnrecommendedHoldoutVariationChoices,
  sortHoldoutGroupFeatures,
  toHoldoutFlagChoices,
  toHoldoutVariationChoices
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

describe('getHoldoutSelectedFlagState', () => {
  const READING = { isFetching: true, isError: false };
  const FAILED = { isFetching: false, isError: true };
  const RETRYING = { isFetching: true, isError: true };
  const READ = { isFetching: false, isError: false };

  it('shows the variations of a flag that is known, whatever its read does', () => {
    [undefined, READING, FAILED, RETRYING, READ].forEach(read =>
      expect(getHoldoutSelectedFlagState(true, read)).toBe('PICKER')
    );
  });

  it('says that a flag the dialog opened with is being read', () => {
    expect(getHoldoutSelectedFlagState(false, READING)).toBe('LOADING');
  });

  it('says that the flag could not be read, so that the row is not left without variations and without a reason', () => {
    expect(getHoldoutSelectedFlagState(false, FAILED)).toBe('FAILED');
  });

  it('says that the flag is being read again after a retry', () => {
    expect(getHoldoutSelectedFlagState(false, RETRYING)).toBe('LOADING');
  });

  it('shows the picker of a flag that was selected in the list, which has no read', () => {
    expect(getHoldoutSelectedFlagState(false)).toBe('PICKER');
  });
});

describe('toHoldoutVariationChoices', () => {
  const flags: Record<
    string,
    Pick<Feature, 'variations' | 'offVariation' | 'defaultStrategy'>
  > = {
    'flag-a': {
      variations: [
        { id: 'var-on', value: 'true', name: 'on' },
        { id: 'var-off', value: 'false', name: 'off' }
      ],
      offVariation: 'var-off',
      defaultStrategy: {
        type: StrategyType.FIXED,
        fixedStrategy: { variation: 'var-on' },
        rolloutStrategy: {
          variations: [],
          audience: { percentage: 0, defaultVariation: '' }
        }
      }
    }
  };
  const getFlag = (id: string) => flags[id];

  it('starts a selected flag with its recommended variation', () => {
    expect(toHoldoutVariationChoices(['flag-a'], {}, getFlag)).toEqual([
      {
        featureId: 'flag-a',
        holdoutVariationId: 'var-off',
        recommendedVariationId: 'var-off'
      }
    ]);
  });

  it('keeps the variation that was chosen for a flag', () => {
    expect(
      toHoldoutVariationChoices(['flag-a'], { 'flag-a': 'var-on' }, getFlag)
    ).toEqual([
      {
        featureId: 'flag-a',
        holdoutVariationId: 'var-on',
        recommendedVariationId: 'var-off'
      }
    ]);
  });

  it('has no variation for a flag that is not loaded yet, so it cannot be submitted', () => {
    const choices = toHoldoutVariationChoices(['flag-b'], {}, getFlag);
    expect(choices).toEqual([
      {
        featureId: 'flag-b',
        holdoutVariationId: '',
        recommendedVariationId: undefined
      }
    ]);
    expect(canSubmitHoldoutVariationChoices(choices, true)).toBe(false);
  });

  it('takes the recommended variation once the flag is loaded', () => {
    // The flag a dialog opens with is selected before it is read: no
    // variation was chosen for it, and an empty choice does not count.
    expect(
      toHoldoutVariationChoices(['flag-a'], { 'flag-a': '' }, getFlag)[0]
        .holdoutVariationId
    ).toBe('var-off');
  });

  it('keeps the order the flags were selected in', () => {
    expect(
      toHoldoutVariationChoices(['flag-b', 'flag-a'], {}, getFlag).map(
        choice => choice.featureId
      )
    ).toEqual(['flag-b', 'flag-a']);
  });

  // A flag ID may be the name of a property that every object inherits.
  const INHERITED_IDS = [
    'constructor',
    'toString',
    'valueOf',
    'hasOwnProperty'
  ];
  const getAnyFlag = () => flags['flag-a'];

  it('starts a flag whose ID every object has as a property with its recommended variation', () => {
    const choices = toHoldoutVariationChoices(INHERITED_IDS, {}, getAnyFlag);
    expect(choices).toEqual(
      INHERITED_IDS.map(featureId => ({
        featureId,
        holdoutVariationId: 'var-off',
        recommendedVariationId: 'var-off'
      }))
    );
    // Nothing differs from the recommendation, so it is submitted as it is,
    // and the request carries the variation of every flag.
    expect(getUnrecommendedHoldoutVariationChoices(choices)).toEqual([]);
    expect(canSubmitHoldoutVariationChoices(choices, false)).toBe(true);
    expect(JSON.parse(JSON.stringify(choices))).toEqual(choices);
  });

  it('keeps the variation that was chosen for such a flag', () => {
    expect(
      toHoldoutVariationChoices(
        ['constructor'],
        { constructor: 'var-on' },
        getAnyFlag
      )[0].holdoutVariationId
    ).toBe('var-on');
  });

  it('has no variation for such a flag while it is not loaded', () => {
    const choices = toHoldoutVariationChoices(
      INHERITED_IDS,
      {},
      () => undefined
    );
    expect(choices.map(choice => choice.holdoutVariationId)).toEqual(
      INHERITED_IDS.map(() => '')
    );
    expect(canSubmitHoldoutVariationChoices(choices, true)).toBe(false);
  });
});
