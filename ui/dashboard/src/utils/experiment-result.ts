import { Experiment, ExperimentResult, GoalResult } from '@types';
import type { GoalResultState } from 'pages/experiment-details/collection-loader/results';

// Whether the experiment is the internal experiment of a holdout group. Its
// variations and its expected split come from the group, and no flag has its
// featureId.
export const isHoldoutExperiment = (experiment: Pick<Experiment, 'kind'>) =>
  experiment.kind === 'HOLDOUT';

// Whether a goal event of the goal has been counted for any variation.
export const hasGoalEvents = (goalResult: GoalResult): boolean =>
  (goalResult.variationResults || []).some(
    ({ experimentCount }) =>
      Number(experimentCount?.userCount) > 0 ||
      Number(experimentCount?.eventCount) > 0
  );

// The number of users the result counts over all variations.
export const getEvaluationUserCount = (
  experimentResult?: ExperimentResult
): number => {
  const total = Number(experimentResult?.totalEvaluationUserCount);
  if (total > 0) return total;
  // Every goal counts the same users, so the first goal has them all.
  return (experimentResult?.goalResults?.[0]?.variationResults || []).reduce(
    (sum, { evaluationCount }) =>
      sum + (Number(evaluationCount?.userCount) || 0),
    0
  );
};

// What the result of a goal shows first. A goal of a holdout group that has
// users and no goal event yet opens on its users: its conversion rate would
// be a row of zeros.
export const getInitialGoalResultState = (
  experiment: Pick<Experiment, 'kind'>,
  goalResult: GoalResult
): GoalResultState =>
  isHoldoutExperiment(experiment) && !hasGoalEvents(goalResult)
    ? {
        tab: 'EVALUATION',
        chartType: 'evaluation-user',
        goalId: goalResult.goalId
      }
    : {
        tab: 'CONVERSION',
        chartType: 'conversion-rate',
        goalId: goalResult.goalId
      };

export interface GoalResultPresentation {
  // Whether the goal shows whether its evidence is enough, and which
  // variation is likely to beat the baseline.
  showVerdict: boolean;
  // Whether the goal is marked as the one that drives the decision.
  showPrimaryBadge: boolean;
  // Whether the goal offers to roll out a variation of the flag.
  canRollout: boolean;
  // Whether the goal says that none of its goal events has been counted.
  showNoGoalEvents: boolean;
}

// What the result of a goal shows around its tables and charts. In an
// experiment of a flag the first goal drives the rollout decision. The
// internal experiment of a holdout group has no flag to roll out and no goal
// that drives a decision: every goal shows its own verdict, and none has the
// rollout. The rollout writes the default strategy, so an experiment bound to
// a rule does not offer it either.
export const getGoalResultPresentation = (
  experiment: Pick<Experiment, 'kind'> &
    Partial<Pick<Experiment, 'enrollment'>>,
  isPrimary: boolean,
  goalResult: GoalResult
): GoalResultPresentation => {
  const isHoldout = isHoldoutExperiment(experiment);
  return {
    showVerdict: isHoldout || isPrimary,
    showPrimaryBadge: isPrimary && !isHoldout,
    canRollout:
      isPrimary && !isHoldout && (experiment.enrollment ?? null) === null,
    showNoGoalEvents: isHoldout && !hasGoalEvents(goalResult)
  };
};

// The key, under `table:results`, of the explanation of the number of users
// of a variation. The users of the internal experiment of a holdout group
// are not the users a flag returned a variation to.
export const getEvaluationUserTooltipKey = (
  experiment: Pick<Experiment, 'kind'>
) =>
  isHoldoutExperiment(experiment)
    ? 'holdout.evaluation-user-tooltip'
    : 'evaluation-user-tooltip';

// The skip reasons of the SRM check, as the calculator writes them
// (pkg/experimentcalculator/experimentcalc: the errSRM* errors of srm.go and
// the reasons set in experiment_calculator.go), with the key of their text.
// Most entries are the whole reason. `insufficient-samples` and
// `small-expected-cell` are followed by numbers (e.g. "... (got 37, need >=
// 100)"), so only their fixed part is listed and the numbers are kept after
// the text.
const SRM_SKIP_REASON_KEYS: { prefix: string; key: string }[] = [
  {
    prefix: 'feature definition not available',
    key: 'table:results.srm.reason.feature-missing'
  },
  {
    prefix: 'could not fetch feature definition',
    key: 'table:results.srm.reason.feature-fetch-failed'
  },
  {
    prefix: 'no goal results available to derive observed traffic split',
    key: 'table:results.srm.reason.no-goal-results'
  },
  {
    prefix: 'feature has no default strategy',
    key: 'table:results.srm.reason.no-default-strategy'
  },
  {
    prefix:
      'feature default strategy is not a rollout (no per-variation weights to test against)',
    key: 'table:results.srm.reason.not-rollout-strategy'
  },
  {
    prefix: 'feature rollout strategy has no variations',
    key: 'table:results.srm.reason.no-rollout-variations'
  },
  {
    prefix: 'all rollout weights are zero',
    key: 'table:results.srm.reason.all-zero-weights'
  },
  {
    prefix:
      'audience default_variation is not one of the rollout variations (cannot compute expected split)',
    key: 'table:results.srm.reason.audience-default-not-in-rollout'
  },
  {
    prefix:
      'total observed users below the minimum required for a reliable chi-square test',
    key: 'table:results.srm.reason.insufficient-samples'
  },
  {
    prefix:
      'smallest expected per-variation count below the chi-square reliability floor',
    key: 'table:results.srm.reason.small-expected-cell'
  },
  {
    prefix: 'fewer than 2 variations with positive expected user counts',
    key: 'table:results.srm.reason.too-few-cells'
  },
  {
    prefix: 'holdout group not available',
    key: 'table:results.srm.reason.holdout-group-missing'
  },
  {
    prefix: 'could not fetch holdout group',
    key: 'table:results.srm.reason.holdout-group-fetch-failed'
  },
  {
    prefix:
      'holdout group assigns users by segment (no expected split to test against)',
    key: 'table:results.srm.reason.holdout-not-hash'
  }
];

export interface SrmSkipReason {
  // The key of the text of the reason. Undefined for a reason that is not
  // listed, which is shown as the calculator wrote it.
  key?: string;
  // What follows the listed part of the reason: its numbers, or the whole
  // reason when it is not listed.
  suffix: string;
}

export const getSrmSkipReason = (skipReason: string): SrmSkipReason => {
  const match = SRM_SKIP_REASON_KEYS.find(({ prefix }) =>
    skipReason.startsWith(prefix)
  );
  if (!match) return { suffix: skipReason };
  return { key: match.key, suffix: skipReason.slice(match.prefix.length) };
};
