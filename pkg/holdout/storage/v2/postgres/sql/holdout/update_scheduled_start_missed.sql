UPDATE
    holdout_group_scheduled_transition_failure
SET
    start_missed = TRUE
WHERE
    holdout_group_id = $1 AND
    environment_id = $2 AND
    transition = $3 AND
    scheduled_at = $4
