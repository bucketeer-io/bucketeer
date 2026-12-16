import queryString from 'query-string';
import { describe, expect, it } from 'vitest';
import {
  getHoldoutGroupListPaths,
  HOLDOUT_GROUP_DEFAULT_FILTERS,
  toHoldoutGroupFilters,
  toHoldoutGroupListQueryString,
  toHoldoutGroupListQueryStringAfterChange,
  toHoldoutGroupOrder,
  toHoldoutGroupSearchQuery,
  toHoldoutGroupsFetcherParams,
  toHoldoutGroupSorting,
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

  it('searches for the words true and false, which the URL holds as booleans', () => {
    for (const value of [true, false]) {
      expect(
        toHoldoutGroupsFetcherParams(
          { searchQuery: value } as unknown as HoldoutGroupFilters,
          ENVIRONMENT_ID
        ).searchKeyword
      ).toBe(String(value));
    }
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

describe('toHoldoutGroupSearchQuery', () => {
  it('keeps a string as it is', () => {
    expect(toHoldoutGroupSearchQuery('  program ')).toBe('  program ');
    expect(toHoldoutGroupSearchQuery('')).toBe('');
  });

  it('reads a boolean as the word that was searched for', () => {
    expect(toHoldoutGroupSearchQuery(true)).toBe('true');
    expect(toHoldoutGroupSearchQuery(false)).toBe('false');
  });

  it('reads the first value of a repeated parameter', () => {
    expect(toHoldoutGroupSearchQuery(['a', 'b'])).toBe('a');
  });

  it('is empty when there is no search', () => {
    expect(toHoldoutGroupSearchQuery(undefined)).toBe('');
    expect(toHoldoutGroupSearchQuery(null)).toBe('');
    expect(toHoldoutGroupSearchQuery([])).toBe('');
  });
});

describe('toHoldoutGroupFilters', () => {
  const read = (search: string) =>
    toHoldoutGroupFilters(queryString.parse(search, { parseBooleans: true }));

  it('is the default list for a URL without a query string', () => {
    expect(read('')).toEqual(HOLDOUT_GROUP_DEFAULT_FILTERS);
  });

  it('reads the search, the filters, the order and the page of the URL', () => {
    expect(
      read(
        '?page=3&searchQuery=R%26D&status=ARCHIVED&statuses=RUNNING&statuses=ANALYSIS&orderBy=NAME&orderDirection=ASC'
      )
    ).toEqual({
      page: 3,
      orderBy: 'NAME',
      orderDirection: 'ASC',
      searchQuery: 'R&D',
      status: 'ARCHIVED',
      statuses: ['RUNNING', 'ANALYSIS']
    });
  });

  it('reads a single status as a list and a search of true as text', () => {
    expect(read('?statuses=WAITING&searchQuery=true')).toEqual({
      ...HOLDOUT_GROUP_DEFAULT_FILTERS,
      searchQuery: 'true',
      statuses: ['WAITING']
    });
  });

  it('takes the default for a value the list does not know', () => {
    expect(
      read(
        '?page=0&orderBy=PRICE&orderDirection=UP&status=DELETED&statuses=PAUSED'
      )
    ).toEqual(HOLDOUT_GROUP_DEFAULT_FILTERS);
    expect(read('?page=abc').page).toBe(1);
    expect(read('?page=2.9').page).toBe(2);
  });

  it('reads back the URL the list writes for its filters', () => {
    const lists: HoldoutGroupFilters[] = [
      HOLDOUT_GROUP_DEFAULT_FILTERS,
      { ...HOLDOUT_GROUP_DEFAULT_FILTERS, page: 4, searchQuery: 'step #1' },
      {
        page: 2,
        orderBy: 'STATUS',
        orderDirection: 'ASC',
        searchQuery: 'a+b c',
        status: 'ARCHIVED',
        statuses: ['STOPPED', 'FORCE_STOPPED']
      }
    ];
    for (const filters of lists) {
      expect(read(toHoldoutGroupListQueryString({ ...filters }))).toEqual(
        filters
      );
    }
  });
});

describe('toHoldoutGroupSorting', () => {
  const read = (search: string) =>
    toHoldoutGroupSorting(
      toHoldoutGroupFilters(queryString.parse(search, { parseBooleans: true }))
    );

  it('shows the order of the URL on the column the list is ordered by', () => {
    expect(read('?orderBy=NAME&orderDirection=ASC')).toEqual([
      { id: 'name', desc: false }
    ]);
    expect(read('?orderBy=STATUS&orderDirection=DESC')).toEqual([
      { id: 'status', desc: true }
    ]);
  });

  it('shows no sorting for an order that no column stands for', () => {
    expect(read('')).toEqual([]);
    expect(read('?orderBy=UPDATED_AT&orderDirection=ASC')).toEqual([]);
    expect(read('?orderBy=PRICE')).toEqual([]);
  });
});

describe('toHoldoutGroupOrder', () => {
  it('orders the list by the sorted column', () => {
    expect(toHoldoutGroupOrder([{ id: 'name', desc: false }])).toEqual({
      orderBy: 'NAME',
      orderDirection: 'ASC'
    });
    expect(toHoldoutGroupOrder([{ id: 'status', desc: true }])).toEqual({
      orderBy: 'STATUS',
      orderDirection: 'DESC'
    });
  });

  it('orders the list by the first column of a sorting of several', () => {
    expect(
      toHoldoutGroupOrder([
        { id: 'status', desc: false },
        { id: 'name', desc: true }
      ])
    ).toEqual({ orderBy: 'STATUS', orderDirection: 'ASC' });
  });

  it('takes the default order when the table is not sorted', () => {
    const order = { orderBy: 'CREATED_AT', orderDirection: 'DESC' };
    expect(toHoldoutGroupOrder([])).toEqual(order);
    expect(toHoldoutGroupOrder([{ id: 'goals', desc: false }])).toEqual(order);
  });

  it('is shown by the table as the sorting it was made from', () => {
    const sortings = [
      [],
      [{ id: 'name', desc: false }],
      [{ id: 'name', desc: true }],
      [{ id: 'status', desc: false }],
      [{ id: 'status', desc: true }]
    ];
    for (const sorting of sortings) {
      expect(toHoldoutGroupSorting(toHoldoutGroupOrder(sorting))).toEqual(
        sorting
      );
    }
  });
});

describe('toHoldoutGroupListQueryStringAfterChange', () => {
  const archived: HoldoutGroupFilters = {
    page: 3,
    orderBy: 'NAME',
    orderDirection: 'ASC',
    searchQuery: '',
    status: 'ARCHIVED',
    statuses: ['STOPPED']
  };
  const change = (
    filters: HoldoutGroupFilters,
    values: Partial<HoldoutGroupFilters>
  ) =>
    toHoldoutGroupFilters(
      queryString.parse(
        toHoldoutGroupListQueryStringAfterChange(filters, values),
        { parseBooleans: true }
      )
    );

  it('changes the search and leaves the tab, the filter and the order', () => {
    expect(change(archived, { searchQuery: 'program' })).toEqual({
      ...archived,
      page: 1,
      searchQuery: 'program'
    });
  });

  it('goes back to the first page unless the page is what changes', () => {
    expect(change(archived, { status: 'ACTIVE' }).page).toBe(1);
    expect(change(archived, { orderDirection: 'DESC' }).page).toBe(1);
    expect(change(archived, { page: 5 })).toEqual({ ...archived, page: 5 });
  });

  it('takes a cleared filter and an emptied search out of the URL', () => {
    expect(
      toHoldoutGroupListQueryStringAfterChange(
        { ...archived, searchQuery: 'program' },
        { searchQuery: '', statuses: undefined }
      )
    ).toBe('?orderBy=NAME&orderDirection=ASC&page=1&status=ARCHIVED');
  });
});

describe('getHoldoutGroupListPaths', () => {
  it('builds the URLs of the list and of its create form', () => {
    expect(getHoldoutGroupListPaths('production')).toEqual({
      base: '/production/holdouts',
      list: '/production/holdouts',
      create: '/production/holdouts/new'
    });
  });

  it('keeps the search, the filters and the page on both, unchanged', () => {
    const search = '?page=2&searchQuery=R%26D%20%231&statuses=RUNNING';
    expect(getHoldoutGroupListPaths('production', search)).toEqual({
      base: '/production/holdouts',
      list: `/production/holdouts${search}`,
      create: `/production/holdouts/new${search}`
    });
  });
});

describe('toHoldoutGroupListQueryString', () => {
  it('is empty when the list has no search, filter or page', () => {
    expect(toHoldoutGroupListQueryString({})).toBe('');
  });

  it('writes the filters of the list', () => {
    expect(
      toHoldoutGroupListQueryString({
        page: 2,
        status: 'ACTIVE',
        statuses: ['RUNNING', 'ANALYSIS']
      })
    ).toBe('?page=2&status=ACTIVE&statuses=RUNNING&statuses=ANALYSIS');
  });

  it('keeps a search with characters that have a meaning in a URL as one value', () => {
    for (const searchQuery of ['R&D', 'a=b', 'step #1', '100%', 'a+b c']) {
      const search = toHoldoutGroupListQueryString({
        searchQuery,
        status: 'ACTIVE'
      });
      expect(queryString.parse(search)).toEqual({
        searchQuery,
        status: 'ACTIVE'
      });
    }
  });
});
