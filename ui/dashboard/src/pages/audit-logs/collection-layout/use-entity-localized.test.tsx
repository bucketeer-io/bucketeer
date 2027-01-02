import { renderToStaticMarkup } from 'react-dom/server';
import enCommon from '@locales/en/common.json';
import enTable from '@locales/en/table.json';
import jaCommon from '@locales/ja/common.json';
import jaTable from '@locales/ja/table.json';
import { describe, expect, it, vi } from 'vitest';
import { DomainEventEntityType } from '@types';
import useEntityLocalized from './use-entity-localized';

let currentLanguage: 'en' | 'ja' = 'en';

type LocaleTree = { [key: string]: string | LocaleTree };

const lookup = (tree: LocaleTree, key: string): string => {
  let node: string | LocaleTree | undefined = tree;
  for (const part of key.split('.')) {
    if (!node || typeof node === 'string') return key;
    node = node[part];
  }
  return typeof node === 'string' ? node : key;
};

vi.mock('i18n', () => ({
  getLanguage: () => currentLanguage,
  useTranslation: () => ({
    t: (rawKey: string) => {
      const [ns, key] = rawKey.includes(':')
        ? rawKey.split(':', 2)
        : ['common', rawKey];
      const resources: Record<string, LocaleTree> =
        currentLanguage === 'ja'
          ? {
              common: jaCommon as unknown as LocaleTree,
              table: jaTable as unknown as LocaleTree
            }
          : {
              common: enCommon as unknown as LocaleTree,
              table: enTable as unknown as LocaleTree
            };
      return lookup(resources[ns] ?? {}, key);
    }
  })
}));

const resolveEntityLabel = (
  entityType: DomainEventEntityType,
  language: 'en' | 'ja'
) => {
  currentLanguage = language;
  let label = '';
  const Probe = () => {
    const { getEntityLocalized } = useEntityLocalized();
    label = getEntityLocalized(entityType);
    return null;
  };
  renderToStaticMarkup(<Probe />);
  return label;
};

describe('useEntityLocalized', () => {
  it.each([
    ['TEAM', 'Team', 'チーム'],
    [
      'SCHEDULED_FLAG_CHANGE',
      'Scheduled flag change',
      'スケジュールフラグ変更'
    ],
    ['FEATURE', 'Feature Flag', 'フィーチャーフラグ'],
    ['HOLDOUT_GROUP', 'Holdout group', 'ホールドアウトグループ']
  ] as [DomainEventEntityType, string, string][])(
    'localizes %s in English and Japanese',
    (entityType, english, japanese) => {
      expect(resolveEntityLabel(entityType, 'en')).toBe(english);
      expect(resolveEntityLabel(entityType, 'ja')).toBe(japanese);
    }
  );
});
