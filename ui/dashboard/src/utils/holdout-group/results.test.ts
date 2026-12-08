import { describe, expect, it } from 'vitest';
import {
  Experiment,
  ExperimentResult,
  GoalResult,
  HoldoutGroup,
  VariationResult
} from '@types';
import {
  getHoldoutGroupResultDataState,
  getHoldoutGroupResults,
  getHoldoutGroupResultView,
  getHoldoutGroupResultWindow,
  getHoldoutVariationLabel,
  isHoldoutGroupFeatureAddedLate,
  isNotFoundError,
  withHoldoutVariationLabels
} from './results';

const group = (fields: Partial<HoldoutGroup> = {}) =>
  ({
    status: 'RUNNING',
    goalIds: ['goal-1'],
    experimentId: '',
    analysisExperimentId: '',
    startAt: '1000',
    analysisStartedAt: '0',
    ...fields
  }) as HoldoutGroup;

const variationResult = (
  variationId: string,
  users: number,
  goalUsers: number
) =>
  ({
    variationId,
    evaluationCount: { userCount: String(users), eventCount: String(users) },
    experimentCount: {
      userCount: String(goalUsers),
      eventCount: String(goalUsers)
    }
  }) as VariationResult;

const experimentResult = (
  users: number,
  goalUsers: number,
  totalEvaluationUserCount = String(users * 2)
) =>
  ({
    totalEvaluationUserCount,
    goalResults: [
      {
        goalId: 'goal-1',
        variationResults: [
          variationResult('in_holdout', users, goalUsers),
          variationResult('not_in_holdout', users, goalUsers)
        ]
      } as GoalResult
    ]
  }) as ExperimentResult;

describe('getHoldoutGroupResults', () => {
  it('has no result for a group without goals', () => {
    expect(getHoldoutGroupResults(group({ goalIds: [] }))).toEqual({
      state: 'NOT_MEASURED',
      results: []
    });
  });

  it('reads nothing for a group without goals that carries experiment IDs', () => {
    expect(
      getHoldoutGroupResults(
        group({
          goalIds: [],
          status: 'ANALYSIS',
          experimentId: 'exp-whole',
          analysisExperimentId: 'exp-analysis',
          analysisStartedAt: '2000'
        })
      )
    ).toEqual({ state: 'NOT_MEASURED', results: [] });
  });

  it('has no result yet for a group with goals that has not started', () => {
    expect(getHoldoutGroupResults(group({ status: 'WAITING' }))).toEqual({
      state: 'NOT_STARTED',
      results: []
    });
  });

  it.each(['RUNNING', 'ANALYSIS', 'STOPPED', 'FORCE_STOPPED'] as const)(
    'has no experiment for a %s group with goals and no experiment ID',
    status => {
      expect(getHoldoutGroupResults(group({ status }))).toEqual({
        state: 'NO_EXPERIMENT',
        results: []
      });
    }
  );

  it('shows the whole period alone before the analysis period', () => {
    expect(
      getHoldoutGroupResults(group({ experimentId: 'exp-whole' }))
    ).toEqual({
      state: 'MEASURED',
      results: [{ period: 'WHOLE_PERIOD', experimentId: 'exp-whole' }],
      missingPeriod: undefined
    });
  });

  it('shows both results, the whole period first', () => {
    expect(
      getHoldoutGroupResults(
        group({
          status: 'ANALYSIS',
          experimentId: 'exp-whole',
          analysisExperimentId: 'exp-analysis',
          analysisStartedAt: '2000'
        })
      )
    ).toEqual({
      state: 'MEASURED',
      results: [
        { period: 'WHOLE_PERIOD', experimentId: 'exp-whole' },
        { period: 'ANALYSIS_PERIOD', experimentId: 'exp-analysis' }
      ],
      missingPeriod: undefined
    });
  });

  it('shows the analysis period alone when goals were first added in it', () => {
    expect(
      getHoldoutGroupResults(
        group({
          status: 'ANALYSIS',
          analysisExperimentId: 'exp-analysis',
          analysisStartedAt: '2000'
        })
      )
    ).toEqual({
      state: 'MEASURED',
      results: [{ period: 'ANALYSIS_PERIOD', experimentId: 'exp-analysis' }],
      missingPeriod: 'WHOLE_PERIOD'
    });
  });

  it('reports an analysis period that began without its own experiment', () => {
    expect(
      getHoldoutGroupResults(
        group({
          status: 'ANALYSIS',
          experimentId: 'exp-whole',
          analysisStartedAt: '2000'
        })
      ).missingPeriod
    ).toBe('ANALYSIS_PERIOD');
  });

  it('keeps the results of a stopped group', () => {
    expect(
      getHoldoutGroupResults(
        group({
          status: 'STOPPED',
          experimentId: 'exp-whole',
          analysisExperimentId: 'exp-analysis',
          analysisStartedAt: '2000'
        })
      ).results.map(({ period }) => period)
    ).toEqual(['WHOLE_PERIOD', 'ANALYSIS_PERIOD']);
  });
});

describe('getHoldoutGroupResultWindow', () => {
  const experiment = (fields: Partial<Experiment>) =>
    ({
      startAt: '1000',
      stopAt: '9000',
      status: 'RUNNING',
      ...fields
    }) as Experiment;

  it('covers the whole period when the experiment started with the group', () => {
    expect(
      getHoldoutGroupResultWindow('WHOLE_PERIOD', group(), experiment({}))
    ).toEqual({
      startAt: '1000',
      stopAt: '9000',
      periodStartAt: '1000',
      startedLate: false,
      isOpen: true
    });
  });

  it('reports an experiment that started later than the group', () => {
    const window = getHoldoutGroupResultWindow(
      'WHOLE_PERIOD',
      group(),
      experiment({ startAt: '3000' })
    );
    expect(window.startedLate).toBe(true);
    expect(window.startAt).toBe('3000');
    expect(window.periodStartAt).toBe('1000');
  });

  it('measures the analysis period from the start of the analysis period', () => {
    expect(
      getHoldoutGroupResultWindow(
        'ANALYSIS_PERIOD',
        group({ analysisStartedAt: '2000' }),
        experiment({ startAt: '2000' })
      )
    ).toMatchObject({ periodStartAt: '2000', startedLate: false });
  });

  it('reports an analysis experiment created after the analysis period began', () => {
    expect(
      getHoldoutGroupResultWindow(
        'ANALYSIS_PERIOD',
        group({ analysisStartedAt: '2000' }),
        experiment({ startAt: '2500' })
      )
    ).toMatchObject({ periodStartAt: '2000', startedLate: true });
  });

  it('does not report a late start without the start of the period', () => {
    expect(
      getHoldoutGroupResultWindow(
        'ANALYSIS_PERIOD',
        group({ analysisStartedAt: '0' }),
        experiment({ startAt: '2500' })
      ).startedLate
    ).toBe(false);
  });

  it('is closed once the experiment has stopped', () => {
    expect(
      getHoldoutGroupResultWindow(
        'WHOLE_PERIOD',
        group(),
        experiment({ status: 'STOPPED', stopAt: '5000' })
      )
    ).toMatchObject({ isOpen: false, stopAt: '5000' });
  });
});

describe('the labels of the variations', () => {
  it('labels the held-out users the same for both assignment types', () => {
    expect(getHoldoutVariationLabel('in_holdout', 'HASH')).toBe('IN_HOLDOUT');
    expect(getHoldoutVariationLabel('in_holdout', 'SEGMENT')).toBe(
      'IN_HOLDOUT'
    );
  });

  it('labels the other users after what the group compares with', () => {
    expect(getHoldoutVariationLabel('not_in_holdout', 'HASH')).toBe(
      'MATCHED_RANGE'
    );
    expect(getHoldoutVariationLabel('not_in_holdout', 'SEGMENT')).toBe(
      'ALL_OTHER_USERS'
    );
  });

  it('has no label for an ID that is not a variation of the group', () => {
    expect(getHoldoutVariationLabel('variation-a', 'HASH')).toBeUndefined();
  });

  it('names the variations of the experiment after their labels', () => {
    const experiment = {
      id: 'exp-whole',
      kind: 'HOLDOUT',
      baseVariationId: 'in_holdout',
      variations: [
        { id: 'in_holdout', value: 'in_holdout', name: 'in_holdout' },
        {
          id: 'not_in_holdout',
          value: 'not_in_holdout',
          name: 'not_in_holdout'
        }
      ]
    } as Experiment;

    const labelled = withHoldoutVariationLabels(
      experiment,
      'SEGMENT',
      label => `text of ${label}`
    );

    expect(labelled.variations).toEqual([
      { id: 'in_holdout', value: 'in_holdout', name: 'text of IN_HOLDOUT' },
      {
        id: 'not_in_holdout',
        value: 'not_in_holdout',
        name: 'text of ALL_OTHER_USERS'
      }
    ]);
    expect(labelled.baseVariationId).toBe('in_holdout');
    // The experiment that was read is not changed.
    expect(experiment.variations[0].name).toBe('in_holdout');
  });

  it('keeps a variation it has no label for', () => {
    const experiment = {
      variations: [{ id: 'variation-a', value: 'a', name: 'A' }]
    } as Experiment;
    expect(
      withHoldoutVariationLabels(experiment, 'HASH', () => 'text').variations
    ).toEqual(experiment.variations);
  });
});

describe('getHoldoutGroupResultDataState', () => {
  it('is not calculated without a stored result', () => {
    expect(getHoldoutGroupResultDataState(undefined)).toBe('NOT_CALCULATED');
  });

  it('has no users for the result the calculator stores before any data', () => {
    expect(getHoldoutGroupResultDataState(experimentResult(0, 0))).toBe(
      'NO_USERS'
    );
  });

  it('has no users for a result without goal results', () => {
    expect(
      getHoldoutGroupResultDataState({
        totalEvaluationUserCount: '0',
        goalResults: []
      } as unknown as ExperimentResult)
    ).toBe('NO_USERS');
  });

  it('has users and no goal events', () => {
    expect(getHoldoutGroupResultDataState(experimentResult(120, 0))).toBe(
      'NO_GOAL_EVENTS'
    );
  });

  it('counts the users of the variations when the total is not set', () => {
    expect(getHoldoutGroupResultDataState(experimentResult(120, 0, '0'))).toBe(
      'NO_GOAL_EVENTS'
    );
  });

  it('has goal events', () => {
    expect(getHoldoutGroupResultDataState(experimentResult(120, 8))).toBe(
      'HAS_GOAL_EVENTS'
    );
  });
});

describe('getHoldoutGroupResultView', () => {
  const loaded = { isLoading: false, isError: false };
  const loading = { isLoading: true, isError: false };
  const failed = { isLoading: false, isError: true };

  it('is loading while either request is', () => {
    expect(
      getHoldoutGroupResultView({
        experiment: loading,
        result: loaded,
        isResultNotFound: false
      })
    ).toBe('LOADING');
    expect(
      getHoldoutGroupResultView({
        experiment: loaded,
        result: loading,
        isResultNotFound: false
      })
    ).toBe('LOADING');
  });

  it('reads a result that is not stored as not calculated, not as an error', () => {
    expect(
      getHoldoutGroupResultView({
        experiment: loaded,
        result: failed,
        isResultNotFound: true
      })
    ).toBe('NOT_CALCULATED');
  });

  it('is an error when the result fails for another reason', () => {
    expect(
      getHoldoutGroupResultView({
        experiment: loaded,
        result: failed,
        isResultNotFound: false
      })
    ).toBe('ERROR');
  });

  it('is an error when the experiment cannot be read', () => {
    expect(
      getHoldoutGroupResultView({
        experiment: failed,
        result: failed,
        isResultNotFound: true
      })
    ).toBe('ERROR');
  });

  it.each([
    [experimentResult(0, 0), 'NO_USERS'],
    [experimentResult(120, 0), 'NO_GOAL_EVENTS'],
    [experimentResult(120, 8), 'HAS_GOAL_EVENTS']
  ] as const)('follows the data of a loaded result', (result, view) => {
    expect(
      getHoldoutGroupResultView({
        experiment: loaded,
        result: loaded,
        isResultNotFound: false,
        experimentResult: result
      })
    ).toBe(view);
  });
});

describe('isNotFoundError', () => {
  it('is true for a 404 response', () => {
    expect(isNotFoundError({ response: { status: 404 } })).toBe(true);
  });

  it.each([
    [{ response: { status: 500 } }],
    [{ response: { status: 403 } }],
    [new Error('Network Error')],
    [null],
    [undefined]
  ])('is false for %o', error => {
    expect(isNotFoundError(error)).toBe(false);
  });
});

describe('isHoldoutGroupFeatureAddedLate', () => {
  it('is false for a flag added before the group started', () => {
    expect(
      isHoldoutGroupFeatureAddedLate(
        { addedAt: '900' },
        { status: 'RUNNING', startAt: '1000' }
      )
    ).toBe(false);
  });

  it('is true for a flag added after the group started', () => {
    expect(
      isHoldoutGroupFeatureAddedLate(
        { addedAt: '1500' },
        { status: 'STOPPED', startAt: '1000' }
      )
    ).toBe(true);
  });

  it('is false while the group waits, whatever its scheduled start', () => {
    expect(
      isHoldoutGroupFeatureAddedLate(
        { addedAt: '1500' },
        { status: 'WAITING', startAt: '1000' }
      )
    ).toBe(false);
  });
});
