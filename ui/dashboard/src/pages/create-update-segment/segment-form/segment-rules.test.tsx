import { ReactNode } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { FormProvider, useForm } from 'react-hook-form';
import { describe, expect, it, vi } from 'vitest';
import SegmentRules from './segment-rules';

vi.mock('@icons', () => ({ IconClose: () => null, IconPlus: () => null }));
vi.mock('@queries/attribute-keys', () => ({
  useQueryAttributeKeys: () => ({ data: undefined })
}));
vi.mock('auth', () => ({
  useAuth: () => ({ consoleAccount: {} }),
  getCurrentEnvironment: () => ({ id: 'env-1' })
}));
vi.mock('hooks/use-options', () => ({
  default: () => ({ situationOptions: [] })
}));
vi.mock('i18n', () => ({
  useTranslation: () => ({ t: (key: string) => key })
}));
vi.mock('react-i18next', () => ({
  Trans: ({ i18nKey }: { i18nKey: string }) => i18nKey
}));
vi.mock('pages/feature-flag-details/targeting/types', () => ({
  RuleClauseType: { COMPARE: 'compare', DATE: 'date' }
}));
vi.mock('pages/user-segments/utils', () => ({ createSegmentRule: vi.fn() }));
vi.mock('components/button', () => ({
  default: ({ children }: { children: ReactNode }) => (
    <button type="button">{children}</button>
  )
}));
vi.mock('components/icon', () => ({ default: () => null }));
vi.mock('elements/rule-clauses-form', () => ({
  default: () => <input name="clause" />
}));

const Rules = ({ disabled, rules }: { disabled: boolean; rules: object[] }) => {
  const form = useForm({ defaultValues: { rules } });
  return (
    <FormProvider {...form}>
      <SegmentRules disabled={disabled} />
    </FormProvider>
  );
};

const render = (disabled: boolean, rules: object[] = [{ clauses: [] }]) =>
  renderToStaticMarkup(<Rules disabled={disabled} rules={rules} />);

describe('the rules of a segment that cannot be changed', () => {
  it('keep the keyboard out as well as the pointer', () => {
    const html = render(true);
    // The whole section is inert: its controls take no focus and no input.
    expect(html).toMatch(/^<div inert=""/);
    expect(html).toContain('pointer-events-none');
    // The controls it shuts off are inside it.
    expect(html).toContain('<input name="clause"/>');
    expect(html).toContain('form:segment-rules.add-rule');
  });

  it('are shut off without any rule too', () => {
    expect(render(true, [])).toMatch(/^<div inert=""/);
  });
});

describe('the rules of a segment that can be changed', () => {
  it('take the keyboard and the pointer', () => {
    const html = render(false);
    expect(html).not.toContain('inert');
    expect(html).not.toContain('pointer-events-none');
  });
});
