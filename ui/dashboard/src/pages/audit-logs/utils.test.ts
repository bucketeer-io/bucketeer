import enTable from '@locales/en/table.json';
import jaTable from '@locales/ja/table.json';
import { describe, expect, it } from 'vitest';
import { AuditLog, AuditLogEditor, DomainEventType } from '@types';
import {
  convertJSONToRender,
  fillEditorAvatars,
  formatJSONWithIndent,
  getActionText,
  getAuditLogTitleKey,
  getPathName,
  resolveAuditLogEntityId,
  resolveAuditLogEntityName
} from './utils';

const KEY_COLOR = '#e439ac';
const STRING_COLOR = '#40BF42';
const NUMBER_COLOR = '#64748B';

const render = (value: unknown) =>
  convertJSONToRender(formatJSONWithIndent(JSON.stringify(value))) ?? '';

// Removes the <span> wrappers that convertJSONToRender adds for highlighting,
// leaving only the text that came from the JSON input.
const stripHighlightSpans = (html: string) =>
  html.replace(/<span style="color: #[0-9A-Fa-f]{6}">|<\/span>/g, '');

const countMatches = (text: string, pattern: RegExp) =>
  (text.match(pattern) ?? []).length;

describe('convertJSONToRender', () => {
  it('returns null for empty input', () => {
    expect(convertJSONToRender(null)).toBeNull();
    expect(convertJSONToRender('')).toBeNull();
  });

  it('highlights keys, string values and numeric values', () => {
    const html = render({ name: 'flag', version: 3 });

    expect(html).toContain(`<span style="color: ${KEY_COLOR}">"name"</span>`);
    expect(html).toContain(
      `<span style="color: ${STRING_COLOR}">"flag"</span>`
    );
    expect(html).toContain(`<span style="color: ${NUMBER_COLOR}">3</span>`);
  });

  it('adds nothing but the highlighting spans to plain JSON', () => {
    const json = formatJSONWithIndent(
      JSON.stringify({
        id: 'feature-1',
        name: 'flag',
        description: 'A plain description, with punctuation: 1, 2, 3.',
        enabled: true,
        tags: ['web', 'ios'],
        version: 12,
        archived: null,
        variations: [{ id: 'a', value: 'true' }]
      })
    );

    expect(json).not.toBeNull();
    expect(stripHighlightSpans(convertJSONToRender(json) ?? '')).toBe(json);
  });

  it('renders an element in a string value as text', () => {
    const html = render({ description: '<img src=x onerror=alert(1)>' });

    expect(html).not.toContain('<img');
    expect(html).toContain(
      `<span style="color: ${STRING_COLOR}">"&lt;img src=x onerror=alert(1)&gt;"</span>`
    );
    expect(stripHighlightSpans(html)).not.toMatch(/[<>]/);
  });

  it('renders an element in a key as text', () => {
    const html = render({ '<b>name</b>': 'flag' });

    expect(html).not.toContain('<b>');
    expect(html).toContain(
      `<span style="color: ${KEY_COLOR}">"&lt;b&gt;name&lt;/b&gt;"</span>`
    );
    expect(stripHighlightSpans(html)).not.toMatch(/[<>]/);
  });

  it('cannot close a highlighting span from inside a value', () => {
    const html = render({
      description: '</span><script>alert(1)</script><span>'
    });

    expect(html).not.toContain('<script');
    expect(html).toContain('&lt;/span&gt;&lt;script&gt;');
    expect(countMatches(html, /<\/span>/g)).toBe(
      countMatches(html, /<span style=/g)
    );
    expect(stripHighlightSpans(html)).not.toMatch(/[<>]/);
  });

  it('shows character references in the data literally', () => {
    const html = render({ description: 'a &lt; b & c &#60;' });

    expect(html).toContain(
      `<span style="color: ${STRING_COLOR}">"a &amp;lt; b &amp; c &amp;#60;"</span>`
    );
  });

  it('keeps highlighting a value that mixes escaped quotes and markup', () => {
    const html = render({ description: 'say "<hi>" & bye', count: 2 });

    expect(html).toContain(
      `<span style="color: ${STRING_COLOR}">"say \\"&lt;hi&gt;\\" &amp; bye"</span>`
    );
    expect(html).toContain(`<span style="color: ${NUMBER_COLOR}">2</span>`);
    expect(stripHighlightSpans(html)).not.toMatch(/[<>]/);
  });

  it('escapes every line of a multi-line document', () => {
    const html = render({
      name: '<i>one</i>',
      nested: { description: '<i>two</i>', values: ['<i>three</i>'] }
    });

    expect(html).not.toContain('<i>');
    expect(countMatches(html, /&lt;i&gt;/g)).toBe(3);
    expect(countMatches(html, /&lt;\/i&gt;/g)).toBe(3);
    expect(stripHighlightSpans(html)).not.toMatch(/[<>]/);
  });
});

const HOLDOUT_GROUP_EVENT_TYPES: DomainEventType[] = [
  'HOLDOUT_GROUP_CREATED',
  'HOLDOUT_GROUP_UPDATED',
  'HOLDOUT_GROUP_FEATURE_ADDED',
  'HOLDOUT_GROUP_FEATURE_REMOVED',
  'HOLDOUT_GROUP_STARTED',
  'HOLDOUT_GROUP_ANALYSIS_STARTED',
  'HOLDOUT_GROUP_STOPPED',
  'HOLDOUT_GROUP_ARCHIVED',
  'HOLDOUT_GROUP_DELETED',
  'HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED',
  'HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED'
];

// The holdout group events whose title is a sentence of its own.
const HOLDOUT_GROUP_OWN_TITLE_KEYS: Partial<Record<DomainEventType, string>> = {
  HOLDOUT_GROUP_FEATURE_ADDED: 'table:audit-log-title-holdout-feature-added',
  HOLDOUT_GROUP_FEATURE_REMOVED:
    'table:audit-log-title-holdout-feature-removed',
  HOLDOUT_GROUP_ANALYSIS_STARTED:
    'table:audit-log-title-holdout-analysis-started',
  HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED:
    'table:audit-log-title-holdout-coverage-entry-dismissed',
  HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED:
    'table:audit-log-title-holdout-coverage-entry-restored'
};

describe('getActionText', () => {
  it.each([
    ['HOLDOUT_GROUP_CREATED', 'created', '作成'],
    ['HOLDOUT_GROUP_UPDATED', 'updated', '更新'],
    ['HOLDOUT_GROUP_STARTED', 'started', '開始'],
    ['HOLDOUT_GROUP_STOPPED', 'stopped', '停止'],
    ['HOLDOUT_GROUP_ARCHIVED', 'archived', 'アーカイブ'],
    ['HOLDOUT_GROUP_DELETED', 'deleted', '削除']
  ] as [DomainEventType, string, string][])(
    'says what %s did to the holdout group',
    (type, english, japanese) => {
      expect(getActionText(type, false)).toBe(english);
      expect(getActionText(type, true)).toBe(japanese);
    }
  );

  it('says started and stopped for the other entities too', () => {
    expect(getActionText('EXPERIMENT_STARTED', false)).toBe('started');
    expect(getActionText('EXPERIMENT_STOPPED', true)).toBe('停止');
    expect(getActionText('PROGRESSIVE_ROLLOUT_STOPPED', false)).toBe('stopped');
  });

  it('says updated for a type that has no verb of its own', () => {
    expect(getActionText('FEATURE_RENAMED', false)).toBe('updated');
    expect(getActionText('FEATURE_RENAMED', true)).toBe('更新');
    // Recorded on the flag as well, where the common title is used.
    expect(getActionText('HOLDOUT_GROUP_FEATURE_ADDED', false)).toBe('updated');
    expect(getActionText('HOLDOUT_GROUP_FEATURE_REMOVED', true)).toBe('更新');
  });
});

describe('getAuditLogTitleKey', () => {
  it('uses the common title for an event that fits it', () => {
    HOLDOUT_GROUP_EVENT_TYPES.filter(
      type => !HOLDOUT_GROUP_OWN_TITLE_KEYS[type]
    ).forEach(type =>
      expect(getAuditLogTitleKey(type, 'HOLDOUT_GROUP', true)).toBe(
        'table:audit-log-title'
      )
    );
    expect(getAuditLogTitleKey('FEATURE_UPDATED', 'FEATURE', true)).toBe(
      'table:audit-log-title'
    );
  });

  it('uses a sentence of its own for the other holdout group events', () => {
    Object.entries(HOLDOUT_GROUP_OWN_TITLE_KEYS).forEach(([type, key]) =>
      expect(
        getAuditLogTitleKey(type as DomainEventType, 'HOLDOUT_GROUP', true)
      ).toBe(key)
    );
  });

  it('keeps the common title for the event recorded on the flag', () => {
    expect(
      getAuditLogTitleKey('HOLDOUT_GROUP_FEATURE_ADDED', 'FEATURE', true)
    ).toBe('table:audit-log-title');
    expect(
      getAuditLogTitleKey('HOLDOUT_GROUP_FEATURE_REMOVED', 'FEATURE', true)
    ).toBe('table:audit-log-title');
  });

  it('uses the title without an entity when there is no entity data', () => {
    expect(
      getAuditLogTitleKey('HOLDOUT_GROUP_FEATURE_ADDED', 'HOLDOUT_GROUP', false)
    ).toBe('table:audit-log-title-no-entity');
    expect(getAuditLogTitleKey('FEATURE_UPDATED', 'FEATURE', false)).toBe(
      'table:audit-log-title-no-entity'
    );
  });

  it('has every title in both locales, with the same values and the link', () => {
    const placeholders = (text: string) =>
      [...text.matchAll(/{{(\w+)}}/g)].map(match => match[1]).sort();
    const en = enTable as Record<string, unknown>;
    const ja = jaTable as Record<string, unknown>;

    Object.values(HOLDOUT_GROUP_OWN_TITLE_KEYS).forEach(titleKey => {
      const key = titleKey.replace('table:', '');
      [en[key], ja[key]].forEach(text => {
        expect(typeof text).toBe('string');
        expect(placeholders(text as string)).toEqual([
          'entityName',
          'entityType',
          'username'
        ]);
        expect(text).toContain('<b>{{username}}</b>');
        expect(text).toContain('<highlight>{{entityName}}</highlight>');
      });
    });
  });
});

describe('getPathName', () => {
  it('leads to the overview of the holdout group', () => {
    expect(getPathName('hg-1', 'HOLDOUT_GROUP')).toBe(
      '/holdouts/hg-1/overview'
    );
    HOLDOUT_GROUP_EVENT_TYPES.filter(
      type => !type.includes('COVERAGE_ENTRY')
    ).forEach(type =>
      expect(getPathName('hg-1', 'HOLDOUT_GROUP', type)).toBe(
        '/holdouts/hg-1/overview'
      )
    );
  });

  it('leads to the coverage report for a coverage event', () => {
    expect(
      getPathName(
        'hg-1',
        'HOLDOUT_GROUP',
        'HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED'
      )
    ).toBe('/holdouts/hg-1/coverage-report');
    expect(
      getPathName(
        'hg-1',
        'HOLDOUT_GROUP',
        'HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED'
      )
    ).toBe('/holdouts/hg-1/coverage-report');
  });

  it('leads nowhere without an ID', () => {
    expect(getPathName(undefined, 'HOLDOUT_GROUP')).toBeNull();
    expect(
      getPathName('', 'HOLDOUT_GROUP', 'HOLDOUT_GROUP_STARTED')
    ).toBeNull();
  });

  it('leaves the path of a flag as it was for the event recorded on it', () => {
    expect(
      getPathName('flag-1', 'FEATURE', 'HOLDOUT_GROUP_FEATURE_ADDED')
    ).toBe('/features/flag-1/targeting');
  });
});

describe('resolveAuditLogEntityId', () => {
  const auditLog = { entityId: 'hg-1' };

  it('takes the ID of the entity data', () => {
    expect(
      resolveAuditLogEntityId(auditLog, { id: 'hg-2', name: 'FY27 H1' })
    ).toBe('hg-2');
  });

  it('takes the ID of the group from a coverage dismissal', () => {
    expect(
      resolveAuditLogEntityId(auditLog, {
        holdout_group_id: 'hg-3',
        feature_id: 'flag-1'
      })
    ).toBe('hg-3');
  });

  it('falls back to the ID of the entity of the audit log', () => {
    expect(resolveAuditLogEntityId(auditLog, null)).toBe('hg-1');
    expect(resolveAuditLogEntityId(auditLog, { name: 'FY27 H1' })).toBe('hg-1');
    expect(resolveAuditLogEntityId(auditLog, { id: '' })).toBe('hg-1');
  });

  it('has no ID when none is known', () => {
    expect(resolveAuditLogEntityId({ entityId: '' }, null)).toBeUndefined();
  });
});

describe('resolveAuditLogEntityName', () => {
  it('takes the name of the holdout group', () => {
    expect(
      resolveAuditLogEntityName(
        { type: 'HOLDOUT_GROUP_UPDATED', entityType: 'HOLDOUT_GROUP' },
        { id: 'hg-1', name: 'FY27 H1' }
      )
    ).toBe('FY27 H1');
  });

  it('takes the ID of the flag of a coverage entry', () => {
    const dismissal = {
      holdout_group_id: 'hg-1',
      feature_id: 'flag-1',
      note: 'Left out on purpose'
    };

    expect(
      resolveAuditLogEntityName(
        {
          type: 'HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED',
          entityType: 'HOLDOUT_GROUP'
        },
        dismissal
      )
    ).toBe('flag-1');
    expect(
      resolveAuditLogEntityName(
        {
          type: 'HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED',
          entityType: 'HOLDOUT_GROUP'
        },
        dismissal
      )
    ).toBe('flag-1');
  });

  it('keeps the name of the other entities', () => {
    expect(
      resolveAuditLogEntityName(
        { type: 'FEATURE_UPDATED', entityType: 'FEATURE' },
        { id: 'flag-1', name: 'New checkout' }
      )
    ).toBe('New checkout');
    expect(
      resolveAuditLogEntityName(
        { type: 'FLAG_TRIGGER_CREATED', entityType: 'FLAG_TRIGGER' },
        { id: 'trigger-1', feature_name: 'New checkout' }
      )
    ).toBe('New checkout');
    expect(
      resolveAuditLogEntityName(
        { type: 'HOLDOUT_GROUP_FEATURE_ADDED', entityType: 'FEATURE' },
        { id: 'flag-1', name: 'New checkout', feature_id: 'other' }
      )
    ).toBe('New checkout');
  });

  it('has no name without entity data', () => {
    expect(
      resolveAuditLogEntityName(
        { type: 'HOLDOUT_GROUP_DELETED', entityType: 'HOLDOUT_GROUP' },
        null
      )
    ).toBe('');
  });
});

describe('fillEditorAvatars', () => {
  const row = (id: string, editor: Partial<AuditLogEditor>) =>
    ({
      id,
      editor: { avatarImage: '', avatarFileType: '', ...editor }
    }) as AuditLog;

  it("copies each editor's avatar from their first row to their other rows", () => {
    const rows = [
      row('1', {
        email: 'a@example.com',
        avatarImage: 'AAA',
        avatarFileType: 'image/png'
      }),
      row('2', {
        email: 'b@example.com',
        avatarImage: 'BBB',
        avatarFileType: 'image/jpeg'
      }),
      row('3', { email: 'a@example.com' }),
      row('4', { email: 'b@example.com' })
    ];
    const filled = fillEditorAvatars(rows);
    expect(filled.map(r => r.editor.avatarImage)).toEqual([
      'AAA',
      'BBB',
      'AAA',
      'BBB'
    ]);
    expect(filled.map(r => r.editor.avatarFileType)).toEqual([
      'image/png',
      'image/jpeg',
      'image/png',
      'image/jpeg'
    ]);
    expect(filled[2].editor.email).toBe('a@example.com');
  });

  it('leaves editors without any avatar on the page empty', () => {
    const rows = [
      row('1', {
        email: 'a@example.com',
        avatarImage: 'AAA',
        avatarFileType: 'image/png'
      }),
      row('2', { email: 'c@example.com' })
    ];
    expect(fillEditorAvatars(rows)[1].editor.avatarImage).toBe('');
  });

  it('does not change the rows it is given', () => {
    const rows = [
      row('1', {
        email: 'a@example.com',
        avatarImage: 'AAA',
        avatarFileType: 'image/png'
      }),
      row('2', { email: 'a@example.com' })
    ];
    fillEditorAvatars(rows);
    expect(rows[1].editor.avatarImage).toBe('');
  });

  it('returns the same array when no row has an avatar', () => {
    const rows = [row('1', { email: 'a@example.com' })];
    expect(fillEditorAvatars(rows)).toBe(rows);
  });
});
