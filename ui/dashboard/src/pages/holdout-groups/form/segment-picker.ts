import { UserSegmentsFetcherParams } from '@api/user-segment';
import { LIST_PAGE_SIZE } from 'constants/app';

// The request of one page of the segments the picker offers. The text typed
// into the picker is part of the request, so a search finds a segment that
// is not among the pages loaded so far.
export const toSegmentPickerParams = (
  environmentId: string,
  search: string = '',
  pageSize: number = LIST_PAGE_SIZE
): Omit<UserSegmentsFetcherParams, 'cursor'> => {
  const searchKeyword = search.trim();
  return {
    environmentId,
    pageSize,
    ...(searchKeyword ? { searchKeyword } : {})
  };
};
