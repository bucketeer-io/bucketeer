-- holdout_group_coverage_dismissal: the entries of the coverage report of a
-- holdout group that an organization admin dismissed, with the note that
-- says why the flag is left out of the group. One row per dismissed flag;
-- undoing a dismissal, or adding the flag to the group, deletes the row.

CREATE TABLE IF NOT EXISTS holdout_group_coverage_dismissal (
    holdout_group_id VARCHAR(255) NOT NULL,
    environment_id VARCHAR(255) NOT NULL,
    feature_id VARCHAR(255) NOT NULL,
    note TEXT NOT NULL,
    dismissed_by VARCHAR(255) NOT NULL,
    dismissed_at BIGINT NOT NULL,
    PRIMARY KEY (holdout_group_id, environment_id, feature_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
