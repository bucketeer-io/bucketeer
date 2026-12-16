import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { Experiment, SrmResult, SrmStatus } from '@types';
import SrmBanner from '.';

vi.mock('i18n', () => ({
  useTranslation: () => ({
    t: (key: string, values?: Record<string, string>) =>
      values ? `${key}(${Object.values(values).join(',')})` : key
  })
}));
vi.mock('@icons', () => ({
  IconAlert: () => null,
  IconChevronDown: () => null,
  IconInfoFilled: () => null
}));
vi.mock('components/icon', () => ({ default: () => null }));
vi.mock('./srm-variations-table', () => ({ default: () => null }));

const experiment = (kind: Experiment['kind']) =>
  ({ kind, variations: [] }) as unknown as Experiment;

const srmResult = (fields: Partial<SrmResult>) =>
  ({
    status: SrmStatus.Ok,
    pValue: 0.5,
    chiSquare: 0.4,
    degreesOfFreedom: '1',
    threshold: 0.001,
    skipReason: '',
    variations: [],
    ...fields
  }) as SrmResult;

const render = (kind: Experiment['kind'], result: SrmResult) =>
  renderToStaticMarkup(
    <SrmBanner srmResult={result} experiment={experiment(kind)} />
  );

const mismatch = srmResult({ status: SrmStatus.Mismatch, pValue: 0.0000001 });

describe('the SRM banner of a result', () => {
  it('describes a mismatch of a holdout group by its equal split', () => {
    const html = render('HOLDOUT', mismatch);
    expect(html).toContain('table:results.holdout.srm.mismatch-desc');
    expect(html).toContain('table:results.holdout.srm.mismatch-cause');
    expect(html).not.toContain('table:results.srm.mismatch-desc');
  });

  it('describes a mismatch of an experiment of a flag by its rollout', () => {
    const html = render('KIND_EXPERIMENT', mismatch);
    expect(html).toContain('table:results.srm.mismatch-desc');
    expect(html).not.toContain('table:results.holdout');
  });

  it('shows why the check is skipped for a group by user segment', () => {
    const html = render(
      'HOLDOUT',
      srmResult({
        status: SrmStatus.Skipped,
        skipReason:
          'holdout group assigns users by segment (no expected split to test against)'
      })
    );
    expect(html).toContain(
      'table:results.srm.skipped-prefix(table:results.srm.reason.holdout-not-hash)'
    );
  });

  it('keeps the numbers of a skip reason after its text', () => {
    const html = render(
      'HOLDOUT',
      srmResult({
        status: SrmStatus.Skipped,
        skipReason:
          'total observed users below the minimum required for a reliable chi-square test (got 37, need >= 100)'
      })
    );
    expect(html).toContain(
      'table:results.srm.reason.insufficient-samples (got 37, need &gt;= 100)'
    );
  });

  it('shows nothing for a result without an SRM check', () => {
    expect(render('HOLDOUT', srmResult({ status: SrmStatus.Unknown }))).toBe(
      ''
    );
  });
});
