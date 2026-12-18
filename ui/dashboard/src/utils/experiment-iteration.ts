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
