UPDATE
    holdout_group_scheduled_transition_failure
SET
    start_missed = TRUE
WHERE
    holdout_group_id = ? AND
    environment_id = ? AND
    transition = ? AND
    scheduled_at = ?
