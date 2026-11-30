import { FormSchemaProps } from 'hooks/use-form-schema';
import { describe, expect, it } from 'vitest';
import { HoldoutGroup, HoldoutGroupStatus } from '@types';
import { getHoldoutGroupEditableFields } from 'utils/holdout-group';
import {
  HOLDOUT_GROUP_CREATE_MEASUREMENTS,
  holdoutGroupFormSchema,
  HoldoutGroupFormValues
} from './form-schema';
import {
  getHoldoutGroupCreateDefaultValues,
  rebaseHoldoutGroupFormValues,
  toHoldoutGroupCreatorParams,
  toHoldoutGroupTimestampValue,
  toHoldoutGroupFormValues,
  toHoldoutGroupUpdaterParams
} from './form-values';

const ENVIRONMENT_ID = 'env-1';

const formValues = (
  overrides: Partial<HoldoutGroupFormValues> = {}
): HoldoutGroupFormValues => ({
  name: 'Q1 program',
  description: 'All product changes of Q1',
  assignmentType: 'HASH',
  percentage: '5',
  segmentId: '',
  startAt: '1800000000',
  stopAt: '1807776000',
  hasAnalysisPeriod: false,
  startAnalysisAt: '',
  measurement: 'BUCKETEER',
  goalIds: ['goal-1'],
  ...overrides
});

const holdoutGroup = (overrides: Partial<HoldoutGroup> = {}): HoldoutGroup => ({
  id: 'group-1',
  environmentId: ENVIRONMENT_ID,
  name: 'Q1 program',
  description: 'All product changes of Q1',
  assignmentType: 'HASH',
  samplingSeed: 'seed',
  bucketStart: 42.5,
  percentage: 5,
  segmentId: '',
  status: 'WAITING',
  startAt: '1800000000',
  stopAt: '1807776000',
  startAnalysisAt: '0',
  analysisStartedAt: '0',
  stoppedAt: '0',
  goalIds: ['goal-1'],
  experimentId: '',
  analysisExperimentId: '',
  createdBy: 'admin@example.com',
  updatedBy: 'admin@example.com',
  createdAt: '1790000000',
  updatedAt: '1790000000',
  archived: false,
  deleted: false,
  features: [],
  ...overrides
});

const update = (
  group: HoldoutGroup,
  overrides: Partial<HoldoutGroupFormValues>
) =>
  toHoldoutGroupUpdaterParams(
    group,
    { ...toHoldoutGroupFormValues(group), ...overrides },
    getHoldoutGroupEditableFields(group)
  );

describe('getHoldoutGroupCreateDefaultValues', () => {
  it('starts with 5% by percentage for 3 months from the next full hour', () => {
    const now = new Date(2026, 10, 30, 14, 25, 40);
    const defaults = getHoldoutGroupCreateDefaultValues(now);
    const startAt = new Date(2026, 10, 30, 15, 0, 0);
    // February has no 30th, so the period ends on its last day.
    const stopAt = new Date(2027, 1, 28, 15, 0, 0);

    expect(defaults).toEqual({
      name: '',
      description: '',
      assignmentType: 'HASH',
      percentage: '5',
      segmentId: '',
      startAt: String(startAt.getTime() / 1000),
      stopAt: String(stopAt.getTime() / 1000),
      hasAnalysisPeriod: false,
      startAnalysisAt: '',
      measurement: 'BUCKETEER',
      goalIds: []
    });
  });

  it('starts on a measurement the form offers', () => {
    // A form that offers one measurement shows no choice, so the one it
    // starts on is the one every group is created with.
    expect(HOLDOUT_GROUP_CREATE_MEASUREMENTS).toContain(
      getHoldoutGroupCreateDefaultValues().measurement
    );
  });

  it('offers no group without goals', () => {
    expect(HOLDOUT_GROUP_CREATE_MEASUREMENTS).toEqual(['BUCKETEER']);
  });

  it('lasts 3 calendar months', () => {
    const defaults = getHoldoutGroupCreateDefaultValues(
      new Date(2026, 0, 10, 9, 0, 0)
    );
    expect(new Date(Number(defaults.startAt) * 1000)).toEqual(
      new Date(2026, 0, 10, 10, 0, 0)
    );
    expect(new Date(Number(defaults.stopAt) * 1000)).toEqual(
      new Date(2026, 3, 10, 10, 0, 0)
    );
  });
});

describe('toHoldoutGroupCreatorParams', () => {
  it('sends the percentage and no segment for a group by percentage', () => {
    expect(
      toHoldoutGroupCreatorParams(
        formValues({ percentage: '12.5', segmentId: 'seg-left-over' }),
        ENVIRONMENT_ID
      )
    ).toEqual({
      environmentId: ENVIRONMENT_ID,
      name: 'Q1 program',
      description: 'All product changes of Q1',
      assignmentType: 'HASH',
      percentage: 12.5,
      startAt: '1800000000',
      stopAt: '1807776000',
      goalIds: ['goal-1']
    });
  });

  it('sends the segment and no percentage for a group by user segment', () => {
    const params = toHoldoutGroupCreatorParams(
      formValues({
        assignmentType: 'SEGMENT',
        segmentId: 'seg-1',
        percentage: '5'
      }),
      ENVIRONMENT_ID
    );
    expect(params.segmentId).toBe('seg-1');
    expect(params).not.toHaveProperty('percentage');
  });

  it('never sends the bucket start or the sampling seed', () => {
    const params = toHoldoutGroupCreatorParams(formValues(), ENVIRONMENT_ID);
    expect(params).not.toHaveProperty('bucketStart');
    expect(params).not.toHaveProperty('samplingSeed');
  });

  it('sends the analysis start only when there is an analysis period', () => {
    expect(
      toHoldoutGroupCreatorParams(
        formValues({ hasAnalysisPeriod: true, startAnalysisAt: '1805000000' }),
        ENVIRONMENT_ID
      ).startAnalysisAt
    ).toBe('1805000000');
    expect(
      toHoldoutGroupCreatorParams(
        formValues({ hasAnalysisPeriod: false, startAnalysisAt: '1805000000' }),
        ENVIRONMENT_ID
      )
    ).not.toHaveProperty('startAnalysisAt');
  });

  it('trims the name', () => {
    expect(
      toHoldoutGroupCreatorParams(
        formValues({ name: '  Q1 program ' }),
        ENVIRONMENT_ID
      ).name
    ).toBe('Q1 program');
  });

  describe('a group that is analyzed externally', () => {
    it('is created without goals', () => {
      expect(
        toHoldoutGroupCreatorParams(
          formValues({ measurement: 'EXTERNAL', goalIds: [] }),
          ENVIRONMENT_ID
        )
      ).not.toHaveProperty('goalIds');
    });

    it('is created without the goals that were picked before the choice changed', () => {
      expect(
        toHoldoutGroupCreatorParams(
          formValues({
            measurement: 'EXTERNAL',
            goalIds: ['goal-1', 'goal-2']
          }),
          ENVIRONMENT_ID
        )
      ).not.toHaveProperty('goalIds');
    });
  });
});

describe('toHoldoutGroupFormValues', () => {
  it('reads a group by percentage', () => {
    expect(toHoldoutGroupFormValues(holdoutGroup())).toEqual(formValues());
  });

  it('reads a group by user segment with an analysis period and no goals', () => {
    expect(
      toHoldoutGroupFormValues(
        holdoutGroup({
          assignmentType: 'SEGMENT',
          percentage: 0,
          segmentId: 'seg-1',
          startAnalysisAt: '1805000000',
          goalIds: []
        })
      )
    ).toEqual(
      formValues({
        assignmentType: 'SEGMENT',
        percentage: '',
        segmentId: 'seg-1',
        hasAnalysisPeriod: true,
        startAnalysisAt: '1805000000',
        measurement: 'EXTERNAL',
        goalIds: []
      })
    );
  });
});

describe('toHoldoutGroupUpdaterParams', () => {
  it('returns null when nothing changed', () => {
    for (const status of [
      'WAITING',
      'RUNNING',
      'ANALYSIS',
      'STOPPED',
      'FORCE_STOPPED'
    ] as HoldoutGroupStatus[]) {
      expect(update(holdoutGroup({ status }), {})).toBeNull();
    }
  });

  it('sends only the fields that changed', () => {
    expect(update(holdoutGroup(), { name: 'Q1 program (web)' })).toEqual({
      id: 'group-1',
      environmentId: ENVIRONMENT_ID,
      name: 'Q1 program (web)'
    });
  });

  it('sends every field a waiting group changed', () => {
    expect(
      update(holdoutGroup(), {
        name: 'Renamed',
        description: '',
        startAt: '1800003600',
        stopAt: '1807779600',
        hasAnalysisPeriod: true,
        startAnalysisAt: '1805000000',
        goalIds: ['goal-2']
      })
    ).toEqual({
      id: 'group-1',
      environmentId: ENVIRONMENT_ID,
      name: 'Renamed',
      description: '',
      startAt: '1800003600',
      stopAt: '1807779600',
      startAnalysisAt: '1805000000',
      goalIds: { values: ['goal-2'] }
    });
  });

  it('lets a waiting group remove every goal', () => {
    expect(update(holdoutGroup(), { goalIds: [] })).toEqual({
      id: 'group-1',
      environmentId: ENVIRONMENT_ID,
      goalIds: { values: [] }
    });
  });

  it('does not send the goals when only their order differs', () => {
    expect(
      update(holdoutGroup({ goalIds: ['goal-1', 'goal-2'] }), {
        goalIds: ['goal-2', 'goal-1']
      })
    ).toBeNull();
  });

  it('removes the analysis period with 0', () => {
    expect(
      update(holdoutGroup({ startAnalysisAt: '1805000000' }), {
        hasAnalysisPeriod: false
      })
    ).toEqual({
      id: 'group-1',
      environmentId: ENVIRONMENT_ID,
      startAnalysisAt: '0'
    });
  });

  describe('a serving group', () => {
    for (const status of ['RUNNING', 'ANALYSIS'] as const) {
      it(`never sends the start while ${status}`, () => {
        expect(
          update(holdoutGroup({ status }), { startAt: '1800003600' })
        ).toBeNull();
      });

      it(`sends the stop while ${status}`, () => {
        expect(
          update(holdoutGroup({ status }), { stopAt: '1807779600' })
        ).toEqual({
          id: 'group-1',
          environmentId: ENVIRONMENT_ID,
          stopAt: '1807779600'
        });
      });

      it(`adds goals and keeps the current ones while ${status}`, () => {
        expect(
          update(holdoutGroup({ status, goalIds: ['goal-1'] }), {
            goalIds: ['goal-2']
          })
        ).toEqual({
          id: 'group-1',
          environmentId: ENVIRONMENT_ID,
          goalIds: { values: ['goal-1', 'goal-2'] }
        });
      });

      it(`does not send a removal of goals while ${status}`, () => {
        expect(
          update(holdoutGroup({ status, goalIds: ['goal-1'] }), { goalIds: [] })
        ).toBeNull();
      });
    }

    it('removes the analysis period of a running group', () => {
      expect(
        update(
          holdoutGroup({ status: 'RUNNING', startAnalysisAt: '1805000000' }),
          { hasAnalysisPeriod: false }
        )
      ).toEqual({
        id: 'group-1',
        environmentId: ENVIRONMENT_ID,
        startAnalysisAt: '0'
      });
    });

    it('does not remove the analysis period of a group in analysis', () => {
      expect(
        update(
          holdoutGroup({ status: 'ANALYSIS', startAnalysisAt: '1805000000' }),
          { hasAnalysisPeriod: false }
        )
      ).toBeNull();
    });

    it('moves the analysis start of a group in analysis', () => {
      expect(
        update(
          holdoutGroup({ status: 'ANALYSIS', startAnalysisAt: '1805000000' }),
          { startAnalysisAt: '1805003600' }
        )
      ).toEqual({
        id: 'group-1',
        environmentId: ENVIRONMENT_ID,
        startAnalysisAt: '1805003600'
      });
    });
  });

  describe('a stopped group', () => {
    for (const status of ['STOPPED', 'FORCE_STOPPED'] as const) {
      it(`sends the name and the description only while ${status}`, () => {
        expect(
          update(holdoutGroup({ status }), {
            name: 'Renamed',
            description: 'Closed',
            startAt: '1800003600',
            stopAt: '1807779600',
            hasAnalysisPeriod: true,
            startAnalysisAt: '1805000000',
            goalIds: ['goal-1', 'goal-2']
          })
        ).toEqual({
          id: 'group-1',
          environmentId: ENVIRONMENT_ID,
          name: 'Renamed',
          description: 'Closed'
        });
      });
    }
  });

  it('sends nothing for an archived group', () => {
    expect(
      update(holdoutGroup({ status: 'STOPPED', archived: true }), {
        name: 'Renamed',
        description: 'Closed'
      })
    ).toBeNull();
  });

  describe('a group that was changed elsewhere while the form was open', () => {
    // The request of a form that was opened with `opened`, holds `edits`, and
    // is saved when the group has become `current`.
    const updateOpened = (
      opened: HoldoutGroup,
      current: HoldoutGroup,
      edits: Partial<HoldoutGroupFormValues>
    ) =>
      toHoldoutGroupUpdaterParams(
        current,
        { ...toHoldoutGroupFormValues(opened), ...edits },
        getHoldoutGroupEditableFields(current),
        opened
      );

    it('changes nothing when the form was left alone', () => {
      const opened = holdoutGroup({ status: 'RUNNING' });
      const current = holdoutGroup({
        status: 'RUNNING',
        name: 'Renamed elsewhere',
        description: 'Changed elsewhere',
        stopAt: '1809000000',
        startAnalysisAt: '1805000000',
        goalIds: ['goal-1', 'goal-2']
      });
      expect(updateOpened(opened, current, {})).toBeNull();
    });

    it('does not send back the stop the form was opened with', () => {
      const opened = holdoutGroup({ status: 'RUNNING' });
      const current = holdoutGroup({ status: 'RUNNING', stopAt: '1809000000' });
      expect(updateOpened(opened, current, { name: 'Renamed' })).toEqual({
        id: 'group-1',
        environmentId: ENVIRONMENT_ID,
        name: 'Renamed'
      });
    });

    it('does not send back the analysis period the form was opened with', () => {
      const opened = holdoutGroup({ startAnalysisAt: '1805000000' });
      const current = holdoutGroup({ startAnalysisAt: '0' });
      expect(updateOpened(opened, current, { name: 'Renamed' })).toEqual({
        id: 'group-1',
        environmentId: ENVIRONMENT_ID,
        name: 'Renamed'
      });
    });

    it('sends a field the form changed although it was changed elsewhere too', () => {
      const opened = holdoutGroup();
      const current = holdoutGroup({ stopAt: '1809000000' });
      expect(updateOpened(opened, current, { stopAt: '1808000000' })).toEqual({
        id: 'group-1',
        environmentId: ENVIRONMENT_ID,
        stopAt: '1808000000'
      });
    });

    it('does not send a value the group already has', () => {
      const opened = holdoutGroup();
      const current = holdoutGroup({ stopAt: '1809000000' });
      expect(
        updateOpened(opened, current, { stopAt: '1809000000' })
      ).toBeNull();
    });

    it('keeps a goal that was added elsewhere when the form adds another', () => {
      const opened = holdoutGroup({ goalIds: ['goal-1'] });
      const current = holdoutGroup({ goalIds: ['goal-1', 'goal-2'] });
      expect(
        updateOpened(opened, current, { goalIds: ['goal-1', 'goal-3'] })
      ).toEqual({
        id: 'group-1',
        environmentId: ENVIRONMENT_ID,
        goalIds: { values: ['goal-1', 'goal-2', 'goal-3'] }
      });
    });

    it('removes only the goals the form removed', () => {
      const opened = holdoutGroup({ goalIds: ['goal-1', 'goal-2'] });
      const current = holdoutGroup({
        goalIds: ['goal-1', 'goal-2', 'goal-3']
      });
      expect(updateOpened(opened, current, { goalIds: ['goal-1'] })).toEqual({
        id: 'group-1',
        environmentId: ENVIRONMENT_ID,
        goalIds: { values: ['goal-1', 'goal-3'] }
      });
    });

    it('follows the status the group has now', () => {
      const opened = holdoutGroup({ status: 'WAITING' });
      const current = holdoutGroup({ status: 'RUNNING' });
      expect(
        updateOpened(opened, current, {
          startAt: '1800003600',
          goalIds: []
        })
      ).toBeNull();
    });
  });
});

describe('rebaseHoldoutGroupFormValues', () => {
  // The values of a form that was opened with `opened`, holds `edits`, and
  // is still open when the group has become `current`.
  const rebase = (
    opened: HoldoutGroup,
    current: HoldoutGroup,
    edits: Partial<HoldoutGroupFormValues> = {}
  ) =>
    rebaseHoldoutGroupFormValues(
      { ...toHoldoutGroupFormValues(opened), ...edits },
      opened,
      current,
      getHoldoutGroupEditableFields(current)
    );

  it('shows what the group has now in a form that was left alone', () => {
    const opened = holdoutGroup({ status: 'RUNNING' });
    const current = holdoutGroup({
      status: 'RUNNING',
      name: 'Renamed elsewhere',
      description: 'Changed elsewhere',
      stopAt: '1809000000',
      startAnalysisAt: '1805000000',
      goalIds: ['goal-1', 'goal-2']
    });
    expect(rebase(opened, current)).toEqual(toHoldoutGroupFormValues(current));
  });

  it('keeps what the form changed and takes the rest from the group', () => {
    const opened = holdoutGroup({ status: 'RUNNING' });
    const current = holdoutGroup({ status: 'RUNNING', stopAt: '1809000000' });
    expect(rebase(opened, current, { name: 'Renamed' })).toEqual({
      ...toHoldoutGroupFormValues(current),
      name: 'Renamed'
    });
  });

  it('leaves a schedule that passes the validation of a name-only edit', () => {
    // The stop the form was opened with has passed, and the group was
    // given a later one elsewhere.
    const opened = holdoutGroup({ status: 'RUNNING', stopAt: '1807776000' });
    const current = holdoutGroup({ status: 'RUNNING', stopAt: '1809000000' });
    const values = rebase(opened, current, { name: 'Renamed' });
    const schema = holdoutGroupFormSchema(
      {
        requiredMessage: 'required',
        translation: ((key: string) => key) as FormSchemaProps['translation']
      },
      {
        editable: getHoldoutGroupEditableFields(current),
        now: () => 1808000000
      }
    );
    expect(schema.isValidSync(values)).toBe(true);
    expect(
      schema.isValidSync({
        ...toHoldoutGroupFormValues(opened),
        name: 'Renamed'
      })
    ).toBe(false);
  });

  it('takes the start of a group that was started elsewhere', () => {
    const opened = holdoutGroup({ status: 'WAITING', startAt: '1800000000' });
    const current = holdoutGroup({ status: 'RUNNING', startAt: '1799990000' });
    expect(
      rebase(opened, current, { startAt: '1800003600', stopAt: '1808000000' })
    ).toEqual({
      ...toHoldoutGroupFormValues(current),
      stopAt: '1808000000'
    });
  });

  it('keeps the analysis period the form set', () => {
    const opened = holdoutGroup();
    const current = holdoutGroup({ startAnalysisAt: '1805000000' });
    expect(
      rebase(opened, current, {
        hasAnalysisPeriod: true,
        startAnalysisAt: '1806000000'
      })
    ).toMatchObject({
      hasAnalysisPeriod: true,
      startAnalysisAt: '1806000000'
    });
  });

  it('does not take a time that was chosen and switched off again for a change', () => {
    // The form switched the analysis period on, chose a time and switched
    // it off again. Meanwhile the group was given an analysis period.
    const opened = holdoutGroup({ status: 'RUNNING' });
    const current = holdoutGroup({
      status: 'RUNNING',
      startAnalysisAt: '1805000000'
    });
    const values = rebase(opened, current, {
      name: 'Renamed',
      hasAnalysisPeriod: false,
      startAnalysisAt: '1806000000'
    });
    expect(values).toEqual({
      ...toHoldoutGroupFormValues(current),
      name: 'Renamed'
    });
    expect(
      toHoldoutGroupUpdaterParams(
        current,
        values,
        getHoldoutGroupEditableFields(current),
        current
      )
    ).toEqual({
      id: 'group-1',
      environmentId: ENVIRONMENT_ID,
      name: 'Renamed'
    });
  });

  it('keeps an analysis period the form switched off', () => {
    const opened = holdoutGroup({ startAnalysisAt: '1805000000' });
    const current = holdoutGroup({
      startAnalysisAt: '1805000000',
      stopAt: '1809000000'
    });
    expect(rebase(opened, current, { hasAnalysisPeriod: false })).toMatchObject(
      { hasAnalysisPeriod: false, stopAt: '1809000000' }
    );
  });

  it('puts back an analysis period the status no longer lets the form remove', () => {
    const opened = holdoutGroup({
      status: 'RUNNING',
      startAnalysisAt: '1805000000'
    });
    const current = holdoutGroup({
      status: 'ANALYSIS',
      startAnalysisAt: '1805000000'
    });
    expect(rebase(opened, current, { hasAnalysisPeriod: false })).toMatchObject(
      {
        hasAnalysisPeriod: true,
        startAnalysisAt: '1805000000'
      }
    );
  });

  it('applies the goals the form added and removed to the goals of the group', () => {
    const opened = holdoutGroup({ goalIds: ['goal-1', 'goal-2'] });
    const current = holdoutGroup({ goalIds: ['goal-1', 'goal-2', 'goal-3'] });
    expect(
      rebase(opened, current, { goalIds: ['goal-1', 'goal-4'] }).goalIds
    ).toEqual(['goal-1', 'goal-3', 'goal-4']);
  });

  it('puts back the goals a serving group cannot lose', () => {
    const opened = holdoutGroup({
      status: 'WAITING',
      goalIds: ['goal-1', 'goal-2']
    });
    const current = holdoutGroup({
      status: 'RUNNING',
      goalIds: ['goal-1', 'goal-2']
    });
    expect(
      rebase(opened, current, { goalIds: ['goal-1', 'goal-3'] }).goalIds
    ).toEqual(['goal-1', 'goal-2', 'goal-3']);
  });

  it('sends the same request as the values it replaces', () => {
    const opened = holdoutGroup({ goalIds: ['goal-1'] });
    const current = holdoutGroup({
      stopAt: '1809000000',
      goalIds: ['goal-1', 'goal-2']
    });
    const edits = { name: 'Renamed', goalIds: ['goal-1', 'goal-3'] };
    const editable = getHoldoutGroupEditableFields(current);
    expect(
      toHoldoutGroupUpdaterParams(
        current,
        rebase(opened, current, edits),
        editable,
        current
      )
    ).toEqual(
      toHoldoutGroupUpdaterParams(
        current,
        { ...toHoldoutGroupFormValues(opened), ...edits },
        editable,
        opened
      )
    );
  });
});

describe('toHoldoutGroupTimestampValue', () => {
  it('is the date in epoch seconds', () => {
    expect(toHoldoutGroupTimestampValue(new Date(1800000000 * 1000))).toBe(
      '1800000000'
    );
    expect(
      toHoldoutGroupTimestampValue(new Date(1800000000 * 1000 + 999))
    ).toBe('1800000000');
  });

  it('is empty for a date that was cleared, which the form rejects', () => {
    expect(toHoldoutGroupTimestampValue(null)).toBe('');
    const schema = holdoutGroupFormSchema(
      {
        requiredMessage: 'required',
        translation: ((key: string) => key) as FormSchemaProps['translation']
      },
      { now: () => 1790000000 }
    );
    expect(schema.isValidSync(formValues())).toBe(true);
    for (const field of ['startAt', 'stopAt'] as const) {
      expect(
        schema.isValidSync(
          formValues({ [field]: toHoldoutGroupTimestampValue(null) })
        )
      ).toBe(false);
    }
    expect(
      schema.isValidSync(
        formValues({
          hasAnalysisPeriod: true,
          startAnalysisAt: toHoldoutGroupTimestampValue(null)
        })
      )
    ).toBe(false);
  });
});
