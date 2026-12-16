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
            removed.holdout_group_id = ?
            AND removed.environment_id = f.environment_id
            AND removed.feature_id = f.id
    ), 0) AS removed_at,
    d.note,
    d.dismissed_by,
    d.dismissed_at
FROM
    feature f
    LEFT JOIN holdout_group_coverage_dismissal d
        ON d.holdout_group_id = ?
        AND d.environment_id = f.environment_id
        AND d.feature_id = f.id
WHERE
    f.environment_id = ?
    AND f.deleted = 0
    AND f.archived = 0
    AND f.created_at >= ?
    AND f.created_at < ?
    AND NOT EXISTS (
        SELECT
            1
        FROM
            holdout_group_feature target
        WHERE
            target.holdout_group_id = ?
            AND target.environment_id = f.environment_id
            AND target.feature_id = f.id
            AND target.removed_at = 0
    )
