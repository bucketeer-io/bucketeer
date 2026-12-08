SELECT
    holdout_group_id,
    environment_id
FROM
    holdout_group_segment_user
WHERE
    (holdout_group_id = ? AND environment_id > ?)
    OR holdout_group_id > ?
ORDER BY
    holdout_group_id ASC,
    environment_id ASC
LIMIT 1
