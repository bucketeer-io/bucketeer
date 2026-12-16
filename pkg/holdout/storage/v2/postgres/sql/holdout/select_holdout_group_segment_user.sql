SELECT
    1
FROM
    holdout_group_segment_user
WHERE
    holdout_group_id = $1 AND
    environment_id = $2 AND
    user_id = $3
