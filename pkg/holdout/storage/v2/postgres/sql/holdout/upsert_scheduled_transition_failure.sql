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
    $1, $2, $3, $4, $5, $6, $7, $8, $9
)
ON CONFLICT (holdout_group_id, environment_id) DO UPDATE SET
    transition = EXCLUDED.transition,
    reason = EXCLUDED.reason,
    scheduled_at = EXCLUDED.scheduled_at,
    first_failed_at = EXCLUDED.first_failed_at,
    last_failed_at = EXCLUDED.last_failed_at,
    failure_count = EXCLUDED.failure_count,
    start_missed = EXCLUDED.start_missed
