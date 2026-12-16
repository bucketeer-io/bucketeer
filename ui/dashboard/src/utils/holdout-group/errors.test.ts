import enHoldout from '@locales/en/holdout.json';
import jaHoldout from '@locales/ja/holdout.json';
import { describe, expect, it } from 'vitest';
import {
  isHoldoutMessageKey,
  parseHoldoutError,
  resolveHoldoutErrorMessage
} from './errors';

const apiError = (message: string, messageKey?: string) => ({
  response: {
    data: {
      code: 9,
      message,
      details: messageKey
        ? [
            {
              reason: 'FAILED_PRECONDITION',
              domain: 'holdout.bucketeer.io',
              metadata: { messageKey }
            }
          ]
        : []
    }
  }
});

describe('parseHoldoutError', () => {
  it('names the group an overlapping period belongs to', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:period overlaps holdout group Q1 program (5f0c1c2e-1b1a-4f0e-9d3a-0a1b2c3d4e5f)',
          'HoldoutPeriodOverlap'
        )
      )
    ).toEqual({
      messageKey: 'HoldoutPeriodOverlap',
      values: {
        groupName: 'Q1 program',
        groupId: '5f0c1c2e-1b1a-4f0e-9d3a-0a1b2c3d4e5f'
      },
      serverMessage:
        'period overlaps holdout group Q1 program (5f0c1c2e-1b1a-4f0e-9d3a-0a1b2c3d4e5f)'
    });
  });

  it('reads a group name that holds parentheses', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:period overlaps holdout group Growth (H2) (id-1)',
          'HoldoutPeriodOverlap'
        )
      ).values
    ).toEqual({ groupName: 'Growth (H2)', groupId: 'id-1' });
  });

  it('names the group that is already serving', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:holdout group Q1 program (id-1) is already serving',
          'HoldoutServingGroupExists'
        )
      ).values
    ).toEqual({ groupName: 'Q1 program', groupId: 'id-1' });
  });

  it('names the flag and the group that already targets it', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:feature checkout-v2 is a target of holdout group Q1 program (id-1)',
          'HoldoutFeatureInUse'
        )
      ).values
    ).toEqual({
      featureId: 'checkout-v2',
      groupName: 'Q1 program',
      groupId: 'id-1'
    });
  });

  it('names the flag and the group that keeps it from being archived', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:feature checkout-v2 is a target of holdout group Q1 program (id-1)',
          'HoldoutFeatureTargeted'
        )
      ).values
    ).toEqual({
      featureId: 'checkout-v2',
      groupName: 'Q1 program',
      groupId: 'id-1'
    });
  });

  it('names the limit of the segment size', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:segment seg-1 includes more than 100000 users, the limit for a holdout group; use the HASH assignment type for a larger population',
          'HoldoutSegmentTooLarge'
        )
      ).values
    ).toEqual({ segmentId: 'seg-1', limit: '100000' });
  });

  it('names the segment and the serving group that references it', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:segment seg-1 is referenced by serving holdout group Q1 program (id-1)',
          'HoldoutSegmentLocked'
        )
      ).values
    ).toEqual({ segmentId: 'seg-1', groupName: 'Q1 program', groupId: 'id-1' });
  });

  it('names the flag of an add that the API rejects', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:feature checkout-v2 is archived or deleted',
          'HoldoutFeatureUnavailable'
        )
      ).values
    ).toEqual({ featureId: 'checkout-v2' });
    expect(
      parseHoldoutError(
        apiError(
          'holdout:feature checkout-v2 is disabled and has no off variation',
          'HoldoutFeatureNotServable'
        )
      ).values
    ).toEqual({ featureId: 'checkout-v2' });
    expect(
      parseHoldoutError(
        apiError(
          'holdout:feature checkout-v2 is already a target of this holdout group',
          'HoldoutFeatureAlreadyAdded'
        )
      ).values
    ).toEqual({ featureId: 'checkout-v2' });
  });

  it('strips the field suffix of a validation error', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:variation var-1 is not on feature checkout-v2[holdout_variation_id:InvalidArgumentNotMatchFormatError]',
          'HoldoutVariationNotOnFeature'
        )
      )
    ).toEqual({
      messageKey: 'HoldoutVariationNotOnFeature',
      values: { variationId: 'var-1', featureId: 'checkout-v2' },
      serverMessage: 'variation var-1 is not on feature checkout-v2'
    });
  });

  it('returns no values for a key that names nothing', () => {
    expect(
      parseHoldoutError(
        apiError(
          'holdout:holdout group status does not allow this operation',
          'HoldoutInvalidStatus'
        )
      )
    ).toEqual({
      messageKey: 'HoldoutInvalidStatus',
      values: {},
      serverMessage: 'holdout group status does not allow this operation'
    });
  });

  it('leaves the values undefined when the message is not the expected one', () => {
    const parsed = parseHoldoutError(
      apiError('holdout:the period is taken', 'HoldoutPeriodOverlap')
    );
    expect(parsed.messageKey).toBe('HoldoutPeriodOverlap');
    expect(parsed.values).toBeUndefined();
    expect(parsed.serverMessage).toBe('the period is taken');
  });

  it('returns no message key for a response without details', () => {
    expect(parseHoldoutError(apiError('internal'))).toEqual({
      serverMessage: 'internal'
    });
    expect(parseHoldoutError(new Error('network'))).toEqual({
      serverMessage: undefined
    });
    expect(parseHoldoutError(undefined)).toEqual({ serverMessage: undefined });
  });
});

describe('isHoldoutMessageKey', () => {
  it('tells the keys of holdout errors from the generic ones', () => {
    expect(isHoldoutMessageKey('HoldoutPeriodOverlap')).toBe(true);
    expect(isHoldoutMessageKey('NotFoundError')).toBe(false);
    expect(isHoldoutMessageKey(undefined)).toBe(false);
  });
});

describe('resolveHoldoutErrorMessage', () => {
  const translations: Record<string, Record<string, string>> = {
    en: enHoldout.errors,
    ja: jaHoldout.errors
  };
  const hasTranslation = (key: string) =>
    key.replace('holdout:errors.', '') in translations.en;
  const placeholders = (text: string) =>
    [...text.matchAll(/{{(\w+)}}/g)].map(match => match[1]);

  // The messages of the API that name something, by message key.
  const named: Record<string, string> = {
    HoldoutPeriodOverlap: 'period overlaps holdout group Q1 program (id-1)',
    HoldoutServingGroupExists:
      'holdout group Q1 program (id-1) is already serving',
    HoldoutFeatureInUse:
      'feature checkout-v2 is a target of holdout group Q1 program (id-1)',
    HoldoutFeatureTargeted:
      'feature checkout-v2 is a target of holdout group Q1 program (id-1)',
    HoldoutSegmentTooLarge:
      'segment seg-1 includes more than 100000 users, the limit for a holdout group; use the HASH assignment type for a larger population',
    HoldoutSegmentLocked:
      'segment seg-1 is referenced by serving holdout group Q1 program (id-1)',
    HoldoutFeatureUnavailable: 'feature checkout-v2 is archived or deleted',
    HoldoutFeatureNotServable:
      'feature checkout-v2 is disabled and has no off variation',
    HoldoutVariationNotOnFeature:
      'variation var-1 is not on feature checkout-v2[holdout_variation_id:InvalidArgumentNotMatchFormatError]',
    HoldoutFeatureAlreadyAdded:
      'feature checkout-v2 is already a target of this holdout group'
  };

  it('shows the text of the dashboard with the group an overlap names', () => {
    expect(
      resolveHoldoutErrorMessage(
        apiError(
          `holdout:${named.HoldoutPeriodOverlap}`,
          'HoldoutPeriodOverlap'
        ),
        hasTranslation
      )
    ).toEqual({
      type: 'TRANSLATION',
      key: 'holdout:errors.HoldoutPeriodOverlap',
      values: { groupName: 'Q1 program', groupId: 'id-1' }
    });
    expect(enHoldout.errors.HoldoutPeriodOverlap).toContain('{{groupName}}');
    expect(jaHoldout.errors.HoldoutPeriodOverlap).toContain('{{groupName}}');
  });

  it('shows the limit of the segment size as a formatted number', () => {
    const resolved = resolveHoldoutErrorMessage(
      apiError(
        `holdout:${named.HoldoutSegmentTooLarge}`,
        'HoldoutSegmentTooLarge'
      ),
      hasTranslation
    );
    expect(resolved).toEqual({
      type: 'TRANSLATION',
      key: 'holdout:errors.HoldoutSegmentTooLarge',
      values: { segmentId: 'seg-1', limit: (100000).toLocaleString() }
    });
    expect(enHoldout.errors.HoldoutSegmentTooLarge).toContain('{{limit}}');
    expect(jaHoldout.errors.HoldoutSegmentTooLarge).toContain('{{limit}}');
  });

  it.each(Object.entries(named))(
    'fills every name the text of %s uses',
    (messageKey, message) => {
      const resolved = resolveHoldoutErrorMessage(
        apiError(`holdout:${message}`, messageKey),
        hasTranslation
      );
      if (resolved.type !== 'TRANSLATION') {
        throw new Error(`${messageKey} has no translation`);
      }
      Object.values(translations).forEach(errors => {
        placeholders(errors[messageKey]).forEach(name =>
          expect(resolved.values).toHaveProperty(name)
        );
      });
    }
  );

  it('uses no name in the text of a key that names nothing', () => {
    Object.values(translations).forEach(errors => {
      Object.entries(errors)
        .filter(([messageKey]) => !(messageKey in named))
        .forEach(([, text]) => expect(placeholders(text)).toEqual([]));
    });
  });

  it('has the same message keys in both locales', () => {
    expect(Object.keys(translations.ja).sort()).toEqual(
      Object.keys(translations.en).sort()
    );
  });

  it('shows the message of the server when the names cannot be read', () => {
    expect(
      resolveHoldoutErrorMessage(
        apiError('holdout:the period is taken', 'HoldoutPeriodOverlap'),
        hasTranslation
      )
    ).toEqual({ type: 'SERVER', message: 'the period is taken' });
  });

  it('shows the message of the server for a holdout key without a text', () => {
    expect(
      resolveHoldoutErrorMessage(
        apiError('holdout:something new', 'HoldoutSomethingNew'),
        hasTranslation
      )
    ).toEqual({ type: 'SERVER', message: 'something new' });
  });

  it('leaves an error that is not a holdout error to the generic handling', () => {
    expect(
      resolveHoldoutErrorMessage(
        apiError('holdout:segment not found, segment_id', 'NotFoundError'),
        hasTranslation
      )
    ).toEqual({ type: 'GENERIC' });
    expect(
      resolveHoldoutErrorMessage(new Error('network'), hasTranslation)
    ).toEqual({ type: 'GENERIC' });
  });
});
