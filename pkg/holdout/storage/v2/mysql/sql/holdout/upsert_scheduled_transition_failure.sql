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
    ?, ?, ?, ?, ?, ?, ?, 1, FALSE
)
ON DUPLICATE KEY UPDATE
    failure_count = IF(
        transition = VALUES(transition) AND scheduled_at = VALUES(scheduled_at),
        failure_count + 1,
        1
    ),
    first_failed_at = IF(
        transition = VALUES(transition) AND scheduled_at = VALUES(scheduled_at),
        first_failed_at,
        VALUES(first_failed_at)
    ),
    transition = VALUES(transition),
    reason = VALUES(reason),
    scheduled_at = VALUES(scheduled_at),
    last_failed_at = VALUES(last_failed_at),
    start_missed = FALSE
