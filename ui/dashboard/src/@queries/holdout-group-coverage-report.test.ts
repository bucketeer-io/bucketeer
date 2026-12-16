import { QueryClient } from '@tanstack/react-query';
import { describe, expect, it, vi } from 'vitest';
import {
  HOLDOUT_GROUP_COVERAGE_REPORT_QUERY_KEY,
  invalidateHoldoutGroupCoverageReports,
  toHoldoutGroupCoverageReportQueryKey
} from './holdout-group-coverage-report';

vi.mock('@api/axios-client', () => ({ default: {} }));

const ID = { id: 'group-1', environmentId: 'env-1', pageSize: 50 };
const OPEN = { ...ID, cursor: '0', dismissed: false };
const OPEN_PAGE_2 = { ...ID, cursor: '50', dismissed: false };
const DISMISSED = { ...ID, cursor: '0', dismissed: true };
const ALL = { ...ID, cursor: '0' };

const REPORT = {
  periodStartAt: '1800000000',
  periodEndAt: '1800000060',
  entries: [],
  cursor: '0',
  totalCount: '0'
};

describe('toHoldoutGroupCoverageReportQueryKey', () => {
  it('is another query for another filter, page or period of the group', () => {
    const keys = [
      toHoldoutGroupCoverageReportQueryKey(OPEN, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(OPEN_PAGE_2, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(DISMISSED, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(ALL, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(OPEN, 'STOPPED:1:2:0')
    ].map(key => JSON.stringify(key));
    expect(new Set(keys).size).toBe(keys.length);
  });

  it('starts with the key the cache invalidation goes by', () => {
    expect(toHoldoutGroupCoverageReportQueryKey(OPEN, 'RUNNING:1:2:0')[0]).toBe(
      HOLDOUT_GROUP_COVERAGE_REPORT_QUERY_KEY
    );
  });
});

describe('invalidateHoldoutGroupCoverageReports', () => {
  const read = (queryClient: QueryClient) => {
    const keys = [
      toHoldoutGroupCoverageReportQueryKey(OPEN, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(OPEN_PAGE_2, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(DISMISSED, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(ALL, 'RUNNING:1:2:0'),
      toHoldoutGroupCoverageReportQueryKey(ALL, 'WAITING:1:2:0')
    ];
    keys.forEach(key => queryClient.setQueryData(key, REPORT));
    return keys;
  };

  it('marks the report out of date under every filter and on every page that was read', async () => {
    const queryClient = new QueryClient();
    const keys = read(queryClient);
    keys.forEach(key =>
      expect(queryClient.getQueryState(key)?.isInvalidated).toBe(false)
    );

    await invalidateHoldoutGroupCoverageReports(queryClient);

    keys.forEach(key =>
      expect(queryClient.getQueryState(key)?.isInvalidated).toBe(true)
    );
  });

  it('leaves the group alone', async () => {
    const queryClient = new QueryClient();
    read(queryClient);
    const groupKey = ['holdout-group-details', ID];
    queryClient.setQueryData(groupKey, { holdoutGroup: {} });

    await invalidateHoldoutGroupCoverageReports(queryClient);

    expect(queryClient.getQueryState(groupKey)?.isInvalidated).toBe(false);
  });
});
