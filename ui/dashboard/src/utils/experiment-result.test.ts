import enTable from '@locales/en/table.json';
import jaTable from '@locales/ja/table.json';
import { describe, expect, it } from 'vitest';
import {
  Experiment,
  ExperimentResult,
  GoalResult,
  VariationResult
} from '@types';
import {
  getEvaluationUserCount,
  getEvaluationUserTooltipKey,
  getGoalResultPresentation,
  getInitialGoalResultState,
  getSrmSkipReason,
  hasGoalEvents,
  isHoldoutExperiment
} from './experiment-result';

const variationResult = (users: number, goalUsers: number, goalEvents = 0) =>
  ({
    evaluationCount: { userCount: String(users) },
    experimentCount: {
      userCount: String(goalUsers),
      eventCount: String(goalEvents)
    }
  }) as VariationResult;

const goalResult = (...variationResults: VariationResult[]) =>
  ({ goalId: 'goal-1', variationResults }) as GoalResult;

type Tree = { [key: string]: string | Tree };

// The text of a key such as `table:results.srm.reason.x` in a locale file.
const textOf = (table: Tree, key: string) =>
  key
    .replace(/^table:/, '')
    .split('.')
    .reduce<string | Tree | undefined>(
      (node, part) => (typeof node === 'object' ? node[part] : undefined),
      table
    );

describe('isHoldoutExperiment', () => {
  it('is true for the internal experiment of a holdout group', () => {
    expect(isHoldoutExperiment({ kind: 'HOLDOUT' })).toBe(true);
  });

  it('is false for an experiment of a flag', () => {
    expect(isHoldoutExperiment({ kind: 'KIND_EXPERIMENT' })).toBe(false);
  });
});

describe('hasGoalEvents', () => {
  it('is false when no variation has a goal user or a goal event', () => {
    expect(
      hasGoalEvents(goalResult(variationResult(50, 0), variationResult(52, 0)))
    ).toBe(false);
  });

  it('is true when one variation has a goal user', () => {
    expect(
      hasGoalEvents(goalResult(variationResult(50, 0), variationResult(52, 1)))
    ).toBe(true);
  });

  it('is true when one variation has a goal event', () => {
    expect(
      hasGoalEvents(
        goalResult(variationResult(50, 0, 3), variationResult(52, 0))
      )
    ).toBe(true);
  });

  it('is false for a goal without variation results', () => {
    expect(hasGoalEvents({ goalId: 'goal-1' } as GoalResult)).toBe(false);
    expect(hasGoalEvents(goalResult())).toBe(false);
  });
});

describe('getEvaluationUserCount', () => {
  it('is zero without a result', () => {
    expect(getEvaluationUserCount(undefined)).toBe(0);
  });

  it('is the total of the result', () => {
    expect(
      getEvaluationUserCount({
        totalEvaluationUserCount: '204',
        goalResults: []
      } as unknown as ExperimentResult)
    ).toBe(204);
  });

  it('is the sum over the variations of the first goal without a total', () => {
    expect(
      getEvaluationUserCount({
        totalEvaluationUserCount: '0',
        goalResults: [
          goalResult(variationResult(50, 0), variationResult(52, 0)),
          goalResult(variationResult(50, 0), variationResult(52, 0))
        ]
      } as ExperimentResult)
    ).toBe(102);
  });
});

describe('getInitialGoalResultState', () => {
  const withoutEvents = goalResult(
    variationResult(50, 0),
    variationResult(52, 0)
  );
  const withEvents = goalResult(variationResult(50, 4), variationResult(52, 6));

  it('opens a holdout goal without goal events on its users', () => {
    expect(
      getInitialGoalResultState({ kind: 'HOLDOUT' }, withoutEvents)
    ).toEqual({
      tab: 'EVALUATION',
      chartType: 'evaluation-user',
      goalId: 'goal-1'
    });
  });

  it('opens a holdout goal with goal events on its conversion rate', () => {
    expect(getInitialGoalResultState({ kind: 'HOLDOUT' }, withEvents)).toEqual({
      tab: 'CONVERSION',
      chartType: 'conversion-rate',
      goalId: 'goal-1'
    });
  });

  it('opens a goal of an experiment of a flag on its conversion rate', () => {
    [withoutEvents, withEvents].forEach(result =>
      expect(
        getInitialGoalResultState({ kind: 'KIND_EXPERIMENT' }, result)
      ).toEqual({
        tab: 'CONVERSION',
        chartType: 'conversion-rate',
        goalId: 'goal-1'
      })
    );
  });
});

describe('getGoalResultPresentation', () => {
  const withoutEvents = goalResult(
    variationResult(50, 0),
    variationResult(52, 0)
  );
  const withEvents = goalResult(variationResult(50, 4), variationResult(52, 6));

  it('gives every goal of a holdout group its verdict and none the rollout', () => {
    [true, false].forEach(isPrimary =>
      expect(
        getGoalResultPresentation({ kind: 'HOLDOUT' }, isPrimary, withEvents)
      ).toEqual({
        showVerdict: true,
        showPrimaryBadge: false,
        canRollout: false,
        showNoGoalEvents: false
      })
    );
  });

  it('says that a goal of a holdout group has no goal events yet', () => {
    expect(
      getGoalResultPresentation({ kind: 'HOLDOUT' }, true, withoutEvents)
        .showNoGoalEvents
    ).toBe(true);
  });

  it('keeps the verdict and the rollout on the first goal of an experiment of a flag', () => {
    expect(
      getGoalResultPresentation({ kind: 'KIND_EXPERIMENT' }, true, withEvents)
    ).toEqual({
      showVerdict: true,
      showPrimaryBadge: true,
      canRollout: true,
      showNoGoalEvents: false
    });
    expect(
      getGoalResultPresentation(
        { kind: 'KIND_EXPERIMENT' },
        false,
        withoutEvents
      )
    ).toEqual({
      showVerdict: false,
      showPrimaryBadge: false,
      canRollout: false,
      showNoGoalEvents: false
    });
  });
});

describe('getGoalResultPresentation of a rule-bound experiment', () => {
  it('does not offer the rollout, which writes the default strategy', () => {
    expect(
      getGoalResultPresentation(
        {
          kind: 'KIND_EXPERIMENT',
          enrollment: {
            ruleId: 'rule-jp',
            samplingSeed: 'seed',
            rolloutStrategy: { variations: [] }
          }
        } as unknown as Experiment,
        true,
        goalResult(variationResult(50, 4), variationResult(52, 6))
      ).canRollout
    ).toBe(false);
  });
});

describe('getEvaluationUserTooltipKey', () => {
  it('explains the users of a holdout group by its target flags', () => {
    expect(getEvaluationUserTooltipKey({ kind: 'HOLDOUT' })).toBe(
      'holdout.evaluation-user-tooltip'
    );
  });

  it('keeps the explanation of an experiment of a flag', () => {
    expect(getEvaluationUserTooltipKey({ kind: 'KIND_EXPERIMENT' })).toBe(
      'evaluation-user-tooltip'
    );
  });

  it('has both explanations in both locales', () => {
    (['HOLDOUT', 'KIND_EXPERIMENT'] as const).forEach(kind =>
      [enTable, jaTable].forEach(table =>
        expect(
          typeof textOf(
            table,
            `results.${getEvaluationUserTooltipKey({ kind })}`
          )
        ).toBe('string')
      )
    );
  });
});

describe('getSrmSkipReason', () => {
  // The reasons as the calculator writes them.
  const reasons: [reason: string, key: string, suffix: string][] = [
    [
      'holdout group assigns users by segment (no expected split to test against)',
      'table:results.srm.reason.holdout-not-hash',
      ''
    ],
    [
      'holdout group not available',
      'table:results.srm.reason.holdout-group-missing',
      ''
    ],
    [
      'could not fetch holdout group',
      'table:results.srm.reason.holdout-group-fetch-failed',
      ''
    ],
    [
      'total observed users below the minimum required for a reliable chi-square test (got 37, need >= 100)',
      'table:results.srm.reason.insufficient-samples',
      ' (got 37, need >= 100)'
    ],
    [
      'no goal results available to derive observed traffic split',
      'table:results.srm.reason.no-goal-results',
      ''
    ],
    [
      'fewer than 2 variations with positive expected user counts',
      'table:results.srm.reason.too-few-cells',
      ''
    ],
    [
      'feature default strategy is not a rollout (no per-variation weights to test against)',
      'table:results.srm.reason.not-rollout-strategy',
      ''
    ],
    [
      'feature definition not available',
      'table:results.srm.reason.feature-missing',
      ''
    ]
  ];

  it.each(reasons)('finds the text of "%s"', (reason, key, suffix) => {
    expect(getSrmSkipReason(reason)).toEqual({ key, suffix });
  });

  it.each(reasons)('has the text of "%s" in both locales', (_reason, key) => {
    [enTable, jaTable].forEach(table => {
      const text = textOf(table, key);
      expect(typeof text).toBe('string');
      expect((text as string).trim()).not.toBe('');
    });
  });

  it('keeps a reason it does not know as it was written', () => {
    expect(getSrmSkipReason('a reason added later')).toEqual({
      suffix: 'a reason added later'
    });
  });
});
