import { describe, expect, it } from 'vitest';
import {
  EnvironmentUpdateFormValues,
  toEnvironmentUpdatePayload
} from './utils';

const makeValues = (
  overrides?: Partial<EnvironmentUpdateFormValues>
): EnvironmentUpdateFormValues => ({
  name: 'dev',
  description: 'desc',
  requireComment: false,
  autoArchiveEnabled: false,
  autoArchiveUnusedDays: 7,
  autoArchiveCheckCodeRefs: false,
  ...overrides
});

describe('toEnvironmentUpdatePayload', () => {
  const cases: {
    name: string;
    values: EnvironmentUpdateFormValues;
    expected: Record<string, unknown>;
  }[] = [
    {
      name: 'omits auto-archive settings when auto-archive stays disabled',
      values: makeValues({ requireComment: true }),
      expected: {
        id: 'env-id',
        name: 'dev',
        description: 'desc',
        requireComment: true,
        autoArchiveEnabled: false
      }
    },
    {
      name: 'omits auto-archive settings when disabling auto-archive',
      values: makeValues({
        autoArchiveEnabled: false,
        autoArchiveUnusedDays: 30,
        autoArchiveCheckCodeRefs: true
      }),
      expected: {
        id: 'env-id',
        name: 'dev',
        description: 'desc',
        requireComment: false,
        autoArchiveEnabled: false
      }
    },
    {
      name: 'sends auto-archive settings when auto-archive is enabled',
      values: makeValues({
        autoArchiveEnabled: true,
        autoArchiveUnusedDays: 30,
        autoArchiveCheckCodeRefs: true
      }),
      expected: {
        id: 'env-id',
        name: 'dev',
        description: 'desc',
        requireComment: false,
        autoArchiveEnabled: true,
        autoArchiveUnusedDays: 30,
        autoArchiveCheckCodeRefs: true
      }
    }
  ];

  it.each(cases)('$name', ({ values, expected }) => {
    expect(toEnvironmentUpdatePayload('env-id', values)).toStrictEqual(
      expected
    );
  });

  it('never sends days or code refs without enabling auto-archive', () => {
    const payload = toEnvironmentUpdatePayload('env-id', makeValues());
    expect(payload).not.toHaveProperty('autoArchiveUnusedDays');
    expect(payload).not.toHaveProperty('autoArchiveCheckCodeRefs');
  });
});
