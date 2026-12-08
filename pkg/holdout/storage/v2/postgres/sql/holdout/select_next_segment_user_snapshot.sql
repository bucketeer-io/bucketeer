SELECT
    holdout_group_id,
    environment_id
FROM
    holdout_group_segment_user
WHERE
    (holdout_group_id, environment_id) > ($1, $2)
ORDER BY
    holdout_group_id ASC,
    environment_id ASC
LIMIT 1
