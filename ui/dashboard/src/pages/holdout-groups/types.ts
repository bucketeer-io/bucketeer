import {
  CollectionStatusType,
  HoldoutGroupOrderBy,
  HoldoutGroupStatus,
  OrderDirection
} from '@types';

export interface HoldoutGroupFilters {
  page: number;
  orderBy: HoldoutGroupOrderBy;
  orderDirection: OrderDirection;
  searchQuery: string;
  // The tab: groups that are not archived, or the archived ones.
  status: CollectionStatusType;
  statuses?: HoldoutGroupStatus[];
}
