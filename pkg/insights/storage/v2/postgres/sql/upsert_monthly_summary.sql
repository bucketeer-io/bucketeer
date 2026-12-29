INSERT INTO monthly_summary (
    environment_id,
    source_id,
    yearmonth,
    mau,
    request_count,
    created_at,
    updated_at
) VALUES %s
ON CONFLICT (environment_id, yearmonth, source_id) DO UPDATE SET
    mau = GREATEST(monthly_summary.mau, EXCLUDED.mau),
    request_count = GREATEST(monthly_summary.request_count, EXCLUDED.request_count),
    updated_at = EXCLUDED.updated_at
