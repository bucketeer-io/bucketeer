import { describe, expect, it } from 'vitest';
import { getHoldoutGroupComparison } from './measurement';

describe('getHoldoutGroupComparison', () => {
  it('compares a group by percentage with a range of the same size', () => {
    expect(getHoldoutGroupComparison('HASH')).toBe('MATCHED_RANGE');
  });

  it('compares a group by user segment with all other users', () => {
    expect(getHoldoutGroupComparison('SEGMENT')).toBe('ALL_OTHER_USERS');
  });
});
