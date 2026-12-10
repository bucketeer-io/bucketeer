import { useEffect, useRef, useState } from 'react';
import { nextStatusChangeDelay } from 'utils/experiment-enrollment';

const STATUS_POLL_MS = 30_000;
const MAX_TIMEOUT_MS = 2 ** 31 - 1;

// Calls onChange when the next start or stop time of the experiments passes,
// and every STATUS_POLL_MS after it until their status changes. A timer
// cannot wait longer than MAX_TIMEOUT_MS, so a distant time is reached in
// steps.
export const useRefreshAtStatusChange = (
  experiments:
    { status: string; startAt: string; stopAt: string }[] | undefined,
  onChange: () => void
) => {
  const onChangeRef = useRef(onChange);
  onChangeRef.current = onChange;
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    const delay = nextStatusChangeDelay(experiments ?? [], Date.now());
    if (delay === undefined) return;
    if (delay > MAX_TIMEOUT_MS) {
      const timer = setTimeout(() => setNow(Date.now()), MAX_TIMEOUT_MS);
      return () => clearTimeout(timer);
    }
    const timer = setTimeout(
      () => {
        onChangeRef.current();
        setNow(Date.now());
      },
      delay === 0 ? STATUS_POLL_MS : delay
    );
    return () => clearTimeout(timer);
  }, [experiments, now]);
};
