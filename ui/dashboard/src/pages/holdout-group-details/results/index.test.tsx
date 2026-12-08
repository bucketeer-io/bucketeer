import { ReactNode } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { HoldoutGroup } from '@types';
import { HoldoutGroupResult } from 'utils/holdout-group';
import Results from '.';

vi.mock('i18n', () => ({
  useTranslation: () => ({ t: (key: string) => key })
}));
vi.mock('components/info-message', () => ({
  default: ({
    title,
    typeOfIcon
  }: {
    title: ReactNode;
    typeOfIcon?: string;
  }) => <aside data-type={typeOfIcon || 'info'}>{title}</aside>
}));
// The panel is the only part of the tab that reads an internal experiment
// and its result.
vi.mock('./result-panel', () => ({
  default: ({ result }: { result: HoldoutGroupResult }) => (
    <section data-period={result.period} data-experiment={result.experimentId}>
      panel
    </section>
  )
}));
vi.mock('./reading-card', () => ({ default: () => <div>reading-card</div> }));
vi.mock('./target-flags', () => ({ default: () => <div>target-flags</div> }));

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
    archived: false,
    deleted: false,
    features: [],
    ...fields
  }) as HoldoutGroup;

const render = (holdoutGroup: HoldoutGroup) =>
  renderToStaticMarkup(
    <Results holdoutGroup={holdoutGroup} isOrganizationAdmin />
  );

const panels = (html: string) =>
  [...html.matchAll(/data-period="(\w+)" data-experiment="([\w-]+)"/g)].map(
    match => `${match[1]}:${match[2]}`
  );

describe('the Results tab of a holdout group', () => {
  it('reads no experiment and no result for a group without goals', () => {
    const html = render(
      group({
        goalIds: [],
        status: 'ANALYSIS',
        experimentId: 'exp-whole',
        analysisExperimentId: 'exp-analysis',
        analysisStartedAt: '2000'
      })
    );
    expect(panels(html)).toEqual([]);
    expect(html).not.toContain('target-flags');
  });

  it('says that a group without goals is analyzed externally, and how', () => {
    const html = render(group({ goalIds: [], experimentId: '' }));
    expect(html).toContain('results.not-measured.title');
    expect(html).toContain('results.not-measured.desc');
    expect(html).toContain('results.not-measured.how');
    expect(html).toContain('results.not-measured.add-goals');
  });

  it('says to a group without goals which SDKs return the reason', () => {
    const html = render(group({ goalIds: [], experimentId: '' }));
    expect(html.indexOf('results.not-measured.sdk')).toBeGreaterThan(
      html.indexOf('results.not-measured.how')
    );
  });

  it('does not offer goals to a stopped group without goals', () => {
    const html = render(
      group({ goalIds: [], experimentId: '', status: 'STOPPED' })
    );
    expect(html).toContain('results.not-measured.how');
    expect(html).not.toContain('results.not-measured.add-goals');
  });

  it('has no result yet for a group with goals that has not started', () => {
    const html = render(group({ status: 'WAITING', experimentId: '' }));
    expect(html).toContain('results.not-started.title');
    expect(panels(html)).toEqual([]);
  });

  it('says why a serving group with goals has no result', () => {
    const html = render(group({ experimentId: '' }));
    expect(html).toContain('results.no-experiment.serving');
    expect(panels(html)).toEqual([]);
  });

  it('says that a stopped group with goals was not measured', () => {
    const html = render(group({ status: 'STOPPED', experimentId: '' }));
    expect(html).toContain('results.no-experiment.stopped');
  });

  it('shows the whole period alone before the analysis period', () => {
    const html = render(group());
    expect(panels(html)).toEqual(['WHOLE_PERIOD:exp-whole']);
    expect(html).not.toContain('xxl:grid-cols-2');
    expect(html).not.toContain('results.missing');
    expect(html).toContain('target-flags');
    expect(html).toContain('reading-card');
  });

  it('shows both results side by side, the whole period first', () => {
    const html = render(
      group({
        status: 'ANALYSIS',
        analysisExperimentId: 'exp-analysis',
        analysisStartedAt: '2000'
      })
    );
    expect(panels(html)).toEqual([
      'WHOLE_PERIOD:exp-whole',
      'ANALYSIS_PERIOD:exp-analysis'
    ]);
    expect(html).toContain('xxl:grid-cols-2');
  });

  it('says that a group measured from its analysis period has no whole period', () => {
    const html = render(
      group({
        status: 'ANALYSIS',
        experimentId: '',
        analysisExperimentId: 'exp-analysis',
        analysisStartedAt: '2000'
      })
    );
    expect(panels(html)).toEqual(['ANALYSIS_PERIOD:exp-analysis']);
    expect(html).toContain('results.missing.whole-period');
  });

  it('says that the analysis period has no result of its own', () => {
    const fields = { analysisStartedAt: '2000' };
    expect(render(group({ ...fields, status: 'ANALYSIS' }))).toContain(
      'results.missing.analysis-period-serving'
    );
    expect(render(group({ ...fields, status: 'STOPPED' }))).toContain(
      'results.missing.analysis-period-stopped'
    );
  });

  it('labels the results of a group by user segment as observational', () => {
    const html = render(group({ assignmentType: 'SEGMENT' }));
    expect(html).toContain(
      '<aside data-type="warning">results.observational.title</aside>'
    );
  });

  it('does not label the results of a group by percentage as observational', () => {
    expect(render(group())).not.toContain('results.observational');
  });
});
