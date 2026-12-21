import { FeatureRule, FeatureRuleStrategy, FeatureVariation } from './feature';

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

// What the flag served when an iteration started.
export interface ExperimentFeatureSnapshot {
  variations: FeatureVariation[];
  rules: FeatureRule[];
  defaultStrategy: FeatureRuleStrategy | null;
  samplingSeed: string;
}

export interface ExperimentIteration {
  id: string;
  experimentId: string;
  sequence: number;
  featureVersion: number;
  // Null for iterations of experiments created before iterations existed.
  featureSnapshot: ExperimentFeatureSnapshot | null;
  enrollment: ExperimentEnrollment | null;
  resetSamplingSeed: boolean;
  status: ExperimentStatus;
  startAt: string;
  stopAt: string;
  // "0" until the iteration stops.
  stoppedAt: string;
  createdBy: string;
  createdAt: string;
  updatedAt: string;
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
