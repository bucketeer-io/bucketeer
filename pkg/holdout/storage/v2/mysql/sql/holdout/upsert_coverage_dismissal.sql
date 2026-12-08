INSERT INTO holdout_group_coverage_dismissal (
    holdout_group_id,
    environment_id,
    feature_id,
    note,
    dismissed_by,
    dismissed_at
) VALUES (
    ?, ?, ?, ?, ?, ?
) ON DUPLICATE KEY UPDATE
    note = VALUES(note),
    dismissed_by = VALUES(dismissed_by),
    dismissed_at = VALUES(dismissed_at)
