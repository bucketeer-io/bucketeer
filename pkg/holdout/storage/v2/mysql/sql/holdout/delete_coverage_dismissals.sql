DELETE FROM holdout_group_coverage_dismissal
WHERE
    holdout_group_id = ?
    AND environment_id = ?
    AND feature_id IN (%s)
