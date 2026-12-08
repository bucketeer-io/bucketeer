INSERT INTO holdout_group_coverage_dismissal (
    holdout_group_id,
    environment_id,
    feature_id,
    note,
    dismissed_by,
    dismissed_at
) VALUES (
    $1, $2, $3, $4, $5, $6
)
ON CONFLICT (holdout_group_id, environment_id, feature_id) DO UPDATE SET
    note = EXCLUDED.note,
    dismissed_by = EXCLUDED.dismissed_by,
    dismissed_at = EXCLUDED.dismissed_at
