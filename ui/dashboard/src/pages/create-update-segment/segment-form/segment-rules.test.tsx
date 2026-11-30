import { renderToStaticMarkup } from 'react-dom/server';
import { FormProvider, useForm } from 'react-hook-form';
import { describe, expect, it, vi } from 'vitest';
import SegmentRules from './segment-rules';

// The rules are rendered with their real controls. Only what reaches outside
// the component is replaced: the account, the texts, the icons and the
// requests.
vi.mock('@icons', () => ({
  IconChecked: () => null,
  IconClose: () => null,
  IconInfo: () => null,
  IconPlus: () => null,
  IconTrash: () => null,
  IconCalendar: () => null,
  IconSearch: () => null
}));
vi.mock('@queries/attribute-keys', () => ({
  useQueryAttributeKeys: () => ({ data: { userAttributeKeys: ['country'] } })
}));
vi.mock('auth', () => ({
  useAuth: () => ({ consoleAccount: {} }),
  getCurrentEnvironment: () => ({ id: 'env-1', urlCode: 'production' })
}));
vi.mock('hooks/use-options', () => ({
  default: () => ({
    situationOptions: [
      { label: 'Compare', value: 'compare' },
      { label: 'Date', value: 'date' }
    ],
    conditionerCompareOptions: [{ label: 'equals', value: 'EQUALS' }],
    conditionerDateOptions: [{ label: 'before', value: 'BEFORE' }]
  })
}));
vi.mock('hooks/use-user-segments-loading-more', () => ({
  useUserSegmentsLoader: () => ({})
}));
vi.mock('i18n', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
  getLanguage: () => 'en',
  Language: { ENGLISH: 'en', JAPANESE: 'ja' }
}));
vi.mock('react-i18next', () => ({
  Trans: ({ i18nKey }: { i18nKey: string }) => i18nKey,
  useTranslation: () => ({ t: (key: string) => key })
}));
vi.mock('pages/feature-flag-details/targeting/individual-rule', () => ({
  UserMessage: () => null
}));
vi.mock('pages/feature-flag-details/targeting/types', () => ({
  RuleClauseType: {
    COMPARE: 'compare',
    SEGMENT: 'segment',
    DATE: 'date',
    FEATURE_FLAG: 'feature-flag'
  }
}));
vi.mock('pages/feature-flags/collection-layout/elements', () => ({
  FlagVariationPolygon: () => null
}));
vi.mock('elements/feature-flag-status', () => ({ default: () => null }));
vi.mock('components/date-time-picker/customize-header', () => ({
  default: () => null
}));

const compareClause = (id: string) => ({
  id,
  type: 'compare',
  attribute: 'country',
  operator: 'EQUALS',
  values: ['JP']
});
const dateClause = (id: string) => ({
  id,
  type: 'date',
  attribute: 'signed-up',
  operator: 'BEFORE',
  values: ['1800000000']
});
// Two rules, so that they can be moved, the first with two clauses, so that
// a clause can be removed.
const RULES = [
  { id: 'rule-1', clauses: [compareClause('c1'), dateClause('c2')] },
  { id: 'rule-2', clauses: [compareClause('c3')] }
];

const Rules = ({ disabled, rules }: { disabled: boolean; rules: object[] }) => {
  const form = useForm({ defaultValues: { rules } });
  return (
    <FormProvider {...form}>
      <SegmentRules disabled={disabled} />
    </FormProvider>
  );
};

const render = (disabled: boolean, rules: object[] = RULES) =>
  renderToStaticMarkup(<Rules disabled={disabled} rules={rules} />);

// The opening tags of the controls that take input.
const controlsOf = (html: string) =>
  html.match(/<(?:button|input|textarea|select)\b[^>]*>/g) || [];
// Hidden inputs carry a value for the form and take no input.
const isHidden = (tag: string) => /\btype="hidden"/.test(tag);
const isDisabled = (tag: string) => /\sdisabled=""/.test(tag);

describe('the rules of a segment that cannot be changed', () => {
  const html = render(true);

  it('have every control disabled', () => {
    const controls = controlsOf(html).filter(tag => !isHidden(tag));
    expect(controls.length).toBeGreaterThan(0);
    expect(controls.filter(tag => !isDisabled(tag))).toEqual([]);
  });

  it('offer nothing that moves or removes a rule', () => {
    // The handle that drags a rule takes the keyboard.
    expect(html).not.toContain('aria-roledescription="sortable"');
    // The arrows that move a rule and the icon that removes it.
    expect(html).not.toContain('cursor-pointer');
  });

  it('can still be read, by a screen reader too', () => {
    expect(html).toContain('country');
    expect(html).toContain('JP');
    expect(html).toContain('signed-up');
    expect(html).not.toContain('inert');
    expect(html).not.toContain('pointer-events-none');
  });

  it('do not offer a new rule when there is none', () => {
    const controls = controlsOf(render(true, []));
    expect(controls).toHaveLength(1);
    expect(controls.every(isDisabled)).toBe(true);
  });
});

describe('the rules of a segment that can be changed', () => {
  const html = render(false);

  it('have their controls enabled', () => {
    const controls = controlsOf(html).filter(tag => !isHidden(tag));
    expect(controls.filter(isDisabled)).toHaveLength(
      // Removing the only clause of the second rule is never offered.
      1
    );
  });

  it('offer to move and to remove a rule', () => {
    expect(html).toContain('aria-roledescription="sortable"');
    expect(html).toContain('cursor-pointer group');
  });
});
