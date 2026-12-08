DELETE FROM holdout_group_coverage_dismissal
WHERE
    holdout_group_id = $1
    AND environment_id = $2
    AND feature_id IN (%s)
