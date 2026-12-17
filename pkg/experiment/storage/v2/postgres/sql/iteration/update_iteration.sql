UPDATE
    experiment_iteration
SET
    feature_version = $1,
    feature_snapshot = $2,
    enrollment = $3,
    status = $4,
    start_at = $5,
    stop_at = $6,
    stopped_at = $7,
    updated_at = $8
WHERE
    id = $9 AND
    environment_id = $10
