import { describe, expect, it } from 'vitest';
import enHoldout from './en/holdout.json';
import jaHoldout from './ja/holdout.json';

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

describe('the texts of the holdout groups page', () => {
  const en = flatten(enHoldout);
  const ja = flatten(jaHoldout);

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
});
