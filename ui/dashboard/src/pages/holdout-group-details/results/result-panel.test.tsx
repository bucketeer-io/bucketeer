import { ReactNode } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { useQueryExperimentDetails } from '@queries/experiment-details';
import { useQueryExperimentResultDetails } from '@queries/experiment-result';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  Experiment,
  ExperimentResult,
  GoalResult,
  HoldoutGroup,
  VariationResult
} from '@types';
import ResultPanel from './result-panel';

vi.mock('i18n', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, string>) =>
      values ? `${key}(${Object.values(values).join(',')})` : key
  })
}));
vi.mock('@queries/experiment-details', () => ({
  useQueryExperimentDetails: vi.fn()
}));
vi.mock('@queries/experiment-result', () => ({
  useQueryExperimentResultDetails: vi.fn()
}));
vi.mock('pages/holdout-groups/format', () => ({
  formatHoldoutGroupDateTime: (value: string) => `at:${value}`
}));
vi.mock('pages/experiment-details/collection-loader/results', () => ({
  default: ({
    experiment,
    experimentResult,
    feature
  }: {
    experiment: Experiment;
    experimentResult?: ExperimentResult;
    feature?: unknown;
  }) => (
    <section
      data-results={experimentResult?.id}
      data-feature={feature ? 'flag' : 'none'}
    >
      {experiment.variations.map(({ id, name }) => `${id}=${name}`).join(';')}
    </section>
  )
}));
vi.mock('components/info-message', () => ({
  default: ({ title }: { title: ReactNode }) => <aside>{title}</aside>
}));
vi.mock('elements/empty-state', () => {
  const Part = ({ children }: { children?: ReactNode }) => <>{children}</>;
  return {
    default: {
      Root: Part,
      Illustration: () => null,
      Body: Part,
      Title: Part,
      Description: Part
    }
  };
});
vi.mock('elements/empty-state/error', () => ({
  ErrorState: ({ description }: { description: string }) => (
    <div>error:{description}</div>
  )
}));
vi.mock('elements/page-layout', () => ({
  default: { LoadingState: () => <div>loading</div> }
}));

const group = (fields: Partial<HoldoutGroup> = {}) =>
  ({
    id: 'group-1',
    environmentId: 'env-1',
    assignmentType: 'HASH',
    status: 'RUNNING',
    goalIds: ['goal-1'],
    experimentId: 'exp-whole',
    analysisExperimentId: '',
    startAt: '1000',
    analysisStartedAt: '0',
    updatedAt: '1000',
    features: [{ id: 'feature-1' }],
    ...fields
  }) as HoldoutGroup;

const experiment = (fields: Partial<Experiment> = {}) =>
  ({
    id: 'exp-whole',
    kind: 'HOLDOUT',
    status: 'RUNNING',
    startAt: '1000',
    stopAt: '9000',
    baseVariationId: 'in_holdout',
    variations: [
      { id: 'in_holdout', value: 'in_holdout', name: 'in_holdout' },
      { id: 'not_in_holdout', value: 'not_in_holdout', name: 'not_in_holdout' }
    ],
    ...fields
  }) as Experiment;

const variationResult = (
  variationId: string,
  users: number,
  goalUsers: number
) =>
  ({
    variationId,
    evaluationCount: { userCount: String(users) },
    experimentCount: {
      userCount: String(goalUsers),
      eventCount: String(goalUsers)
    }
  }) as VariationResult;

const experimentResult = (users: number, goalUsers: number) =>
  ({
    id: 'result-1',
    updatedAt: '5000',
    totalEvaluationUserCount: String(users * 2),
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

type Query = {
  data?: unknown;
  isLoading?: boolean;
  isError?: boolean;
  error?: unknown;
};

const query = (fields: Query) => ({
  data: undefined,
  isLoading: false,
  isError: false,
  error: null,
  refetch: vi.fn(),
  ...fields
});

const setQueries = (experimentQuery: Query, resultQuery: Query) => {
  vi.mocked(useQueryExperimentDetails).mockReturnValue(
    query(experimentQuery) as unknown as ReturnType<
      typeof useQueryExperimentDetails
    >
  );
  vi.mocked(useQueryExperimentResultDetails).mockReturnValue(
    query(resultQuery) as unknown as ReturnType<
      typeof useQueryExperimentResultDetails
    >
  );
};

const notStored = { isError: true, error: { response: { status: 404 } } };

const render = (
  holdoutGroup = group(),
  period: 'WHOLE_PERIOD' | 'ANALYSIS_PERIOD' = 'WHOLE_PERIOD'
) =>
  renderToStaticMarkup(
    <ResultPanel
      holdoutGroup={holdoutGroup}
      result={{ period, experimentId: 'exp-whole' }}
    />
  );

beforeEach(() => {
  vi.mocked(useQueryExperimentDetails).mockReset();
  vi.mocked(useQueryExperimentResultDetails).mockReset();
});

describe('a result of a holdout group', () => {
  it('reads the internal experiment and its result by the ID of the experiment', () => {
    setQueries({ isLoading: true }, { isLoading: true });
    const html = render();
    expect(html).toContain('loading');
    expect(vi.mocked(useQueryExperimentDetails).mock.calls[0][0]).toMatchObject(
      { params: { id: 'exp-whole', environmentId: 'env-1' } }
    );
    expect(
      vi.mocked(useQueryExperimentResultDetails).mock.calls[0][0]
    ).toMatchObject({
      params: { experimentId: 'exp-whole', environmentId: 'env-1' }
    });
  });

  it('reads a cached experiment again when it is shown', () => {
    setQueries({ data: { experiment: experiment() } }, notStored);
    render();
    expect(vi.mocked(useQueryExperimentDetails).mock.calls[0][0]).toMatchObject(
      { refetchOnMount: 'always' }
    );
    // The result changes only when it is calculated, so it keeps the default.
    expect(
      vi.mocked(useQueryExperimentResultDetails).mock.calls[0][0]
    ).not.toHaveProperty('refetchOnMount');
  });

  it('does not ask again for a result that is not stored', () => {
    setQueries({ data: { experiment: experiment() } }, notStored);
    render();
    const retry = vi.mocked(useQueryExperimentResultDetails).mock.calls[0][0]
      ?.retry as (failureCount: number, error: unknown) => boolean;
    expect(retry(0, { response: { status: 404 } })).toBe(false);
    expect(retry(0, { response: { status: 500 } })).toBe(true);
    expect(retry(3, { response: { status: 500 } })).toBe(false);
  });

  it('reads as no data yet before a result is stored', () => {
    setQueries({ data: { experiment: experiment() } }, notStored);
    const html = render();
    expect(html).toContain('results.no-data.title');
    expect(html).toContain('results.no-data.not-calculated');
    expect(html).not.toContain('error:');
    expect(html).not.toContain('data-results');
    // The window is known from the experiment alone.
    expect(html).toContain('results.window.range-open(at:1000,at:9000)');
  });

  it('reads as no data yet for a result that counts no user', () => {
    setQueries(
      { data: { experiment: experiment() } },
      { data: { experimentResult: experimentResult(0, 0) } }
    );
    const html = render();
    expect(html).toContain('results.no-data.title');
    expect(html).toContain('results.no-data.no-users');
    expect(html).not.toContain('results.no-data.no-target-flags');
    expect(html).not.toContain('data-results');
  });

  it('says that a group without target flags counts no user', () => {
    setQueries(
      { data: { experiment: experiment() } },
      { data: { experimentResult: experimentResult(0, 0) } }
    );
    const html = render(group({ features: [] }));
    expect(html).toContain('results.no-data.no-target-flags');
    expect(html).toContain('results.no-data.add-target-flags');
  });

  it.each(['ANALYSIS', 'STOPPED', 'FORCE_STOPPED'] as const)(
    'does not say that target flags can be added to a group that is %s',
    status => {
      setQueries(
        { data: { experiment: experiment() } },
        { data: { experimentResult: experimentResult(0, 0) } }
      );
      const html = render(group({ features: [], status }));
      expect(html).toContain('results.no-data.no-target-flags');
      expect(html).not.toContain('results.no-data.add-target-flags');
    }
  );

  it('does not say that target flags can be added to an archived group', () => {
    setQueries(
      { data: { experiment: experiment() } },
      { data: { experimentResult: experimentResult(0, 0) } }
    );
    const html = render(group({ features: [], archived: true }));
    expect(html).toContain('results.no-data.no-target-flags');
    expect(html).not.toContain('results.no-data.add-target-flags');
  });

  it('shows the users of a result that counts no goal event', () => {
    setQueries(
      { data: { experiment: experiment() } },
      { data: { experimentResult: experimentResult(120, 0) } }
    );
    const html = render();
    expect(html).toContain('results.no-data.no-goal-events-title');
    expect(html).toContain('data-results="result-1"');
    expect(html).not.toContain('results.no-data.title');
  });

  it('shows a result with goal events without a note', () => {
    setQueries(
      { data: { experiment: experiment() } },
      { data: { experimentResult: experimentResult(120, 8) } }
    );
    const html = render();
    expect(html).toContain('data-results="result-1"');
    expect(html).not.toContain('results.no-data');
    expect(html).toContain('at:5000');
  });

  it('labels the variations from the group and reads no flag', () => {
    setQueries(
      { data: { experiment: experiment() } },
      { data: { experimentResult: experimentResult(120, 8) } }
    );
    expect(render()).toContain(
      'in_holdout=results.variation.in-holdout;not_in_holdout=results.variation.matched-range'
    );
    expect(render(group({ assignmentType: 'SEGMENT' }))).toContain(
      'in_holdout=results.variation.in-holdout;not_in_holdout=results.variation.all-other-users'
    );
    expect(render()).toContain('data-feature="none"');
  });

  it('labels a result of a group by user segment as observational', () => {
    setQueries({ data: { experiment: experiment() } }, notStored);
    expect(render(group({ assignmentType: 'SEGMENT' }))).toContain(
      'results.observational.badge'
    );
    expect(render()).not.toContain('results.observational.badge');
  });

  it('shows the window of an experiment that started later than the group', () => {
    setQueries(
      { data: { experiment: experiment({ startAt: '3000' }) } },
      notStored
    );
    const html = render();
    expect(html).toContain('results.window.range-open(at:3000,at:9000)');
    expect(html).toContain('results.window.late-whole(at:1000)');
  });

  it('shows the window of an analysis period measured from a later time', () => {
    setQueries(
      { data: { experiment: experiment({ startAt: '2500' }) } },
      notStored
    );
    const html = render(
      group({ status: 'ANALYSIS', analysisStartedAt: '2000' }),
      'ANALYSIS_PERIOD'
    );
    expect(html).toContain('results.period.analysis');
    expect(html).toContain('results.window.late-analysis(at:2000)');
  });

  it('shows no late start for an experiment that started with its period', () => {
    setQueries({ data: { experiment: experiment() } }, notStored);
    expect(render()).not.toContain('results.window.late');
  });

  it('shows the closed window of a stopped experiment', () => {
    setQueries(
      {
        data: { experiment: experiment({ status: 'STOPPED', stopAt: '7000' }) }
      },
      { data: { experimentResult: experimentResult(120, 8) } }
    );
    expect(render(group({ status: 'STOPPED' }))).toContain(
      'results.window.range(at:1000,at:7000)'
    );
  });

  it('is an error when the result fails for another reason', () => {
    setQueries(
      { data: { experiment: experiment() } },
      { isError: true, error: { response: { status: 500 } } }
    );
    const html = render();
    expect(html).toContain('error:results.load-error');
    expect(html).not.toContain('results.no-data');
  });

  it('is an error when the experiment cannot be read', () => {
    setQueries({ isError: true }, notStored);
    const html = render();
    expect(html).toContain('error:results.load-error');
    expect(html).not.toContain('results.window');
  });
});
