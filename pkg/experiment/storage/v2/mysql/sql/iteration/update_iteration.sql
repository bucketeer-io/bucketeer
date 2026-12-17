UPDATE
    experiment_iteration
SET
    feature_version = ?,
    feature_snapshot = ?,
    enrollment = ?,
    status = ?,
    start_at = ?,
    stop_at = ?,
    stopped_at = ?,
    updated_at = ?
WHERE
    id = ? AND
    environment_id = ?
