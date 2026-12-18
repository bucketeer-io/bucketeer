import { ReactNode } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { BestVariation, FeatureVariation } from '@types';
import ConfidenceVariants from './confidence-variants';

vi.mock('i18n', () => ({
  useTranslation: () => ({ t: (key: string) => key })
}));
vi.mock('react-i18next', () => ({
  Trans: ({
    i18nKey,
    values
  }: {
    i18nKey: string;
    values: Record<string, string>;
  }) => `${i18nKey}(${Object.values(values).join(',')})`
}));
vi.mock('@icons', () => ({
  IconExperiment: () => null,
  IconInfo: () => null,
  IconOperationArrow: () => null,
  IconOutperformed: () => null
}));
vi.mock('components/icon', () => ({ default: () => null }));
vi.mock('components/button', () => ({
  default: ({ children }: { children: ReactNode }) => (
    <button>{children}</button>
  )
}));
vi.mock('components/tooltip', () => ({
  Tooltip: ({ trigger }: { trigger: ReactNode }) => <>{trigger}</>
}));

const variations = [
  { id: 'in_holdout', value: 'in_holdout', name: 'Held out' },
  { id: 'not_in_holdout', value: 'not_in_holdout', name: 'Not held out' }
] as FeatureVariation[];

const bestVariations: BestVariation[] = [
  { id: 'not_in_holdout', probability: 0.97, isBest: true }
];

const render = (safeToStop: boolean, onOpenRolloutVariant?: () => void) =>
  renderToStaticMarkup(
    <ConfidenceVariants
      bestVariations={bestVariations}
      variations={variations}
      safeToStop={safeToStop}
      onOpenRolloutVariant={onOpenRolloutVariant}
    />
  );

describe('the verdict of a goal result', () => {
  it('offers no rollout for a result that has nothing to roll out', () => {
    [true, false].forEach(safeToStop => {
      const html = render(safeToStop);
      expect(html).not.toContain('results.rollout-variant');
      expect(html).not.toContain('results.status-safe');
    });
  });

  it('says that the evidence is enough instead of ready to roll out', () => {
    expect(render(true)).toContain('results.holdout.status-safe');
    expect(render(false)).toContain('results.status-monitoring');
  });

  it('names the variation by its label', () => {
    expect(render(true)).toContain(
      'table:results.variant-chance-beats-baseline(Not held out,97.0%)'
    );
  });

  it('offers the rollout for an experiment of a flag', () => {
    const html = render(true, () => {});
    expect(html).toContain('results.rollout-variant');
    expect(html).toContain('results.status-safe');
    expect(html).not.toContain('results.holdout.status-safe');
  });

  it('says an ended iteration has not enough evidence', () => {
    const html = renderToStaticMarkup(
      <ConfidenceVariants
        bestVariations={bestVariations}
        variations={variations}
        safeToStop={false}
        isFinished
      />
    );
    expect(html).toContain('results.status-ended');
    expect(html).not.toContain('results.status-monitoring');
  });
});
