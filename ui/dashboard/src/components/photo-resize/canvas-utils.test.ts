import { describe, expect, it } from 'vitest';
import { fitWithin } from './canvas-utils';

describe('fitWithin', () => {
  it('scales a large square down to the max size', () => {
    expect(fitWithin(3024, 3024, 256)).toEqual({ width: 256, height: 256 });
  });

  it('keeps the aspect ratio of a non-square image', () => {
    expect(fitWithin(1000, 500, 256)).toEqual({ width: 256, height: 128 });
    expect(fitWithin(500, 1000, 256)).toEqual({ width: 128, height: 256 });
  });

  it('does not enlarge an image already within the max size', () => {
    expect(fitWithin(120, 80, 256)).toEqual({ width: 120, height: 80 });
    expect(fitWithin(256, 256, 256)).toEqual({ width: 256, height: 256 });
  });

  it('never returns a zero dimension', () => {
    expect(fitWithin(10000, 1, 256)).toEqual({ width: 256, height: 1 });
  });
});
