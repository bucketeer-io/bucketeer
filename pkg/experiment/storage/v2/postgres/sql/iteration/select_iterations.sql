SELECT
    id,
    experiment_id,
    sequence,
    feature_version,
    feature_snapshot,
    enrollment,
    reset_sampling_seed,
    status,
    start_at,
    stop_at,
    stopped_at,
    created_by,
    created_at,
    updated_at
FROM
    experiment_iteration
WHERE
    experiment_id = $1 AND
    environment_id = $2
ORDER BY
    sequence ASC
