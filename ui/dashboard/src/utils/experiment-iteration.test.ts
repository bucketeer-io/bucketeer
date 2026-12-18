import { describe, expect, it } from 'vitest';
import { ExperimentIteration } from '@types';
import { isIterationActive, latestIteration } from './experiment-iteration';

const iteration = (sequence: number, status = 'STOPPED') =>
  ({ sequence, status }) as ExperimentIteration;

describe('latestIteration', () => {
  it('returns the highest sequence', () => {
    expect(
      latestIteration([iteration(2), iteration(3), iteration(1)])?.sequence
    ).toBe(3);
  });

  it('returns undefined without iterations', () => {
    expect(latestIteration(undefined)).toBeUndefined();
  });
});

describe('isIterationActive', () => {
  it('is active while waiting or running', () => {
    expect(isIterationActive(iteration(1, 'RUNNING'))).toBe(true);
    expect(isIterationActive(iteration(1, 'WAITING'))).toBe(true);
    expect(isIterationActive(iteration(1, 'FORCE_STOPPED'))).toBe(false);
  });
});
