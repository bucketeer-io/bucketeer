INSERT INTO holdout_group_scheduled_transition_failure (
    holdout_group_id,
    environment_id,
    transition,
    reason,
    scheduled_at,
    first_failed_at,
    last_failed_at,
    failure_count,
    start_missed
) VALUES (
    ?, ?, ?, ?, ?, ?, ?, ?, ?
)
ON DUPLICATE KEY UPDATE
    transition = VALUES(transition),
    reason = VALUES(reason),
    scheduled_at = VALUES(scheduled_at),
    first_failed_at = VALUES(first_failed_at),
    last_failed_at = VALUES(last_failed_at),
    failure_count = VALUES(failure_count),
    start_missed = VALUES(start_missed)
