import { HoldoutGroupAssignmentType } from '@types';

// MATCHED_RANGE: a range of users of the same size as the held-out range.
// ALL_OTHER_USERS: every user who evaluates a target flag and is not held
// out.
export type HoldoutGroupComparison = 'MATCHED_RANGE' | 'ALL_OTHER_USERS';

// The users the held-out users of a group with goals are compared with. A
// HASH group has a comparison range next to its held-out range. A SEGMENT
// group has no hash to take such a range from.
export const getHoldoutGroupComparison = (
  assignmentType: HoldoutGroupAssignmentType
): HoldoutGroupComparison =>
  assignmentType === 'HASH' ? 'MATCHED_RANGE' : 'ALL_OTHER_USERS';
