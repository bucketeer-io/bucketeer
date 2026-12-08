-- holdout_group_scheduled_transition_failure: the last failed scheduled
-- transition of a holdout group, at most one row per group. It is a table of
-- its own so that recording a failure leaves the holdout_group row, and its
-- updated_at, as they were.

CREATE TABLE IF NOT EXISTS holdout_group_scheduled_transition_failure (
    holdout_group_id VARCHAR(255) NOT NULL,
    environment_id VARCHAR(255) NOT NULL,
    transition INT NOT NULL,
    reason INT NOT NULL,
    scheduled_at BIGINT NOT NULL,
    first_failed_at BIGINT NOT NULL,
    last_failed_at BIGINT NOT NULL,
    failure_count INT NOT NULL,
    start_missed BOOL NOT NULL DEFAULT 0,
    PRIMARY KEY (holdout_group_id, environment_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
