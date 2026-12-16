import { FormSchemaProps } from 'hooks/use-form-schema';
import { describe, expect, it } from 'vitest';
import { ValidationError } from 'yup';
import {
  getHoldoutGroupEditableFields,
  HoldoutGroupEditableFields
} from 'utils/holdout-group';
import {
  holdoutGroupFormSchema,
  HoldoutGroupFormSchemaOptions,
  HoldoutGroupFormValues
} from './form-schema';

const NOW = 1_800_000_000;
const HOUR = 3600;
const DAY = 24 * HOUR;

const schemaProps = {
  requiredMessage: 'required',
  translation: (key: string) => key
} as unknown as FormSchemaProps;

const values = (
  overrides: Partial<HoldoutGroupFormValues> = {}
): HoldoutGroupFormValues => ({
  name: 'Q1 program',
  description: '',
  assignmentType: 'HASH',
  percentage: '5',
  segmentId: '',
  startAt: String(NOW + HOUR),
  stopAt: String(NOW + 90 * DAY),
  hasAnalysisPeriod: false,
  startAnalysisAt: '',
  measurement: 'EXTERNAL',
  goalIds: [],
  ...overrides
});

// The fields that fail and the message of each.
const errorsOf = async (
  overrides: Partial<HoldoutGroupFormValues>,
  options: HoldoutGroupFormSchemaOptions = {}
): Promise<Record<string, string>> => {
  const schema = holdoutGroupFormSchema(schemaProps, {
    now: () => NOW,
    ...options
  });
  try {
    await schema.validate(values(overrides), { abortEarly: false });
    return {};
  } catch (error) {
    return Object.fromEntries(
      (error as ValidationError).inner.map(item => [item.path, item.message])
    );
  }
};

const editable = (
  status: Parameters<typeof getHoldoutGroupEditableFields>[0]['status']
): HoldoutGroupEditableFields =>
  getHoldoutGroupEditableFields({ status, archived: false, deleted: false });

describe('holdout group create form', () => {
  it('accepts a group by percentage that is analyzed externally', async () => {
    expect(await errorsOf({})).toEqual({});
  });

  it('requires a name', async () => {
    expect(await errorsOf({ name: '' })).toEqual({ name: 'required' });
    expect(await errorsOf({ name: '   ' })).toEqual({ name: 'required' });
  });

  it('limits the name to 511 characters', async () => {
    expect(await errorsOf({ name: 'a'.repeat(511) })).toEqual({});
    expect(await errorsOf({ name: 'a'.repeat(512) })).toEqual({
      name: 'message:validation.max-length-string'
    });
    // The limit counts characters, not UTF-16 code units.
    expect(await errorsOf({ name: '𠮷'.repeat(511) })).toEqual({});
  });

  describe('by percentage', () => {
    it('requires a percentage', async () => {
      expect(await errorsOf({ percentage: '' })).toEqual({
        percentage: 'required'
      });
    });

    it('accepts a percentage above 0 and up to 50', async () => {
      for (const percentage of ['0.001', '1', '12.5', '49.999', '50']) {
        expect(await errorsOf({ percentage })).toEqual({});
      }
    });

    it('rejects a percentage outside the range', async () => {
      for (const percentage of ['0', '-1', '0.0004', '50.001', '100', 'abc']) {
        expect(await errorsOf({ percentage })).toEqual({
          percentage: 'holdout:validation.percentage-range'
        });
      }
    });

    it('rejects more than 3 decimal places', async () => {
      expect(await errorsOf({ percentage: '5.1234' })).toEqual({
        percentage: 'holdout:validation.percentage-decimals'
      });
    });

    it('does not ask for a segment', async () => {
      expect(await errorsOf({ segmentId: '' })).toEqual({});
    });
  });

  describe('by user segment', () => {
    it('requires a segment', async () => {
      expect(
        await errorsOf({ assignmentType: 'SEGMENT', segmentId: '' })
      ).toEqual({ segmentId: 'required' });
      expect(
        await errorsOf({ assignmentType: 'SEGMENT', segmentId: 'seg-1' })
      ).toEqual({});
    });

    it('does not validate the percentage', async () => {
      expect(
        await errorsOf({
          assignmentType: 'SEGMENT',
          segmentId: 'seg-1',
          percentage: ''
        })
      ).toEqual({});
    });
  });

  describe('period', () => {
    it('requires the start and the stop', async () => {
      expect(await errorsOf({ startAt: '', stopAt: '' })).toEqual({
        startAt: 'required',
        stopAt: 'required'
      });
    });

    it('requires the stop to be after the start', async () => {
      expect(
        await errorsOf({
          startAt: String(NOW + 2 * DAY),
          stopAt: String(NOW + DAY)
        })
      ).toEqual({ stopAt: 'holdout:validation.stop-after-start' });
      expect(
        await errorsOf({
          startAt: String(NOW + DAY),
          stopAt: String(NOW + DAY)
        })
      ).toEqual({ stopAt: 'holdout:validation.stop-after-start' });
    });

    it('requires the stop to be in the future', async () => {
      expect(
        await errorsOf({
          startAt: String(NOW - 2 * DAY),
          stopAt: String(NOW - DAY)
        })
      ).toEqual({ stopAt: 'holdout:validation.stop-in-future' });
    });

    it('accepts a start in the past', async () => {
      expect(await errorsOf({ startAt: String(NOW - DAY) })).toEqual({});
    });

    it('does not read the analysis start when there is no analysis period', async () => {
      expect(
        await errorsOf({ hasAnalysisPeriod: false, startAnalysisAt: '1' })
      ).toEqual({});
    });

    it('requires the analysis start when there is an analysis period', async () => {
      expect(
        await errorsOf({ hasAnalysisPeriod: true, startAnalysisAt: '' })
      ).toEqual({ startAnalysisAt: 'required' });
    });

    it('requires the analysis start to be between the start and the stop', async () => {
      const between = {
        startAnalysisAt: 'holdout:validation.analysis-between'
      };
      expect(
        await errorsOf({
          hasAnalysisPeriod: true,
          startAnalysisAt: String(NOW + HOUR)
        })
      ).toEqual(between);
      expect(
        await errorsOf({
          hasAnalysisPeriod: true,
          startAnalysisAt: String(NOW + 90 * DAY)
        })
      ).toEqual(between);
      expect(
        await errorsOf({
          hasAnalysisPeriod: true,
          startAnalysisAt: String(NOW + 60 * DAY)
        })
      ).toEqual({});
    });
  });

  describe('measurement', () => {
    it('requires a goal to measure in Bucketeer', async () => {
      expect(await errorsOf({ measurement: 'BUCKETEER', goalIds: [] })).toEqual(
        { goalIds: 'holdout:validation.goals-required' }
      );
      expect(
        await errorsOf({ measurement: 'BUCKETEER', goalIds: ['goal-1'] })
      ).toEqual({});
    });

    it('requires no goal to analyze externally', async () => {
      expect(await errorsOf({ measurement: 'EXTERNAL', goalIds: [] })).toEqual(
        {}
      );
    });
  });
});

describe('holdout group edit form', () => {
  it('validates the period of a waiting group', async () => {
    expect(
      await errorsOf(
        { stopAt: String(NOW - DAY), startAt: String(NOW - 2 * DAY) },
        { editable: editable('WAITING') }
      )
    ).toEqual({ stopAt: 'holdout:validation.stop-in-future' });
  });

  it('validates the period of a serving group', async () => {
    for (const status of ['RUNNING', 'ANALYSIS'] as const) {
      expect(
        await errorsOf(
          {
            startAt: String(NOW - 10 * DAY),
            hasAnalysisPeriod: true,
            startAnalysisAt: String(NOW - 20 * DAY)
          },
          { editable: editable(status) }
        )
      ).toEqual({ startAnalysisAt: 'holdout:validation.analysis-between' });
    }
  });

  it('does not validate the period of a stopped group', async () => {
    for (const status of ['STOPPED', 'FORCE_STOPPED'] as const) {
      expect(
        await errorsOf(
          { startAt: String(NOW - 20 * DAY), stopAt: String(NOW - 10 * DAY) },
          { editable: editable(status) }
        )
      ).toEqual({});
    }
  });

  it('validates the name at every status', async () => {
    for (const status of [
      'WAITING',
      'RUNNING',
      'ANALYSIS',
      'STOPPED',
      'FORCE_STOPPED'
    ] as const) {
      expect(
        await errorsOf({ name: '' }, { editable: editable(status) })
      ).toEqual({ name: 'required' });
    }
  });

  it('does not validate the assignment, which no update changes', async () => {
    expect(
      await errorsOf(
        { assignmentType: 'HASH', percentage: '' },
        { editable: editable('WAITING') }
      )
    ).toEqual({});
    expect(
      await errorsOf(
        { assignmentType: 'SEGMENT', segmentId: '' },
        { editable: editable('WAITING') }
      )
    ).toEqual({});
  });

  it('lets a waiting group be saved without goals', async () => {
    expect(
      await errorsOf(
        { measurement: 'BUCKETEER', goalIds: [] },
        { editable: editable('WAITING') }
      )
    ).toEqual({});
  });
});
