import { HoldoutGroupsFetcherParams } from '@api/holdout-group';
import type { SortingState } from '@tanstack/react-table';
import { LIST_PAGE_SIZE } from 'constants/app';
import { HOLDOUT_GROUP_STATUSES } from 'constants/holdout-group';
import { PAGE_PATH_HOLDOUTS, PAGE_PATH_NEW } from 'constants/routing';
import pickBy from 'lodash/pickBy';
import queryString from 'query-string';
import { HoldoutGroupOrderBy, HoldoutGroupStatus } from '@types';
import { isNotEmpty } from 'utils/data-type';
import { HoldoutGroupFilters } from './types';

export const HOLDOUT_GROUP_DEFAULT_FILTERS: HoldoutGroupFilters = {
  page: 1,
  orderBy: 'CREATED_AT',
  orderDirection: 'DESC',
  searchQuery: '',
  status: 'ACTIVE'
};

// The columns of the list the API can order by, keyed by column ID.
export const HOLDOUT_GROUP_SORTABLE_COLUMNS: Record<
  string,
  HoldoutGroupOrderBy
> = {
  name: 'NAME',
  status: 'STATUS'
};

const ORDER_BYS: readonly HoldoutGroupOrderBy[] = [
  'DEFAULT',
  'NAME',
  'CREATED_AT',
  'UPDATED_AT',
  'STATUS'
];

// The statuses of a filter as a list. A filter read from the URL holds one
// status as a string and several as an array, and may hold anything else.
export const toHoldoutGroupStatuses = (
  value: unknown
): HoldoutGroupStatus[] => {
  const values = Array.isArray(value) ? value : value ? [value] : [];
  return HOLDOUT_GROUP_STATUSES.filter(status => values.includes(status));
};

// The search text of a filter as a string. A filter read from the URL holds
// `true` and `false` as booleans, and a repeated parameter as an array.
export const toHoldoutGroupSearchQuery = (value: unknown): string => {
  const first = Array.isArray(value) ? value[0] : value;
  return first === undefined || first === null ? '' : String(first);
};

// The search, the filters and the page of the list for the query string of
// its URL, as `queryString.parse` reads it. The URL is the only place they
// are kept, so the list always shows what its URL says, whichever way the
// URL was reached. A parameter that is missing or that the list does not
// know takes its default.
export const toHoldoutGroupFilters = (
  options: Record<string, unknown>
): HoldoutGroupFilters => {
  const statuses = toHoldoutGroupStatuses(options.statuses);
  const orderBy = ORDER_BYS.find(item => item === options.orderBy);
  return {
    page: Math.max(1, Math.floor(Number(options.page)) || 1),
    orderBy: orderBy || HOLDOUT_GROUP_DEFAULT_FILTERS.orderBy,
    orderDirection: options.orderDirection === 'ASC' ? 'ASC' : 'DESC',
    searchQuery: toHoldoutGroupSearchQuery(options.searchQuery),
    status: options.status === 'ARCHIVED' ? 'ARCHIVED' : 'ACTIVE',
    ...(statuses.length ? { statuses } : {})
  };
};

type HoldoutGroupOrder = Pick<
  HoldoutGroupFilters,
  'orderBy' | 'orderDirection'
>;

// The order of the list as the sorting of its table: the column the list is
// ordered by and the direction. The table shows no sorting for an order none
// of its columns stands for, such as the default one.
export const toHoldoutGroupSorting = ({
  orderBy,
  orderDirection
}: HoldoutGroupOrder): SortingState => {
  const id = Object.keys(HOLDOUT_GROUP_SORTABLE_COLUMNS).find(
    columnId => HOLDOUT_GROUP_SORTABLE_COLUMNS[columnId] === orderBy
  );
  return id ? [{ id, desc: orderDirection === 'DESC' }] : [];
};

// The order of the list for a sorting of its table. The list is ordered by
// one column, the first of the sorting, and takes its default order when the
// table is not sorted.
export const toHoldoutGroupOrder = (
  sorting: SortingState
): HoldoutGroupOrder => {
  const orderBy = sorting.length
    ? HOLDOUT_GROUP_SORTABLE_COLUMNS[sorting[0].id]
    : undefined;
  return orderBy
    ? { orderBy, orderDirection: sorting[0].desc ? 'DESC' : 'ASC' }
    : {
        orderBy: HOLDOUT_GROUP_DEFAULT_FILTERS.orderBy,
        orderDirection: HOLDOUT_GROUP_DEFAULT_FILTERS.orderDirection
      };
};

// The parameters of the list request for the filters of the page.
export const toHoldoutGroupsFetcherParams = (
  filters: Partial<HoldoutGroupFilters>,
  environmentId: string,
  pageSize: number = LIST_PAGE_SIZE
): HoldoutGroupsFetcherParams => {
  const merged = { ...HOLDOUT_GROUP_DEFAULT_FILTERS, ...filters };
  const page = Math.max(1, Math.floor(Number(merged.page)) || 1);
  const statuses = toHoldoutGroupStatuses(merged.statuses);
  const searchKeyword = toHoldoutGroupSearchQuery(merged.searchQuery).trim();

  return {
    environmentId,
    pageSize,
    cursor: String((page - 1) * pageSize),
    // The filters are read from the URL, so an order the API does not have
    // falls back to the default one.
    orderBy: ORDER_BYS.includes(merged.orderBy)
      ? merged.orderBy
      : HOLDOUT_GROUP_DEFAULT_FILTERS.orderBy,
    orderDirection: merged.orderDirection === 'ASC' ? 'ASC' : 'DESC',
    archived: merged.status === 'ARCHIVED',
    ...(statuses.length ? { statuses } : {}),
    ...(searchKeyword ? { searchKeyword } : {})
  };
};

// The query string of the list URL for the search, the filters and the page
// of the list, with its leading `?`, or nothing when there are none. The
// values are encoded, so a search for `R&D` stays one value.
export const toHoldoutGroupListQueryString = (
  options: Record<string, unknown>
): string => {
  const query = queryString.stringify(options);
  return query ? `?${query}` : '';
};

// The query string of the list URL after a change of some of its filters:
// the filters the list has, with the changed ones replaced. A change of
// anything but the page goes back to the first page, and a filter that is
// cleared leaves the URL.
export const toHoldoutGroupListQueryStringAfterChange = (
  filters: HoldoutGroupFilters,
  values: Partial<HoldoutGroupFilters>
): string =>
  toHoldoutGroupListQueryString(
    pickBy({ ...filters, ...values, page: values.page || 1 }, value =>
      isNotEmpty(value)
    )
  );

// The URLs of the list and of its create form in an environment.
// `search` is the search, the filters and the page of the list as the URL
// holds them, with its leading `?`. Both URLs carry it unchanged, so opening
// the create form and closing it again leaves the list as it was.
export const getHoldoutGroupListPaths = (
  environmentUrlCode: string,
  search: string = ''
) => {
  const base = `/${environmentUrlCode}${PAGE_PATH_HOLDOUTS}`;
  return {
    base,
    list: `${base}${search}`,
    create: `${base}${PAGE_PATH_NEW}${search}`
  };
};
