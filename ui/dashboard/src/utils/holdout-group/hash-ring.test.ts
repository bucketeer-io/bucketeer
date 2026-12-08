import { describe, expect, it } from 'vitest';
import { getHoldoutHashRingRanges } from './hash-ring';

describe('getHoldoutHashRingRanges', () => {
  it('places the comparison range directly after the holdout', () => {
    expect(getHoldoutHashRingRanges(10, 5)).toEqual({
      holdout: [{ from: 10, to: 15 }],
      comparison: [{ from: 15, to: 20 }]
    });
  });

  it('continues a holdout that passes 100 from 0', () => {
    expect(getHoldoutHashRingRanges(97, 5)).toEqual({
      holdout: [
        { from: 97, to: 100 },
        { from: 0, to: 2 }
      ],
      comparison: [{ from: 2, to: 7 }]
    });
  });

  it('continues a comparison range that passes 100 from 0', () => {
    expect(getHoldoutHashRingRanges(92, 5)).toEqual({
      holdout: [{ from: 92, to: 97 }],
      comparison: [
        { from: 97, to: 100 },
        { from: 0, to: 2 }
      ]
    });
  });

  it('starts the comparison range at 0 when the holdout ends at 100', () => {
    expect(getHoldoutHashRingRanges(95, 5)).toEqual({
      holdout: [{ from: 95, to: 100 }],
      comparison: [{ from: 0, to: 5 }]
    });
  });

  it('covers the whole ring at the maximum percentage', () => {
    expect(getHoldoutHashRingRanges(0, 50)).toEqual({
      holdout: [{ from: 0, to: 50 }],
      comparison: [{ from: 50, to: 100 }]
    });
  });

  it('rounds to the precision of the percentage', () => {
    expect(getHoldoutHashRingRanges(12.3456789, 0.1)).toEqual({
      holdout: [{ from: 12.346, to: 12.446 }],
      comparison: [{ from: 12.446, to: 12.546 }]
    });
  });
});
