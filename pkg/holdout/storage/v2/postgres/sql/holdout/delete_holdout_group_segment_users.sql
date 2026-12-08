DELETE FROM holdout_group_segment_user
WHERE
    holdout_group_id = $1 AND
    environment_id = $2 AND
    user_id <= (
        SELECT
            MAX(user_id)
        FROM (
            SELECT
                user_id
            FROM
                holdout_group_segment_user
            WHERE
                holdout_group_id = $1 AND
                environment_id = $2
            ORDER BY
                user_id ASC
            LIMIT $3
        ) AS batch
    )
