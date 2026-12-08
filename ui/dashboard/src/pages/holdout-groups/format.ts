import { formatLongDateTime } from 'utils/date-time';

// A timestamp of a holdout group as a date and a time, e.g. 2026/11/30 15:00.
export const formatHoldoutGroupDateTime = (value: string) =>
  formatLongDateTime({
    value,
    overrideOptions: {
      month: '2-digit',
      day: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      hour12: false
    },
    locale: 'ja-JP'
  });

// Whether a timestamp of a holdout group is set. The API sends '0' for a
// timestamp that is not.
export const hasHoldoutGroupTimestamp = (value?: string) =>
  !!value && value !== '0';
