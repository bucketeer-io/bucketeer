import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { DomainEventEntityMap } from '@types';
import EntityTypeDropdown from './index';

vi.mock('react-i18next', () => ({
  Trans: ({ i18nKey }: { i18nKey: string }) => <span>{i18nKey}</span>
}));

vi.mock('i18n', () => ({
  useTranslation: () => ({ t: (key: string) => key })
}));

vi.mock('components/dropdown', () => ({
  default: ({
    options
  }: {
    options: { value: string | number; label: string }[];
  }) => (
    <select>
      {options.map(option => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </select>
  )
}));

describe('EntityTypeDropdown', () => {
  it('includes Scheduled flag change and omits Team for environment users', () => {
    const html = renderToStaticMarkup(
      <EntityTypeDropdown
        isSystemAdmin={false}
        isOrganizationAdmin={false}
        onChangeFilters={vi.fn()}
      />
    );

    expect(html).toContain(
      '<option value="20">source-type.scheduled-flag-change</option>'
    );
    expect(html).not.toContain('source-type.team');
  });

  it('includes Team alongside organization-level options for organization admins', () => {
    const html = renderToStaticMarkup(
      <EntityTypeDropdown
        isSystemAdmin={false}
        isOrganizationAdmin={true}
        onChangeFilters={vi.fn()}
      />
    );

    expect(html).toContain('<option value="19">source-type.team</option>');
    expect(html).toContain(
      '<option value="20">source-type.scheduled-flag-change</option>'
    );
    expect(DomainEventEntityMap.TEAM).toBe(19);
    expect(DomainEventEntityMap.SCHEDULED_FLAG_CHANGE).toBe(20);
  });
});
