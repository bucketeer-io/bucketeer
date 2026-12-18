import { ExperimentIteration } from '@types';

export function latestIteration(
  iterations: ExperimentIteration[] | undefined
): ExperimentIteration | undefined {
  return (iterations ?? []).reduce<ExperimentIteration | undefined>(
    (latest, item) =>
      !latest || item.sequence > latest.sequence ? item : latest,
    undefined
  );
}

export function isIterationActive(iteration?: ExperimentIteration): boolean {
  return iteration?.status === 'RUNNING' || iteration?.status === 'WAITING';
}

// An experiment stopped while waiting leaves an iteration that never ran.
export function isPastIteration(iteration: ExperimentIteration): boolean {
  if (isIterationActive(iteration)) return false;
  return Number(iteration.stoppedAt) > Number(iteration.startAt);
}

// A running experiment between iterations no longer locks its flag, but one
// whose iterations are unknown or whose stopped iteration has no snapshot does.
export function splitRunningExperiments<T extends { id: string }>(
  running: T[],
  iterationsById: Record<string, ExperimentIteration[] | undefined>
): { active: T[]; paused: T[] } {
  const active: T[] = [];
  const paused: T[] = [];
  running.forEach(experiment => {
    const latest = latestIteration(iterationsById[experiment.id]);
    if (latest && !isIterationActive(latest) && latest.featureSnapshot)
      paused.push(experiment);
    else active.push(experiment);
  });
  return { active, paused };
}
