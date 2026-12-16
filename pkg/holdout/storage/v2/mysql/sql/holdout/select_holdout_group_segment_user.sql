SELECT
    1
FROM
    holdout_group_segment_user
WHERE
    holdout_group_id = ? AND
    environment_id = ? AND
    user_id = ?
