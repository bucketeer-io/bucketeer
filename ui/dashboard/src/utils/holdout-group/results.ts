import {
  Experiment,
  ExperimentResult,
  HoldoutGroup,
  HoldoutGroupAssignmentType,
  HoldoutGroupFeature
} from '@types';
import { getEvaluationUserCount, hasGoalEvents } from 'utils/experiment-result';
import {
  getHoldoutGroupComparison,
  HoldoutGroupComparison
} from './measurement';

const NO_TIMESTAMP = '0';

const hasTimestamp = (value?: string) => !!value && value !== NO_TIMESTAMP;

// The IDs of the two variations of an internal experiment.
export const IN_HOLDOUT_VARIATION_ID = 'in_holdout';
export const NOT_IN_HOLDOUT_VARIATION_ID = 'not_in_holdout';

// WHOLE_PERIOD: the result of `experimentId`, measured from the start of the
// group.
// ANALYSIS_PERIOD: the result of `analysisExperimentId`, measured from the
// start of the analysis period.
export type HoldoutGroupResultPeriod = 'WHOLE_PERIOD' | 'ANALYSIS_PERIOD';

export interface HoldoutGroupResult {
  period: HoldoutGroupResultPeriod;
  // The internal experiment the result is read from.
  experimentId: string;
}

// NOT_MEASURED: the group has no goals. It is analyzed externally.
// NOT_STARTED: the group has goals and has not started. Its internal
// experiments are created when it starts.
// NO_EXPERIMENT: the group has goals, has started, and has no internal
// experiment.
// MEASURED: the group has at least one internal experiment.
export type HoldoutGroupResultsState =
  'NOT_MEASURED' | 'NOT_STARTED' | 'NO_EXPERIMENT' | 'MEASURED';

export interface HoldoutGroupResults {
  state: HoldoutGroupResultsState;
  // The results the tab reads, the whole period first. Empty unless the
  // state is MEASURED.
  results: HoldoutGroupResult[];
  // The period of a measured group that has no result of its own.
  // WHOLE_PERIOD: the measurement began during the analysis period.
  // ANALYSIS_PERIOD: the analysis period began, and it has no internal
  // experiment.
  missingPeriod?: HoldoutGroupResultPeriod;
}

type MeasuredGroup = Pick<
  HoldoutGroup,
  | 'status'
  | 'goalIds'
  | 'experimentId'
  | 'analysisExperimentId'
  | 'analysisStartedAt'
>;

// Which results the tab shows for a group. A group without goals has none,
// whatever else it carries, so nothing is read for it.
export const getHoldoutGroupResults = (
  group: MeasuredGroup
): HoldoutGroupResults => {
  if (!group.goalIds?.length) return { state: 'NOT_MEASURED', results: [] };

  const results: HoldoutGroupResult[] = [];
  if (group.experimentId) {
    results.push({ period: 'WHOLE_PERIOD', experimentId: group.experimentId });
  }
  if (group.analysisExperimentId) {
    results.push({
      period: 'ANALYSIS_PERIOD',
      experimentId: group.analysisExperimentId
    });
  }
  if (!results.length) {
    return {
      state: group.status === 'WAITING' ? 'NOT_STARTED' : 'NO_EXPERIMENT',
      results
    };
  }

  let missingPeriod: HoldoutGroupResultPeriod | undefined;
  if (!group.experimentId) missingPeriod = 'WHOLE_PERIOD';
  else if (
    !group.analysisExperimentId &&
    hasTimestamp(group.analysisStartedAt)
  ) {
    missingPeriod = 'ANALYSIS_PERIOD';
  }
  return { state: 'MEASURED', results, missingPeriod };
};

export interface HoldoutGroupResultWindow {
  // Epoch seconds. The window of the internal experiment.
  startAt: string;
  stopAt: string;
  // Epoch seconds. When the period of the group the result is for began: the
  // start of the group for WHOLE_PERIOD, the start of its analysis period for
  // ANALYSIS_PERIOD.
  periodStartAt: string;
  // Whether the result begins after its period did. Its internal experiment
  // was created later, and the result holds nothing from before.
  startedLate: boolean;
  // Whether the result is still measured, so `stopAt` is the scheduled stop.
  isOpen: boolean;
}

// The window a result covers. It is the window of the internal experiment,
// which can begin later than the period of the group.
export const getHoldoutGroupResultWindow = (
  period: HoldoutGroupResultPeriod,
  group: Pick<HoldoutGroup, 'startAt' | 'analysisStartedAt'>,
  experiment: Pick<Experiment, 'startAt' | 'stopAt' | 'status'>
): HoldoutGroupResultWindow => {
  const periodStartAt =
    period === 'WHOLE_PERIOD' ? group.startAt : group.analysisStartedAt;
  return {
    startAt: experiment.startAt,
    stopAt: experiment.stopAt,
    periodStartAt,
    startedLate:
      hasTimestamp(periodStartAt) &&
      Number(experiment.startAt) > Number(periodStartAt),
    isOpen: experiment.status === 'RUNNING'
  };
};

// IN_HOLDOUT: the users the group holds out.
// MATCHED_RANGE and ALL_OTHER_USERS: the users they are compared with.
export type HoldoutVariationLabel = 'IN_HOLDOUT' | HoldoutGroupComparison;

// What a variation of an internal experiment stands for in the group.
// Undefined for an ID that is not one of the two variations.
export const getHoldoutVariationLabel = (
  variationId: string,
  assignmentType: HoldoutGroupAssignmentType
): HoldoutVariationLabel | undefined => {
  if (variationId === IN_HOLDOUT_VARIATION_ID) return 'IN_HOLDOUT';
  if (variationId === NOT_IN_HOLDOUT_VARIATION_ID) {
    return getHoldoutGroupComparison(assignmentType);
  }
  return undefined;
};

// The internal experiment with its variations named after what they stand
// for in the group. The result components label a variation with its name.
export const withHoldoutVariationLabels = (
  experiment: Experiment,
  assignmentType: HoldoutGroupAssignmentType,
  getText: (label: HoldoutVariationLabel) => string
): Experiment => ({
  ...experiment,
  variations: (experiment.variations || []).map(variation => {
    const label = getHoldoutVariationLabel(variation.id, assignmentType);
    return label ? { ...variation, name: getText(label) } : variation;
  })
});

// NOT_CALCULATED: no result is stored for the internal experiment yet.
// NO_USERS: the result counts no user.
// NO_GOAL_EVENTS: the result counts users and no goal event.
// HAS_GOAL_EVENTS: the result counts users and goal events.
export type HoldoutGroupResultDataState =
  'NOT_CALCULATED' | 'NO_USERS' | 'NO_GOAL_EVENTS' | 'HAS_GOAL_EVENTS';

export const getHoldoutGroupResultDataState = (
  experimentResult?: ExperimentResult
): HoldoutGroupResultDataState => {
  if (!experimentResult) return 'NOT_CALCULATED';
  if (!getEvaluationUserCount(experimentResult)) return 'NO_USERS';
  return (experimentResult.goalResults || []).some(hasGoalEvents)
    ? 'HAS_GOAL_EVENTS'
    : 'NO_GOAL_EVENTS';
};

export type HoldoutGroupResultView =
  'LOADING' | 'ERROR' | HoldoutGroupResultDataState;

interface RequestState {
  isLoading: boolean;
  isError: boolean;
}

// What the tab shows for one result, from the state of its two requests.
// A result that is not stored yet is not an error: the calculator has not
// stored one for the internal experiment.
export const getHoldoutGroupResultView = ({
  experiment,
  result,
  isResultNotFound,
  experimentResult
}: {
  experiment: RequestState;
  result: RequestState;
  // Whether the request of the result failed because no result is stored.
  isResultNotFound: boolean;
  experimentResult?: ExperimentResult;
}): HoldoutGroupResultView => {
  if (experiment.isError) return 'ERROR';
  if (experiment.isLoading || result.isLoading) return 'LOADING';
  if (result.isError) return isResultNotFound ? 'NOT_CALCULATED' : 'ERROR';
  return getHoldoutGroupResultDataState(experimentResult);
};

// Whether the web API answered that what was asked for does not exist.
export const isNotFoundError = (error: unknown): boolean =>
  (error as { response?: { status?: number } } | null)?.response?.status ===
  404;

// Whether a target flag was added after the group started. Held-out users
// got the flag until then, so it contributes less to the result.
export const isHoldoutGroupFeatureAddedLate = (
  feature: Pick<HoldoutGroupFeature, 'addedAt'>,
  group: Pick<HoldoutGroup, 'status' | 'startAt'>
): boolean =>
  group.status !== 'WAITING' && Number(feature.addedAt) > Number(group.startAt);
