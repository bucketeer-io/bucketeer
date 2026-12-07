import { HOLDOUT_GROUP_PERCENTAGE_DECIMALS } from 'constants/holdout-group';

// A range [from, to) on the hash ring, in percent of the ring.
export interface HashRingRange {
  from: number;
  to: number;
}

export interface HoldoutHashRingRanges {
  // The users held out.
  holdout: HashRingRange[];
  // The users of the same size next to them that the measurement compares
  // the held out users with.
  comparison: HashRingRange[];
}

const round = (value: number) => {
  const factor = 10 ** HOLDOUT_GROUP_PERCENTAGE_DECIMALS;
  return Math.round(value * factor) / factor;
};

// The ranges of an arc that starts at `start` and is `length` long. An arc
// that passes 100 continues from 0, so it is returned as two ranges.
const arcRanges = (start: number, length: number): HashRingRange[] => {
  const from = round(((start % 100) + 100) % 100);
  const end = round(from + length);
  if (end <= 100) return [{ from, to: end }];
  return [
    { from, to: 100 },
    { from: 0, to: round(end - 100) }
  ];
};

// The ranges of the ring a HASH group uses: the holdout starts at
// `bucketStart` and the comparison range follows it directly.
export const getHoldoutHashRingRanges = (
  bucketStart: number,
  percentage: number
): HoldoutHashRingRanges => ({
  holdout: arcRanges(bucketStart, percentage),
  comparison: arcRanges(bucketStart + percentage, percentage)
});
