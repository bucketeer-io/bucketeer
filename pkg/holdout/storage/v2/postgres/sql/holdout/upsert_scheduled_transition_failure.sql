INSERT INTO holdout_group_scheduled_transition_failure AS stored (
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
    $1, $2, $3, $4, $5, $6, $7, 1, FALSE
)
ON CONFLICT (holdout_group_id, environment_id) DO UPDATE SET
    failure_count = CASE
        WHEN stored.transition = EXCLUDED.transition AND stored.scheduled_at = EXCLUDED.scheduled_at
            THEN stored.failure_count + 1
        ELSE 1
    END,
    first_failed_at = CASE
        WHEN stored.transition = EXCLUDED.transition AND stored.scheduled_at = EXCLUDED.scheduled_at
            THEN stored.first_failed_at
        ELSE EXCLUDED.first_failed_at
    END,
    transition = EXCLUDED.transition,
    reason = EXCLUDED.reason,
    scheduled_at = EXCLUDED.scheduled_at,
    last_failed_at = EXCLUDED.last_failed_at,
    start_missed = FALSE
