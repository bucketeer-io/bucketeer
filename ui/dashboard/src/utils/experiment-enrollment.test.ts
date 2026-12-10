import { describe, expect, it } from 'vitest';
import {
  AutoOpsRule,
  Experiment,
  FeatureRule,
  FeatureRuleClauseOperator,
  FeatureRuleStrategy,
  Rollout,
  StrategyType
} from '@types';
import {
  audienceLeavesUsersOut,
  clauseSentenceKey,
  earliestScheduleBeforeStop,
  enrollmentExperimentForRule,
  enrollmentRolloutIssue,
  evenSplit,
  hasEnrollment,
  hasWaitingOrRunningRollout,
  heldVariationIds,
  variationHoldReason,
  initialEnrollmentRollout,
  listEnrollmentRules,
  nextScheduleExecution,
  reconcileEnrollmentRollout,
  rolloutToForm,
  scheduleRunsBeforeStop,
  servedVariations,
  storedAudiencePercentage,
  statusChangeDelay,
  nextStatusChangeDelay,
  startsWhenFlagEnabled,
  toRolloutStrategy,
  variationIndex,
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

  it('carries the strategy of each choice, fixed ones included', () => {
    expect(
      choices.find(choice => choice.ruleId === 'rule-fixed')?.strategy?.type
    ).toBe(StrategyType.FIXED);
    expect(
      choices.find(choice => choice.isDefault)?.strategy?.rolloutStrategy
        ?.variations
    ).toHaveLength(2);
  });
});

describe('initialEnrollmentRollout', () => {
  const ids = ['control', 'treatment', 'extra'];

  it('opens with the rollout of a rollout strategy, listing every variation of the flag', () => {
    expect(
      initialEnrollmentRollout(
        ids,
        rollout(
          [
            { variation: 'control', weight: 60000 },
            { variation: 'treatment', weight: 40000 }
          ],
          20,
          'control'
        )
      )
    ).toEqual({
      variations: [
        { variation: 'control', weight: 60 },
        { variation: 'treatment', weight: 40 },
        { variation: 'extra', weight: 0 }
      ],
      audience: { percentage: 20, defaultVariation: 'control' }
    });
  });

  it('opens with an even split for every user for a fixed strategy', () => {
    expect(initialEnrollmentRollout(ids, fixed())).toEqual({
      variations: [
        { variation: 'control', weight: 33.34 },
        { variation: 'treatment', weight: 33.33 },
        { variation: 'extra', weight: 33.33 }
      ],
      audience: { percentage: 100, defaultVariation: '' }
    });
  });

  it('treats an audience of 0 as every user', () => {
    expect(
      initialEnrollmentRollout(
        ['a', 'b'],
        rollout(
          [
            { variation: 'a', weight: 50000 },
            { variation: 'b', weight: 50000 }
          ],
          0,
          'a'
        )
      ).audience
    ).toEqual({ percentage: 100, defaultVariation: '' });
  });
});

describe('toRolloutStrategy', () => {
  it('sends thousandths that add up to 100000', () => {
    const sent = toRolloutStrategy({
      variations: evenSplit(['a', 'b', 'c']),
      audience: { percentage: 100, defaultVariation: 'a' }
    });
    expect(sent.variations.map(item => item.weight)).toEqual([
      33340, 33330, 33330
    ]);
    expect(sent.audience).toEqual({ percentage: 100, defaultVariation: '' });
  });

  it('keeps the outside variation for an audience from 1 to 99', () => {
    expect(
      toRolloutStrategy({
        variations: [{ variation: 'a', weight: 100 }],
        audience: { percentage: 30, defaultVariation: 'a' }
      }).audience
    ).toEqual({ percentage: 30, defaultVariation: 'a' });
  });
});

describe('enrollmentRolloutIssue', () => {
  const valid = {
    variations: [
      { variation: 'a', weight: 50 },
      { variation: 'b', weight: 50 }
    ],
    audience: { percentage: 20, defaultVariation: 'a' }
  };

  it('accepts a rollout the API accepts', () => {
    expect(enrollmentRolloutIssue(valid, 'a')).toBeNull();
  });

  it('names the first issue', () => {
    expect(
      enrollmentRolloutIssue(
        {
          ...valid,
          variations: [
            { variation: 'a', weight: 50 },
            { variation: 'b', weight: 40 }
          ]
        },
        'a'
      )
    ).toBe('weights-sum');
    expect(
      enrollmentRolloutIssue(
        {
          ...valid,
          variations: [
            { variation: 'a', weight: 100 },
            { variation: 'b', weight: 0 }
          ]
        },
        'a'
      )
    ).toBe('one-variation');
    expect(
      enrollmentRolloutIssue(
        { ...valid, audience: { percentage: 12.5, defaultVariation: 'a' } },
        'a'
      )
    ).toBe('audience-range');
    expect(
      enrollmentRolloutIssue(
        { ...valid, audience: { percentage: 20, defaultVariation: '' } },
        'a'
      )
    ).toBe('outside-variation');
  });

  it('rejects a weight outside 0% to 100% even when the total is 100%', () => {
    expect(
      enrollmentRolloutIssue(
        {
          ...valid,
          variations: [
            { variation: 'a', weight: 60 },
            { variation: 'b', weight: 60 },
            { variation: 'c', weight: -20 }
          ]
        },
        'a'
      )
    ).toBe('weight-range');
  });

  it('rejects an audience of 0, which the API reads as everyone', () => {
    expect(
      enrollmentRolloutIssue(
        { ...valid, audience: { percentage: 0, defaultVariation: 'a' } },
        'a'
      )
    ).toBe('audience-range');
  });

  it('rejects an empty audience, which the API would read as everyone', () => {
    expect(
      enrollmentRolloutIssue(
        {
          ...valid,
          audience: {
            percentage: '' as unknown as number,
            defaultVariation: 'a'
          }
        },
        'a'
      )
    ).toBe('audience-range');
    expect(
      enrollmentRolloutIssue(
        {
          variations: [
            { variation: 'a', weight: 0 },
            { variation: 'b', weight: 50 },
            { variation: 'c', weight: 50 }
          ],
          audience: { percentage: 100, defaultVariation: '' }
        },
        'a'
      )
    ).toBe('baseline-unserved');
  });
});

describe('heldVariationIds', () => {
  it('holds the counted variations and the outside variation of a gate', () => {
    const experiment = {
      variations: [{ id: 'b' }, { id: 'c' }],
      enrollment: {
        ruleId: '',
        samplingSeed: '',
        rolloutStrategy: {
          variations: [],
          audience: { percentage: 30, defaultVariation: 'a' }
        }
      }
    } as unknown as Experiment;
    expect(heldVariationIds(experiment)).toEqual(['b', 'c', 'a']);
    expect(
      heldVariationIds({
        ...experiment,
        enrollment: {
          ...experiment.enrollment!,
          rolloutStrategy: {
            variations: [],
            audience: { percentage: 100, defaultVariation: 'a' }
          }
        }
      })
    ).toEqual(['b', 'c']);
  });
});

describe('variationHoldReason', () => {
  const experiment = {
    baseVariationId: 'b',
    variations: [{ id: 'b' }, { id: 'c' }],
    enrollment: {
      ruleId: '',
      samplingSeed: '',
      rolloutStrategy: {
        variations: [],
        audience: { percentage: 30, defaultVariation: 'a' }
      }
    }
  } as unknown as Experiment;

  it('names the baseline, the outside variation and a counted one', () => {
    expect(variationHoldReason(experiment, 'b')).toBe('baseline');
    expect(variationHoldReason(experiment, 'a')).toBe('outside');
    expect(variationHoldReason(experiment, 'c')).toBe('served');
  });

  it('is undefined for a variation the experiment does not hold', () => {
    expect(variationHoldReason(experiment, 'd')).toBeUndefined();
  });
});

describe('startsWhenFlagEnabled', () => {
  it('applies to a waiting experiment past its start on a disabled flag', () => {
    const waiting = { status: 'WAITING' as const, startAt: '100' };
    expect(startsWhenFlagEnabled(waiting, false, 200)).toBe(true);
    expect(startsWhenFlagEnabled(waiting, false, 50)).toBe(false);
    expect(startsWhenFlagEnabled(waiting, true, 200)).toBe(false);
    expect(startsWhenFlagEnabled(waiting, undefined, 200)).toBe(false);
    expect(
      startsWhenFlagEnabled({ ...waiting, status: 'RUNNING' }, false, 200)
    ).toBe(false);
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
    expect(earliestScheduleBeforeStop([once, recurring], 300)).toBe(80);
    expect(earliestScheduleBeforeStop([once], 300)).toBe(200);
    expect(earliestScheduleBeforeStop([once], 100)).toBe(0);
  });
});

describe('enrollmentExperimentForRule', () => {
  const enrolled = (id: string, ruleId: string, status = 'WAITING') =>
    ({
      id,
      status,
      enrollment: {
        ruleId,
        samplingSeed: 'seed',
        rolloutStrategy: { variations: [] }
      }
    }) as unknown as Experiment;

  it('returns the waiting or running experiment bound to the rule', () => {
    const plain = {
      id: 'old',
      status: 'RUNNING',
      enrollment: null
    } as unknown as Experiment;
    const experiments = [
      plain,
      enrolled('stopped', 'rule-jp', 'STOPPED'),
      enrolled('jp', 'rule-jp'),
      enrolled('us', 'rule-us'),
      enrolled('default', '', 'RUNNING')
    ];
    expect(enrollmentExperimentForRule(experiments, 'rule-jp')?.id).toBe('jp');
    expect(enrollmentExperimentForRule(experiments, 'rule-us')?.id).toBe('us');
    expect(enrollmentExperimentForRule(experiments, '')?.id).toBe('default');
    expect(enrollmentExperimentForRule([plain], 'rule-jp')).toBeUndefined();
  });

  it('prefers a running experiment over a later waiting one', () => {
    expect(
      enrollmentExperimentForRule(
        [enrolled('later', 'rule-jp'), enrolled('now', 'rule-jp', 'RUNNING')],
        'rule-jp'
      )?.id
    ).toBe('now');
  });
});

describe('clauseSentenceKey', () => {
  it('reads IN like EQUALS', () => {
    expect(clauseSentenceKey(FeatureRuleClauseOperator.IN, 1)).toBe(
      'experiments.clause.equals.one'
    );
    expect(clauseSentenceKey(FeatureRuleClauseOperator.EQUALS, 1)).toBe(
      'experiments.clause.equals.one'
    );
  });

  it('picks the sentence for several values', () => {
    expect(
      clauseSentenceKey(FeatureRuleClauseOperator.PARTIALLY_MATCH, 2)
    ).toBe('experiments.clause.contains.many');
    expect(clauseSentenceKey(FeatureRuleClauseOperator.SEGMENT, 3)).toBe(
      'experiments.clause.segment.many'
    );
  });
});

describe('variationIndex', () => {
  const variations = [{ id: 'a' }, { id: 'b' }];

  it('returns the position of the variation in the flag', () => {
    expect(variationIndex(variations, 'b')).toBe(1);
  });

  it('falls back to the first color for an unknown variation', () => {
    expect(variationIndex(variations, 'z')).toBe(0);
    expect(variationIndex(undefined, 'a')).toBe(0);
  });
});

describe('reconcileEnrollmentRollout', () => {
  const form = {
    variations: [
      { variation: 'a', weight: 60 },
      { variation: 'b', weight: 40 }
    ],
    audience: { percentage: 50, defaultVariation: 'b' }
  };

  it('returns the same rollout when the variations are unchanged', () => {
    expect(reconcileEnrollmentRollout(form, ['a', 'b'])).toBe(form);
  });

  it('adds a new variation at 0% and keeps the other weights', () => {
    expect(reconcileEnrollmentRollout(form, ['a', 'b', 'c'])).toEqual({
      variations: [
        { variation: 'a', weight: 60 },
        { variation: 'b', weight: 40 },
        { variation: 'c', weight: 0 }
      ],
      audience: { percentage: 50, defaultVariation: 'b' }
    });
  });

  it('drops a removed variation and clears it as the outside variation', () => {
    expect(reconcileEnrollmentRollout(form, ['a'])).toEqual({
      variations: [{ variation: 'a', weight: 60 }],
      audience: { percentage: 50, defaultVariation: '' }
    });
  });

  it('keeps the order of the rollout when the flag lists another order', () => {
    expect(reconcileEnrollmentRollout(form, ['c', 'b', 'a'])).toEqual({
      variations: [
        { variation: 'a', weight: 60 },
        { variation: 'b', weight: 40 },
        { variation: 'c', weight: 0 }
      ],
      audience: { percentage: 50, defaultVariation: 'b' }
    });
  });
});

describe('storedAudiencePercentage', () => {
  it('reads an audience of 0, or none, as everyone', () => {
    const rollout = (percentage?: number) => ({
      variations: [],
      audience:
        percentage === undefined
          ? undefined
          : { percentage, defaultVariation: 'a' }
    });
    expect(storedAudiencePercentage(rollout(0))).toBe(100);
    expect(storedAudiencePercentage(rollout())).toBe(100);
    expect(storedAudiencePercentage(undefined)).toBe(100);
    expect(storedAudiencePercentage(rollout(30))).toBe(30);
  });
});

describe('rolloutToForm', () => {
  it('keeps the order of the rollout and appends the other variations', () => {
    expect(
      rolloutToForm(['a', 'b', 'c'], {
        variations: [
          { variation: 'b', weight: 50000 },
          { variation: 'a', weight: 50000 }
        ],
        audience: { percentage: 100, defaultVariation: '' }
      }).variations
    ).toEqual([
      { variation: 'b', weight: 50 },
      { variation: 'a', weight: 50 },
      { variation: 'c', weight: 0 }
    ]);
  });

  it('leaves out a variation the flag no longer has', () => {
    expect(
      rolloutToForm(['a'], {
        variations: [
          { variation: 'gone', weight: 0 },
          { variation: 'a', weight: 100000 }
        ],
        audience: { percentage: 100, defaultVariation: '' }
      }).variations
    ).toEqual([{ variation: 'a', weight: 100 }]);
  });
});

describe('statusChangeDelay', () => {
  const now = 1_000_000_000;
  const period = { startAt: '1000100', stopAt: '1000200' };

  it('counts down to the start of a waiting experiment', () => {
    expect(statusChangeDelay({ status: 'WAITING', ...period }, now)).toBe(
      100_000
    );
  });

  it('counts down to the stop of a running experiment', () => {
    expect(statusChangeDelay({ status: 'RUNNING', ...period }, now)).toBe(
      200_000
    );
  });

  it('returns 0 once the time has passed', () => {
    expect(
      statusChangeDelay({ status: 'WAITING', ...period }, 1_000_150_000)
    ).toBe(0);
  });

  it('returns undefined for a finished experiment', () => {
    expect(
      statusChangeDelay({ status: 'STOPPED', ...period }, now)
    ).toBeUndefined();
  });
});

describe('nextStatusChangeDelay', () => {
  const now = 1_000_000_000;

  it('takes the earliest start or stop', () => {
    expect(
      nextStatusChangeDelay(
        [
          { status: 'WAITING', startAt: '1000300', stopAt: '1000400' },
          { status: 'RUNNING', startAt: '999000', stopAt: '1000050' }
        ],
        now
      )
    ).toBe(50_000);
  });

  it('skips finished experiments', () => {
    expect(
      nextStatusChangeDelay(
        [
          { status: 'STOPPED', startAt: '999000', stopAt: '999500' },
          { status: 'WAITING', startAt: '1000100', stopAt: '1000200' }
        ],
        now
      )
    ).toBe(100_000);
  });

  it('returns undefined when no change is pending', () => {
    expect(nextStatusChangeDelay([], now)).toBeUndefined();
    expect(
      nextStatusChangeDelay(
        [{ status: 'STOPPED', startAt: '999000', stopAt: '999500' }],
        now
      )
    ).toBeUndefined();
  });
});
