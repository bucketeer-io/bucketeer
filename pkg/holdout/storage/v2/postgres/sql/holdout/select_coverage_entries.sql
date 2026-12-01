SELECT
    f.id,
    f.name,
    f.created_at,
    f.enabled,
    f.maintainer,
    COALESCE((
        SELECT
            MAX(removed.removed_at)
        FROM
            holdout_group_feature removed
        WHERE
            removed.holdout_group_id = $1
            AND removed.environment_id = f.environment_id
            AND removed.feature_id = f.id
    ), 0) AS removed_at,
    d.note,
    d.dismissed_by,
    d.dismissed_at
FROM
    feature f
    LEFT JOIN holdout_group_coverage_dismissal d
        ON d.holdout_group_id = $1
        AND d.environment_id = f.environment_id
        AND d.feature_id = f.id
WHERE
    f.environment_id = $2
    AND f.deleted = FALSE
    AND f.archived = FALSE
    AND f.created_at >= $3
    AND f.created_at < $4
    AND NOT EXISTS (
        SELECT
            1
        FROM
            holdout_group_feature target
        WHERE
            target.holdout_group_id = $1
            AND target.environment_id = f.environment_id
            AND target.feature_id = f.id
            AND target.removed_at = 0
    )
