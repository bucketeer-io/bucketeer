import { FeatureVariation } from './feature';

// Copied from the flag when the experiment is created. `ruleId` is empty when
// the experiment is bound to the default strategy. Weights are thousandths:
// 100000 is 100%. A null enrollment counts every evaluation of the flag version.
export interface ExperimentEnrollment {
  ruleId: string;
  samplingSeed: string;
  rolloutStrategy: {
    variations: {
      variation: string;
      weight: number;
    }[];
    audience?: {
      percentage: number;
      defaultVariation: string;
    };
  };
}

export type ExperimentStatus =
  'WAITING' | 'RUNNING' | 'STOPPED' | 'FORCE_STOPPED' | 'NOT_STARTED';

// HOLDOUT is an internal experiment that measures a holdout group.
// Its featureId is the holdout group ID, not a feature flag ID.
export type ExperimentKind = 'KIND_EXPERIMENT' | 'HOLDOUT';

export interface Experiment {
  id: string;
  goalId: string;
  featureId: string;
  featureVersion: number;
  variations: FeatureVariation[];
  startAt: string;
  stopAt: string;
  stopped: boolean;
  stoppedAt: string;
  createdAt: string;
  updatedAt: string;
  deleted: boolean;
  goalIds: string[];
  name: string;
  description: string;
  baseVariationId: string;
  status: ExperimentStatus;
  maintainer: string;
  archived: boolean;
  goals: {
    id: string;
    name: string;
  }[];
  kind: ExperimentKind;
  enrollment: ExperimentEnrollment | null;
}

export interface ExperimentCollection {
  experiments: Array<Experiment>;
  cursor: string;
  totalCount: string;
  summary: {
    totalWaitingCount: string;
    totalRunningCount: string;
    totalStoppedCount: string;
  };
}
