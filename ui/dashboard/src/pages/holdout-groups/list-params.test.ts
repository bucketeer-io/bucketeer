import { describe, expect, it } from 'vitest';
import {
  toHoldoutGroupsFetcherParams,
  toHoldoutGroupStatuses
} from './list-params';
import { HoldoutGroupFilters } from './types';

const ENVIRONMENT_ID = 'env-1';

describe('toHoldoutGroupsFetcherParams', () => {
  it('lists the groups that are not archived, newest first, by default', () => {
    expect(toHoldoutGroupsFetcherParams({}, ENVIRONMENT_ID)).toEqual({
      environmentId: ENVIRONMENT_ID,
      pageSize: 50,
      cursor: '0',
      orderBy: 'CREATED_AT',
      orderDirection: 'DESC',
      archived: false
    });
  });

  it('lists the archived groups on the archived tab', () => {
    expect(
      toHoldoutGroupsFetcherParams({ status: 'ARCHIVED' }, ENVIRONMENT_ID)
        .archived
    ).toBe(true);
  });

  it('sends the statuses, the search and the order of the filters', () => {
    expect(
      toHoldoutGroupsFetcherParams(
        {
          statuses: ['RUNNING', 'ANALYSIS'],
          searchQuery: '  program ',
          orderBy: 'NAME',
          orderDirection: 'ASC'
        },
        ENVIRONMENT_ID
      )
    ).toEqual({
      environmentId: ENVIRONMENT_ID,
      pageSize: 50,
      cursor: '0',
      orderBy: 'NAME',
      orderDirection: 'ASC',
      archived: false,
      statuses: ['RUNNING', 'ANALYSIS'],
      searchKeyword: 'program'
    });
  });

  it('turns the page into a cursor', () => {
    expect(
      toHoldoutGroupsFetcherParams({ page: 3 }, ENVIRONMENT_ID).cursor
    ).toBe('100');
    expect(
      toHoldoutGroupsFetcherParams({ page: 2 }, ENVIRONMENT_ID, 20)
    ).toMatchObject({ cursor: '20', pageSize: 20 });
  });

  it('falls back to the first page for a page that is not a number', () => {
    expect(
      toHoldoutGroupsFetcherParams(
        { page: 'x' } as unknown as HoldoutGroupFilters,
        ENVIRONMENT_ID
      ).cursor
    ).toBe('0');
  });

  it('falls back to the default order for an order the API does not have', () => {
    expect(
      toHoldoutGroupsFetcherParams(
        {
          orderBy: 'GOALS_COUNT',
          orderDirection: 'UP'
        } as unknown as HoldoutGroupFilters,
        ENVIRONMENT_ID
      )
    ).toMatchObject({ orderBy: 'CREATED_AT', orderDirection: 'DESC' });
  });
});

describe('toHoldoutGroupStatuses', () => {
  it('reads one status and several', () => {
    expect(toHoldoutGroupStatuses('RUNNING')).toEqual(['RUNNING']);
    expect(toHoldoutGroupStatuses(['STOPPED', 'WAITING'])).toEqual([
      'WAITING',
      'STOPPED'
    ]);
  });

  it('drops what is not a status', () => {
    expect(toHoldoutGroupStatuses(['RUNNING', 'DONE', 3])).toEqual(['RUNNING']);
    expect(toHoldoutGroupStatuses(undefined)).toEqual([]);
    expect(toHoldoutGroupStatuses(true)).toEqual([]);
  });
});
