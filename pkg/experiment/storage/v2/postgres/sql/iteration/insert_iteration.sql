INSERT INTO experiment_iteration (
    id,
    experiment_id,
    environment_id,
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
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15
)
