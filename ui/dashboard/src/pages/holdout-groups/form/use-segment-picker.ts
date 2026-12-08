import { useCallback, useEffect, useMemo, useState } from 'react';
import { useInfiniteQueryUserSegments } from '@queries/user-segments';
import debounce from 'lodash/debounce';
import { UserSegment } from '@types';
import { toSegmentPickerParams } from './segment-picker';

const SEARCH_DELAY_MS = 300;

// The segments of the environment for a picker that searches and loads more
// as it is scrolled. The search is done by the API.
export const useSegmentPicker = ({
  environmentId,
  enabled = true
}: {
  environmentId: string;
  enabled?: boolean;
}) => {
  const [search, setSearch] = useState('');
  const [isTyping, setIsTyping] = useState(false);

  const {
    data,
    isLoading,
    isFetching,
    isFetchingNextPage,
    hasNextPage,
    fetchNextPage
  } = useInfiniteQueryUserSegments({
    params: toSegmentPickerParams(environmentId, search),
    enabled
  });

  const debouncedSearch = useMemo(
    () =>
      debounce((value: string) => {
        setIsTyping(false);
        setSearch(value);
      }, SEARCH_DELAY_MS),
    []
  );

  useEffect(() => () => debouncedSearch.cancel(), [debouncedSearch]);

  const onSearchChange = useCallback(
    (value: string) => {
      if (!value) {
        debouncedSearch.cancel();
        setIsTyping(false);
        setSearch('');
      } else {
        setIsTyping(true);
        debouncedSearch(value);
      }
    },
    [debouncedSearch]
  );

  const loadMore = useCallback(() => {
    if (hasNextPage && !isFetchingNextPage) fetchNextPage();
  }, [hasNextPage, isFetchingNextPage, fetchNextPage]);

  const segments = useMemo<UserSegment[]>(
    () => data?.pages.flatMap(page => page.segments) ?? [],
    [data]
  );

  return {
    segments,
    isInitialLoading: isLoading && !search && !segments.length,
    isSearching: isTyping || (isFetching && !isFetchingNextPage && !!search),
    hasMore: !!hasNextPage,
    isLoadingMore: isFetchingNextPage,
    loadMore,
    onSearchChange
  };
};
