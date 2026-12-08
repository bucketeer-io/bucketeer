SELECT
    holdout_group_id,
    feature_id,
    environment_id,
    note,
    dismissed_by,
    dismissed_at
FROM
    holdout_group_coverage_dismissal
WHERE
    holdout_group_id = ?
    AND environment_id = ?
    AND feature_id = ?
