import { describe, expect, it } from 'vitest';
import { ExperimentIteration } from '@types';
import {
  isIterationActive,
  isPastIteration,
  latestIteration,
  splitRunningExperiments
} from './experiment-iteration';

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

describe('isPastIteration', () => {
  const it2 = (status: string, startAt: string, stoppedAt: string) =>
    ({ sequence: 1, status, startAt, stoppedAt }) as ExperimentIteration;
  it('lists a stopped iteration that ran', () => {
    expect(isPastIteration(it2('FORCE_STOPPED', '100', '200'))).toBe(true);
  });
  it('hides an active iteration', () => {
    expect(isPastIteration(it2('RUNNING', '100', '0'))).toBe(false);
  });
  it('hides an iteration stopped before it started', () => {
    expect(isPastIteration(it2('FORCE_STOPPED', '300', '200'))).toBe(false);
  });
});

describe('splitRunningExperiments', () => {
  const snapshotted = (sequence: number, status = 'FORCE_STOPPED') =>
    ({
      ...iteration(sequence, status),
      featureSnapshot: {}
    }) as ExperimentIteration;

  it('splits by the latest iteration', () => {
    const { active, paused } = splitRunningExperiments(
      [{ id: 'running' }, { id: 'paused' }],
      {
        running: [snapshotted(1), snapshotted(2, 'RUNNING')],
        paused: [snapshotted(1, 'RUNNING'), snapshotted(2)]
      }
    );
    expect(active.map(e => e.id)).toEqual(['running']);
    expect(paused.map(e => e.id)).toEqual(['paused']);
  });

  it('keeps an experiment locked while its iterations are unknown', () => {
    const { active } = splitRunningExperiments([{ id: 'loading' }], {});
    expect(active.map(e => e.id)).toEqual(['loading']);
  });

  it('keeps a stopped iteration without a snapshot locked', () => {
    const { active } = splitRunningExperiments([{ id: 'legacy' }], {
      legacy: [iteration(1, 'FORCE_STOPPED')]
    });
    expect(active.map(e => e.id)).toEqual(['legacy']);
  });
});
