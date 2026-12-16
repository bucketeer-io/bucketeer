import { describe, expect, it } from 'vitest';
import enHoldout from './en/holdout.json';
import enTable from './en/table.json';
import jaTable from './ja/table.json';

type Tree = { [key: string]: string | Tree };

// The texts of a locale file by their dotted key.
const flatten = (tree: Tree, prefix = ''): Record<string, string> =>
  Object.entries(tree).reduce<Record<string, string>>((texts, [key, value]) => {
    if (typeof value === 'string') texts[`${prefix}${key}`] = value;
    else Object.assign(texts, flatten(value, `${prefix}${key}.`));
    return texts;
  }, {});

const placeholders = (text: string) =>
  [...text.matchAll(/{{(\w+)}}/g)].map(match => match[1]).sort();

describe('the texts of an experiment result', () => {
  const en = flatten(enTable.results);
  const ja = flatten(jaTable.results);

  it('has every key in both locales', () => {
    expect(Object.keys(ja).sort()).toEqual(Object.keys(en).sort());
  });

  it('interpolates the same values in both locales', () => {
    Object.keys(en).forEach(key =>
      expect({ key, values: placeholders(ja[key]) }).toEqual({
        key,
        values: placeholders(en[key])
      })
    );
  });

  it('has no empty text', () => {
    [en, ja].forEach(texts =>
      Object.values(texts).forEach(text => expect(text.trim()).not.toBe(''))
    );
  });

  it('has the texts of the result of a holdout group', () => {
    [
      'holdout.evaluation-user-tooltip',
      'holdout.no-goal-events',
      'holdout.status-safe',
      'holdout.srm.mismatch-desc',
      'holdout.srm.mismatch-cause',
      'holdout.srm.expected-users-tooltip',
      'holdout.srm.expected-weight-tooltip'
    ].forEach(key => expect(en).toHaveProperty([key]));
  });
});

describe('the texts of the Results tab of a holdout group', () => {
  const sources = import.meta.glob<string>(
    '../pages/holdout-group-details/results/*.tsx',
    { query: '?raw', import: 'default', eager: true }
  );
  const en = flatten(enHoldout);
  // The keys the components of the tab pass to the translation function.
  const usedKeys = Object.entries(sources)
    .filter(([path]) => !path.includes('.test.'))
    .flatMap(([, source]) =>
      [...source.matchAll(/'((?:results|flags|tabs)\.[\w.-]+)'/g)].map(
        match => match[1]
      )
    );

  it('reads the components of the tab', () => {
    expect(usedKeys.length).toBeGreaterThan(30);
  });

  it('has a text for every key the tab uses', () => {
    usedKeys.forEach(key => expect(en).toHaveProperty([key]));
  });

  it('uses every text of the tab', () => {
    Object.keys(en)
      .filter(key => key.startsWith('results.'))
      .forEach(key => expect(usedKeys).toContain(key));
  });
});
