import { describe, expect, it } from 'vitest';
import { HoldoutGroupStatus } from '@types';
import {
  canToggleHoldoutGroupAnalysisPeriod,
  getHoldoutGroupActionAvailability,
  getHoldoutGroupTargetFlagFreeze,
  getHoldoutGroupEditableFields,
  HoldoutGroupAction,
  isHoldoutGroupActionAllowedByStatus
} from './access';

const STATUSES: HoldoutGroupStatus[] = [
  'WAITING',
  'RUNNING',
  'ANALYSIS',
  'STOPPED',
  'FORCE_STOPPED'
];

const ACTIONS: HoldoutGroupAction[] = [
  'UPDATE',
  'START',
  'START_ANALYSIS',
  'STOP',
  'ARCHIVE',
  'DELETE',
  'ADD_FEATURES',
  'REMOVE_FEATURES',
  'DISMISS_COVERAGE_ENTRY',
  'RESTORE_COVERAGE_ENTRY'
];

// The statuses at which the API accepts each action for a group that is
// neither archived nor deleted.
const ALLOWED: Record<HoldoutGroupAction, HoldoutGroupStatus[]> = {
  UPDATE: ['WAITING', 'RUNNING', 'ANALYSIS', 'STOPPED', 'FORCE_STOPPED'],
  START: ['WAITING'],
  START_ANALYSIS: ['RUNNING'],
  STOP: ['RUNNING', 'ANALYSIS'],
  ARCHIVE: ['STOPPED', 'FORCE_STOPPED'],
  DELETE: ['WAITING'],
  ADD_FEATURES: ['WAITING', 'RUNNING'],
  REMOVE_FEATURES: ['WAITING', 'RUNNING', 'ANALYSIS'],
  DISMISS_COVERAGE_ENTRY: [
    'WAITING',
    'RUNNING',
    'ANALYSIS',
    'STOPPED',
    'FORCE_STOPPED'
  ],
  RESTORE_COVERAGE_ENTRY: [
    'WAITING',
    'RUNNING',
    'ANALYSIS',
    'STOPPED',
    'FORCE_STOPPED'
  ]
};

const group = (
  status: HoldoutGroupStatus,
  overrides: { archived?: boolean; deleted?: boolean } = {}
) => ({ status, archived: false, deleted: false, ...overrides });

describe('holdout group actions by status', () => {
  for (const action of ACTIONS) {
    for (const status of STATUSES) {
      const allowed = ALLOWED[action].includes(status);
      it(`${action} is ${allowed ? 'allowed' : 'rejected'} while ${status}`, () => {
        expect(isHoldoutGroupActionAllowedByStatus(action, group(status))).toBe(
          allowed
        );
      });
    }
  }

  it('rejects every action on an archived group', () => {
    for (const action of ACTIONS) {
      for (const status of STATUSES) {
        expect(
          isHoldoutGroupActionAllowedByStatus(
            action,
            group(status, { archived: true })
          )
        ).toBe(false);
      }
    }
  });

  it('rejects every action on a deleted group', () => {
    for (const action of ACTIONS) {
      for (const status of STATUSES) {
        expect(
          isHoldoutGroupActionAllowedByStatus(
            action,
            group(status, { deleted: true })
          )
        ).toBe(false);
      }
    }
  });
});

describe('holdout group actions by status and role', () => {
  it('enables for an organization admin exactly what the status allows', () => {
    for (const action of ACTIONS) {
      for (const status of STATUSES) {
        expect(
          getHoldoutGroupActionAvailability(action, group(status), true)
        ).toBe(ALLOWED[action].includes(status) ? 'ENABLED' : 'UNAVAILABLE');
      }
    }
  });

  it('enables nothing below organization admin', () => {
    for (const action of ACTIONS) {
      for (const status of STATUSES) {
        expect(
          getHoldoutGroupActionAvailability(action, group(status), false)
        ).toBe(
          ALLOWED[action].includes(status) ? 'NEEDS_ADMIN' : 'UNAVAILABLE'
        );
      }
    }
  });

  it('reports an action the status rejects as unavailable for both roles', () => {
    for (const isOrganizationAdmin of [true, false]) {
      expect(
        getHoldoutGroupActionAvailability(
          'START',
          group('STOPPED', { archived: true }),
          isOrganizationAdmin
        )
      ).toBe('UNAVAILABLE');
    }
  });
});

describe('holdout group editable fields by status', () => {
  it('lets a waiting group change every field', () => {
    expect(getHoldoutGroupEditableFields(group('WAITING'))).toEqual({
      name: true,
      description: true,
      startAt: true,
      stopAt: true,
      startAnalysisAt: true,
      clearStartAnalysisAt: true,
      goals: 'REPLACE'
    });
  });

  it('fixes the start of a running group and only lets it add goals', () => {
    expect(getHoldoutGroupEditableFields(group('RUNNING'))).toEqual({
      name: true,
      description: true,
      startAt: false,
      stopAt: true,
      startAnalysisAt: true,
      clearStartAnalysisAt: true,
      goals: 'ADD_ONLY'
    });
  });

  it('does not let a group in analysis remove its analysis period', () => {
    expect(getHoldoutGroupEditableFields(group('ANALYSIS'))).toEqual({
      name: true,
      description: true,
      startAt: false,
      stopAt: true,
      startAnalysisAt: true,
      clearStartAnalysisAt: false,
      goals: 'ADD_ONLY'
    });
  });

  it('lets a stopped group change its name and description only', () => {
    for (const status of ['STOPPED', 'FORCE_STOPPED'] as const) {
      expect(getHoldoutGroupEditableFields(group(status))).toEqual({
        name: true,
        description: true,
        startAt: false,
        stopAt: false,
        startAnalysisAt: false,
        clearStartAnalysisAt: false,
        goals: 'LOCKED'
      });
    }
  });

  it('lets an archived or deleted group change nothing', () => {
    const none = {
      name: false,
      description: false,
      startAt: false,
      stopAt: false,
      startAnalysisAt: false,
      clearStartAnalysisAt: false,
      goals: 'LOCKED'
    };
    for (const status of STATUSES) {
      expect(
        getHoldoutGroupEditableFields(group(status, { archived: true }))
      ).toEqual(none);
      expect(
        getHoldoutGroupEditableFields(group(status, { deleted: true }))
      ).toEqual(none);
    }
  });
});

describe('switching the analysis period of a holdout group on and off', () => {
  const SCHEDULED = '1805000000';
  const NOT_SCHEDULED = '0';

  it('is free while the group is waiting or running', () => {
    for (const status of ['WAITING', 'RUNNING'] as const) {
      for (const startAnalysisAt of [SCHEDULED, NOT_SCHEDULED]) {
        expect(
          canToggleHoldoutGroupAnalysisPeriod({
            ...group(status),
            startAnalysisAt
          })
        ).toBe(true);
      }
    }
  });

  it('cannot switch off the scheduled analysis period of a group in analysis', () => {
    expect(
      canToggleHoldoutGroupAnalysisPeriod({
        ...group('ANALYSIS'),
        startAnalysisAt: SCHEDULED
      })
    ).toBe(false);
  });

  it('stays free for a group in analysis that has no scheduled analysis period', () => {
    // The analysis was started by hand. Switching the period on in the form
    // saves nothing, so it can be switched off again.
    expect(
      canToggleHoldoutGroupAnalysisPeriod({
        ...group('ANALYSIS'),
        startAnalysisAt: NOT_SCHEDULED
      })
    ).toBe(true);
  });

  it('is not possible once the group is stopped, archived or deleted', () => {
    for (const startAnalysisAt of [SCHEDULED, NOT_SCHEDULED]) {
      for (const status of ['STOPPED', 'FORCE_STOPPED'] as const) {
        expect(
          canToggleHoldoutGroupAnalysisPeriod({
            ...group(status),
            startAnalysisAt
          })
        ).toBe(false);
      }
      expect(
        canToggleHoldoutGroupAnalysisPeriod({
          ...group('RUNNING', { archived: true }),
          startAnalysisAt
        })
      ).toBe(false);
      expect(
        canToggleHoldoutGroupAnalysisPeriod({
          ...group('WAITING', { deleted: true }),
          startAnalysisAt
        })
      ).toBe(false);
    }
  });
});

describe('what lies ahead for adding target flags to a holdout group', () => {
  const SCHEDULED = '1805000000';
  const NOT_SCHEDULED = '0';
  const freezeOf = (
    status: HoldoutGroupStatus,
    startAnalysisAt: string,
    overrides: { archived?: boolean; deleted?: boolean } = {}
  ) =>
    getHoldoutGroupTargetFlagFreeze({
      ...group(status),
      ...overrides,
      startAnalysisAt
    });

  it('ends at the scheduled analysis period of a waiting or running group', () => {
    expect(freezeOf('WAITING', SCHEDULED)).toBe('SCHEDULED');
    expect(freezeOf('RUNNING', SCHEDULED)).toBe('SCHEDULED');
  });

  it('ends when an analysis period is started for a running group without a scheduled one', () => {
    expect(freezeOf('RUNNING', NOT_SCHEDULED)).toBe('ON_ANALYSIS');
    expect(freezeOf('RUNNING', '')).toBe('ON_ANALYSIS');
  });

  it('says nothing for a waiting group without a scheduled analysis period', () => {
    expect(freezeOf('WAITING', NOT_SCHEDULED)).toBeUndefined();
  });

  it('has ended in the analysis period, however it was started', () => {
    expect(freezeOf('ANALYSIS', SCHEDULED)).toBe('FROZEN');
    expect(freezeOf('ANALYSIS', NOT_SCHEDULED)).toBe('FROZEN');
  });

  it('says nothing once the group is stopped, archived or deleted', () => {
    for (const startAnalysisAt of [SCHEDULED, NOT_SCHEDULED]) {
      expect(freezeOf('STOPPED', startAnalysisAt)).toBeUndefined();
      expect(freezeOf('FORCE_STOPPED', startAnalysisAt)).toBeUndefined();
      for (const status of STATUSES) {
        expect(
          freezeOf(status, startAnalysisAt, { archived: true })
        ).toBeUndefined();
        expect(
          freezeOf(status, startAnalysisAt, { deleted: true })
        ).toBeUndefined();
      }
    }
  });

  it('is told exactly while a flag can still be added, and in the analysis period', () => {
    // Before the analysis period the notice goes with the add action; the
    // one of the analysis period says why the action is gone.
    for (const status of STATUSES) {
      const freeze = freezeOf(status, SCHEDULED);
      const canAdd = isHoldoutGroupActionAllowedByStatus(
        'ADD_FEATURES',
        group(status)
      );
      if (freeze === 'SCHEDULED') expect(canAdd).toBe(true);
      if (freeze === 'FROZEN') expect(canAdd).toBe(false);
      if (canAdd) expect(freeze).toBe('SCHEDULED');
    }
  });
});
