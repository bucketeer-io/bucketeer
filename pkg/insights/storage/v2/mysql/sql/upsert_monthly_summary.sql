INSERT INTO monthly_summary (
    environment_id,
    source_id,
    yearmonth,
    mau,
    request_count,
    created_at,
    updated_at
) VALUES %s
ON DUPLICATE KEY UPDATE
    mau = GREATEST(mau, VALUES(mau)),
    request_count = GREATEST(request_count, VALUES(request_count)),
    updated_at = VALUES(updated_at)
