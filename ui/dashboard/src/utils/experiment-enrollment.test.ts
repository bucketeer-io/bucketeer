import { describe, expect, it } from 'vitest';
import {
  AutoOpsRule,
  Experiment,
  FeatureRule,
  FeatureRuleStrategy,
  Rollout,
  StrategyType
} from '@types';
import {
  activeEnrollmentExperiment,
  audienceLeavesUsersOut,
  hasEnrollment,
  hasWaitingOrRunningRollout,
  listEnrollmentRules,
  nextScheduleExecution,
  scheduleRunsBeforeStop,
  servedVariations,
  weightToPercent
} from './experiment-enrollment';

const rollout = (
  variations: { variation: string; weight: number }[],
  percentage = 100,
  defaultVariation = 'control'
): FeatureRuleStrategy =>
  ({
    type: StrategyType.ROLLOUT,
    fixedStrategy: { variation: '' },
    rolloutStrategy: {
      variations,
      audience: { percentage, defaultVariation }
    }
  }) as FeatureRuleStrategy;

const fixed = (): FeatureRuleStrategy =>
  ({
    type: StrategyType.FIXED,
    fixedStrategy: { variation: 'control' },
    rolloutStrategy: {
      variations: [],
      audience: { percentage: 0, defaultVariation: '' }
    }
  }) as FeatureRuleStrategy;

const rule = (id: string, strategy: FeatureRuleStrategy): FeatureRule =>
  ({ id, strategy, clauses: [] }) as FeatureRule;

describe('listEnrollmentRules', () => {
  const choices = listEnrollmentRules({
    rules: [
      rule(
        'rule-jp',
        rollout(
          [
            { variation: 'control', weight: 50000 },
            { variation: 'treatment', weight: 50000 }
          ],
          20,
          'control'
        )
      ),
      rule('rule-fixed', fixed()),
      rule(
        'rule-one',
        rollout(
          [
            { variation: 'treatment', weight: 100000 },
            { variation: 'control', weight: 0 }
          ],
          100,
          'control'
        )
      )
    ],
    defaultStrategy: rollout(
      [
        { variation: 'control', weight: 70000 },
        { variation: 'treatment', weight: 30000 }
      ],
      100,
      'control'
    )
  });

  it('keeps every rule and the default strategy, in targeting order', () => {
    expect(
      choices.map(choice => [choice.ruleId, choice.ruleIndex, choice.isDefault])
    ).toEqual([
      ['rule-jp', 1, false],
      ['rule-fixed', 2, false],
      ['rule-one', 3, false],
      ['', 0, true]
    ]);
  });

  it('disables a strategy the API would reject, and keeps a rollout that serves two variations', () => {
    expect(
      choices.find(choice => choice.ruleId === 'rule-jp')?.rejectReason
    ).toBeNull();
    expect(
      choices.find(choice => choice.ruleId === 'rule-fixed')?.rejectReason
    ).toBe('not-rollout');
    expect(
      choices.find(choice => choice.ruleId === 'rule-one')?.rejectReason
    ).toBe('one-variation');
    expect(choices.find(choice => choice.isDefault)?.rejectReason).toBeNull();
    expect(choices.find(choice => choice.ruleId === 'rule-jp')).toMatchObject({
      audiencePercentage: 20,
      outsideVariationId: 'control'
    });
  });
});

describe('servedVariations', () => {
  it('drops a weight of 0 and a repeated variation id', () => {
    expect(
      servedVariations([
        { variation: 'a', weight: 50000 },
        { variation: 'a', weight: 10000 },
        { variation: 'b', weight: 0 },
        { variation: 'c', weight: 40000 }
      ]).map(variation => variation.variation)
    ).toEqual(['a', 'c']);
  });
});

describe('weight and audience', () => {
  it('converts a thousandth weight to a percent', () => {
    expect(weightToPercent(50000)).toBe(50);
    expect(weightToPercent(100)).toBe(0.1);
  });

  it('leaves users out only between 1% and 99%', () => {
    expect(audienceLeavesUsersOut(20)).toBe(true);
    expect(audienceLeavesUsersOut(0)).toBe(false);
    expect(audienceLeavesUsersOut(100)).toBe(false);
  });
});

describe('hasEnrollment', () => {
  it('treats null and a missing field as no enrollment', () => {
    expect(hasEnrollment(null)).toBe(false);
    expect(hasEnrollment(undefined)).toBe(false);
    expect(
      hasEnrollment({
        ruleId: '',
        samplingSeed: 'seed',
        rolloutStrategy: { variations: [] }
      })
    ).toBe(true);
  });
});

describe('flag operations', () => {
  it('sees a waiting or running progressive rollout', () => {
    const rollouts = [
      { status: 'FINISHED' },
      { status: 'WAITING' }
    ] as Rollout[];
    expect(hasWaitingOrRunningRollout(rollouts)).toBe(true);
    expect(hasWaitingOrRunningRollout([{ status: 'STOPPED' } as Rollout])).toBe(
      false
    );
  });

  it('uses the next pending execution of a schedule', () => {
    const once = {
      opsType: 'SCHEDULE',
      autoOpsStatus: 'WAITING',
      deleted: false,
      clauses: [
        {
          executedAt: '0',
          isRecurring: false,
          clause: { time: '200' }
        }
      ]
    } as AutoOpsRule;
    const done = {
      ...once,
      clauses: [
        { executedAt: '50', isRecurring: false, clause: { time: '40' } }
      ]
    } as AutoOpsRule;
    const recurring = {
      opsType: 'SCHEDULE',
      autoOpsStatus: 'RUNNING',
      deleted: false,
      clauses: [
        {
          isRecurring: true,
          executedAt: '10',
          clause: { time: '10', nextExecutionAt: '80' }
        }
      ]
    } as AutoOpsRule;

    expect(nextScheduleExecution(once)).toBe(200);
    expect(nextScheduleExecution(done)).toBe(0);
    expect(nextScheduleExecution(recurring)).toBe(80);
    expect(scheduleRunsBeforeStop([once, recurring], 100)).toBe(true);
    expect(scheduleRunsBeforeStop([once], 100)).toBe(false);
    expect(scheduleRunsBeforeStop([done], 100)).toBe(false);
  });
});

describe('activeEnrollmentExperiment', () => {
  it('returns a waiting or running experiment that has an enrollment', () => {
    const enrolled = {
      id: 'exp',
      status: 'RUNNING',
      enrollment: {
        ruleId: 'rule-jp',
        samplingSeed: 'seed',
        rolloutStrategy: { variations: [] }
      }
    } as unknown as Experiment;
    const plain = {
      id: 'old',
      status: 'RUNNING',
      enrollment: null
    } as unknown as Experiment;
    const stopped = {
      ...enrolled,
      id: 'stopped',
      status: 'STOPPED'
    } as Experiment;
    expect(activeEnrollmentExperiment([plain, stopped, enrolled])?.id).toBe(
      'exp'
    );
    expect(activeEnrollmentExperiment([plain])).toBeUndefined();
  });
});
