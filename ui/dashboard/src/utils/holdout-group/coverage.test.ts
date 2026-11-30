import { HOLDOUT_GROUP_COVERAGE_REFETCH_INTERVAL_MS } from 'constants/holdout-group';
import { describe, expect, it } from 'vitest';
import { HoldoutGroup, HoldoutGroupStatus } from '@types';
import {
  countHoldoutCoverageNoteCharacters,
  getHoldoutCoverageEntryActions,
  getHoldoutCoverageLastPage,
  getHoldoutCoverageNoteError,
  getHoldoutCoveragePeriodKey,
  getHoldoutCoverageRefetchInterval,
  getHoldoutCoverageReportLimit,
  HOLDOUT_COVERAGE_FILTERS,
  isHoldoutCoverageEntryGone,
  isHoldoutCoveragePeriodEmpty,
  normalizeHoldoutCoverageNote,
  toHoldoutCoverageReportParams
} from './coverage';

const STATUSES: HoldoutGroupStatus[] = [
  'WAITING',
  'RUNNING',
  'ANALYSIS',
  'STOPPED',
  'FORCE_STOPPED'
];

const group = (
  status: HoldoutGroupStatus,
  overrides: Partial<HoldoutGroup> = {}
) =>
  ({
    id: 'group-1',
    environmentId: 'env-1',
    status,
    archived: false,
    deleted: false,
    goalIds: [],
    ...overrides
  }) as HoldoutGroup;

const OPEN = { otherHoldoutGroupId: '', dismissal: null };
const DISMISSED = {
  otherHoldoutGroupId: '',
  dismissal: {
    holdoutGroupId: 'group-1',
    featureId: 'flag-1',
    environmentId: 'env-1',
    note: 'internal tool',
    dismissedBy: 'admin@example.com',
    dismissedAt: '1800000000'
  }
};

const apiError = (status: number, message: string, messageKey?: string) => ({
  response: {
    status,
    data: {
      message,
      details: messageKey ? [{ metadata: { messageKey } }] : []
    }
  }
});

describe('toHoldoutCoverageReportParams', () => {
  it('asks for the open entries of the first page', () => {
    expect(toHoldoutCoverageReportParams(group('RUNNING'), 'OPEN', 1)).toEqual({
      id: 'group-1',
      environmentId: 'env-1',
      pageSize: 50,
      cursor: '0',
      dismissed: false
    });
  });

  it('asks for the dismissed entries', () => {
    expect(
      toHoldoutCoverageReportParams(group('RUNNING'), 'DISMISSED', 1).dismissed
    ).toBe(true);
  });

  it('leaves the filter out to get every entry', () => {
    expect(
      toHoldoutCoverageReportParams(group('RUNNING'), 'ALL', 1)
    ).not.toHaveProperty('dismissed');
  });

  it('turns the page into the offset the API pages by', () => {
    expect(
      toHoldoutCoverageReportParams(group('RUNNING'), 'OPEN', 3).cursor
    ).toBe('100');
    [0, -1, Number.NaN].forEach(page =>
      expect(
        toHoldoutCoverageReportParams(group('RUNNING'), 'OPEN', page).cursor
      ).toBe('0')
    );
  });

  it('is the same request for a group with goals and for one without', () => {
    HOLDOUT_COVERAGE_FILTERS.forEach(filter =>
      expect(
        toHoldoutCoverageReportParams(
          group('RUNNING', { goalIds: ['goal-1'], experimentId: 'exp-1' }),
          filter,
          2
        )
      ).toEqual(toHoldoutCoverageReportParams(group('RUNNING'), filter, 2))
    );
  });
});

describe('getHoldoutCoverageLastPage', () => {
  it('counts the pages of the report', () => {
    expect(getHoldoutCoverageLastPage(0)).toBe(1);
    expect(getHoldoutCoverageLastPage(1)).toBe(1);
    expect(getHoldoutCoverageLastPage(50)).toBe(1);
    expect(getHoldoutCoverageLastPage(51)).toBe(2);
    expect(getHoldoutCoverageLastPage(Number.NaN)).toBe(1);
  });
});

describe('isHoldoutCoveragePeriodEmpty', () => {
  it('is empty while the group has not reached its start', () => {
    expect(
      isHoldoutCoveragePeriodEmpty({
        periodStartAt: '1800000000',
        periodEndAt: '1800000000'
      })
    ).toBe(true);
  });

  it('is not empty once the period has begun', () => {
    expect(
      isHoldoutCoveragePeriodEmpty({
        periodStartAt: '1800000000',
        periodEndAt: '1800000001'
      })
    ).toBe(false);
  });
});

describe('getHoldoutCoveragePeriodKey', () => {
  const waiting = group('WAITING', {
    startAt: '1800000000',
    stopAt: '1810000000',
    stoppedAt: '0'
  });

  it('changes with the status, so a start and a stop read the report again', () => {
    const key = getHoldoutCoveragePeriodKey(waiting);
    for (const status of STATUSES.filter(item => item !== 'WAITING')) {
      expect(getHoldoutCoveragePeriodKey({ ...waiting, status })).not.toBe(key);
    }
  });

  it('changes with each time that decides the period', () => {
    const key = getHoldoutCoveragePeriodKey(waiting);
    expect(
      getHoldoutCoveragePeriodKey({ ...waiting, startAt: '1800000060' })
    ).not.toBe(key);
    expect(
      getHoldoutCoveragePeriodKey({ ...waiting, stopAt: '1810000060' })
    ).not.toBe(key);
    expect(
      getHoldoutCoveragePeriodKey({ ...waiting, stoppedAt: '1805000000' })
    ).not.toBe(key);
  });

  it('does not change with what leaves the period as it is', () => {
    const changed: HoldoutGroup = {
      ...waiting,
      name: 'renamed',
      goalIds: ['goal-1'],
      updatedAt: '1800000500',
      startAnalysisAt: '1805000000',
      lastScheduledTransitionFailure: {
        transition: 'START',
        reason: 'INTERNAL',
        firstFailedAt: '1800000100',
        lastFailedAt: '1800000100',
        count: 1
      }
    };
    expect(getHoldoutCoveragePeriodKey(changed)).toBe(
      getHoldoutCoveragePeriodKey(waiting)
    );
  });
});

describe('getHoldoutCoverageRefetchInterval', () => {
  const EMPTY = { periodStartAt: '1800000000', periodEndAt: '1800000000' };
  const BEGUN = { periodStartAt: '1800000000', periodEndAt: '1800000060' };

  it('reads a report whose period has not begun again until it has', () => {
    expect(getHoldoutCoverageRefetchInterval(group('WAITING'), EMPTY)).toBe(
      HOLDOUT_GROUP_COVERAGE_REFETCH_INTERVAL_MS
    );
    expect(getHoldoutCoverageRefetchInterval(group('WAITING'), BEGUN)).toBe(
      false
    );
  });

  // The period begins at the start of the group whether or not the group
  // is started then, so the status does not say that it has begun.
  it('goes by the period of the report, not by the status of the group', () => {
    for (const status of ['WAITING', 'RUNNING', 'ANALYSIS'] as const) {
      expect(getHoldoutCoverageRefetchInterval(group(status), EMPTY)).toBe(
        HOLDOUT_GROUP_COVERAGE_REFETCH_INTERVAL_MS
      );
      expect(getHoldoutCoverageRefetchInterval(group(status), BEGUN)).toBe(
        false
      );
    }
  });

  it('does not read the report again before it was read once', () => {
    expect(getHoldoutCoverageRefetchInterval(group('WAITING'))).toBe(false);
  });

  it('does not wait for the period of a group that is stopped, archived or deleted', () => {
    expect(getHoldoutCoverageRefetchInterval(group('STOPPED'), EMPTY)).toBe(
      false
    );
    expect(
      getHoldoutCoverageRefetchInterval(group('FORCE_STOPPED'), EMPTY)
    ).toBe(false);
    expect(
      getHoldoutCoverageRefetchInterval(
        group('WAITING', { archived: true }),
        EMPTY
      )
    ).toBe(false);
    expect(
      getHoldoutCoverageRefetchInterval(
        group('WAITING', { deleted: true }),
        EMPTY
      )
    ).toBe(false);
  });
});

describe('getHoldoutCoverageEntryActions', () => {
  it('offers an admin to add and to dismiss an open entry while flags can be added', () => {
    (['WAITING', 'RUNNING'] as const).forEach(status =>
      expect(getHoldoutCoverageEntryActions(OPEN, group(status), true)).toEqual(
        {
          add: 'ENABLED',
          dismiss: 'ENABLED',
          editNote: 'UNAVAILABLE',
          restore: 'UNAVAILABLE'
        }
      )
    );
  });

  it('offers only to dismiss an open entry once flags cannot be added', () => {
    (['ANALYSIS', 'STOPPED', 'FORCE_STOPPED'] as const).forEach(status =>
      expect(getHoldoutCoverageEntryActions(OPEN, group(status), true)).toEqual(
        {
          add: 'UNAVAILABLE',
          dismiss: 'ENABLED',
          editNote: 'UNAVAILABLE',
          restore: 'UNAVAILABLE'
        }
      )
    );
  });

  it('offers to edit the note of and to restore a dismissed entry at every status', () => {
    STATUSES.forEach(status => {
      const actions = getHoldoutCoverageEntryActions(
        DISMISSED,
        group(status),
        true
      );
      expect(actions.dismiss).toBe('UNAVAILABLE');
      expect(actions.editNote).toBe('ENABLED');
      expect(actions.restore).toBe('ENABLED');
    });
  });

  it('offers to add a dismissed entry while flags can be added', () => {
    expect(
      getHoldoutCoverageEntryActions(DISMISSED, group('RUNNING'), true).add
    ).toBe('ENABLED');
    expect(
      getHoldoutCoverageEntryActions(DISMISSED, group('ANALYSIS'), true).add
    ).toBe('UNAVAILABLE');
  });

  it('does not offer to add a flag that another group targets', () => {
    const entry = { ...OPEN, otherHoldoutGroupId: 'group-2' };
    STATUSES.forEach(status => {
      const actions = getHoldoutCoverageEntryActions(
        entry,
        group(status),
        true
      );
      expect(actions.add).toBe('UNAVAILABLE');
      expect(actions.dismiss).toBe('ENABLED');
    });
  });

  it('shows an account below the admin role what the status allows, disabled', () => {
    expect(
      getHoldoutCoverageEntryActions(OPEN, group('RUNNING'), false)
    ).toEqual({
      add: 'NEEDS_ADMIN',
      dismiss: 'NEEDS_ADMIN',
      editNote: 'UNAVAILABLE',
      restore: 'UNAVAILABLE'
    });
    expect(
      getHoldoutCoverageEntryActions(DISMISSED, group('ANALYSIS'), false)
    ).toEqual({
      add: 'UNAVAILABLE',
      dismiss: 'UNAVAILABLE',
      editNote: 'NEEDS_ADMIN',
      restore: 'NEEDS_ADMIN'
    });
  });

  it('offers nothing for an archived or a deleted group', () => {
    [{ archived: true }, { deleted: true }].forEach(state =>
      [OPEN, DISMISSED].forEach(entry =>
        [true, false].forEach(isOrganizationAdmin =>
          expect(
            getHoldoutCoverageEntryActions(
              entry,
              group('STOPPED', state),
              isOrganizationAdmin
            )
          ).toEqual({
            add: 'UNAVAILABLE',
            dismiss: 'UNAVAILABLE',
            editNote: 'UNAVAILABLE',
            restore: 'UNAVAILABLE'
          })
        )
      )
    );
  });

  it('offers the same for a group with goals and for one without', () => {
    STATUSES.forEach(status =>
      [OPEN, DISMISSED].forEach(entry =>
        expect(
          getHoldoutCoverageEntryActions(
            entry,
            group(status, { goalIds: ['goal-1'], experimentId: 'exp-1' }),
            true
          )
        ).toEqual(getHoldoutCoverageEntryActions(entry, group(status), true))
      )
    );
  });
});

describe('getHoldoutCoverageReportLimit', () => {
  it('has no limit while an entry can be added and dismissed', () => {
    expect(getHoldoutCoverageReportLimit(group('WAITING'))).toBeUndefined();
    expect(getHoldoutCoverageReportLimit(group('RUNNING'))).toBeUndefined();
  });

  it('says that flags are frozen during the analysis period', () => {
    expect(getHoldoutCoverageReportLimit(group('ANALYSIS'))).toBe('ANALYSIS');
  });

  it('says that the group has stopped', () => {
    expect(getHoldoutCoverageReportLimit(group('STOPPED'))).toBe('STOPPED');
    expect(getHoldoutCoverageReportLimit(group('FORCE_STOPPED'))).toBe(
      'STOPPED'
    );
  });

  it('says that the report of an archived group cannot be changed', () => {
    expect(
      getHoldoutCoverageReportLimit(group('STOPPED', { archived: true }))
    ).toBe('ARCHIVED');
  });
});

describe('the note of a dismissal', () => {
  it('is sent without the whitespace around it', () => {
    expect(normalizeHoldoutCoverageNote('  internal tool \n')).toBe(
      'internal tool'
    );
  });

  it('is required', () => {
    expect(getHoldoutCoverageNoteError('')).toBe('REQUIRED');
    expect(getHoldoutCoverageNoteError(' \n\t ')).toBe('REQUIRED');
    expect(getHoldoutCoverageNoteError('a')).toBeUndefined();
  });

  it('has at most 1,000 characters after trimming', () => {
    expect(getHoldoutCoverageNoteError('a'.repeat(1000))).toBeUndefined();
    expect(
      getHoldoutCoverageNoteError(` ${'a'.repeat(1000)} `)
    ).toBeUndefined();
    expect(getHoldoutCoverageNoteError('a'.repeat(1001))).toBe('TOO_LONG');
  });

  it('counts a character outside the basic plane once, as the API does', () => {
    expect(countHoldoutCoverageNoteCharacters('😀😀')).toBe(2);
    expect(getHoldoutCoverageNoteError('😀'.repeat(1000))).toBeUndefined();
    expect(getHoldoutCoverageNoteError('😀'.repeat(1001))).toBe('TOO_LONG');
    expect(getHoldoutCoverageNoteError('あ'.repeat(1000))).toBeUndefined();
  });
});

describe('isHoldoutCoverageEntryGone', () => {
  it('recognizes a flag that is no longer an entry', () => {
    expect(
      isHoldoutCoverageEntryGone(
        apiError(
          404,
          'holdout:coverage report entry not found, feature_id',
          'NotFoundError'
        )
      )
    ).toBe(true);
  });

  it('recognizes an entry that is no longer dismissed', () => {
    expect(
      isHoldoutCoverageEntryGone(
        apiError(
          404,
          'holdout:coverage dismissal not found, feature_id',
          'NotFoundError'
        )
      )
    ).toBe(true);
  });

  it('does not take a group that is not found for an entry', () => {
    expect(
      isHoldoutCoverageEntryGone(
        apiError(404, 'holdout:holdout group not found', 'NotFoundError')
      )
    ).toBe(false);
  });

  it('does not take the answer of a server without the route for an entry', () => {
    expect(isHoldoutCoverageEntryGone(apiError(404, 'Not Found'))).toBe(false);
    expect(isHoldoutCoverageEntryGone({ response: { status: 404 } })).toBe(
      false
    );
  });

  it('does not take another error for an entry', () => {
    expect(
      isHoldoutCoverageEntryGone(
        apiError(400, 'holdout:coverage report entry not found')
      )
    ).toBe(false);
    expect(isHoldoutCoverageEntryGone(new Error('network'))).toBe(false);
    expect(isHoldoutCoverageEntryGone(undefined)).toBe(false);
  });
});
