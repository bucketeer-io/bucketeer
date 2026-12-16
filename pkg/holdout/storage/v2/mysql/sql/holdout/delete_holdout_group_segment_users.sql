DELETE FROM holdout_group_segment_user
WHERE
    holdout_group_id = ? AND
    environment_id = ?
ORDER BY
    user_id ASC
LIMIT ?
