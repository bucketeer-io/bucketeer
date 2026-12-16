-- holdout_group_scheduled_transition_failure: the last failed scheduled
-- transition of a holdout group, at most one row per group. It is a table of
-- its own so that recording a failure leaves the holdout_group row, and its
-- updated_at, as they were.

CREATE TABLE holdout_group_scheduled_transition_failure (
    holdout_group_id VARCHAR(255) NOT NULL,
    environment_id VARCHAR(255) NOT NULL,
    transition INT NOT NULL,
    reason INT NOT NULL,
    scheduled_at BIGINT NOT NULL,
    first_failed_at BIGINT NOT NULL,
    last_failed_at BIGINT NOT NULL,
    failure_count INT NOT NULL,
    start_missed BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (holdout_group_id, environment_id)
);
