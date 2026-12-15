-- experiment_iteration: the runs of an experiment. Each one counts one flag
-- version over its own period.
CREATE TABLE experiment_iteration (
    id VARCHAR(255) NOT NULL,
    experiment_id VARCHAR(255) NOT NULL,
    environment_id VARCHAR(255) NOT NULL,
    sequence INTEGER NOT NULL,
    feature_version INTEGER NOT NULL,
    feature_snapshot JSONB NULL,
    enrollment JSONB NULL,
    reset_sampling_seed BOOLEAN NOT NULL DEFAULT FALSE,
    status INTEGER NOT NULL,
    start_at BIGINT NOT NULL,
    stop_at BIGINT NOT NULL,
    stopped_at BIGINT NOT NULL,
    created_by VARCHAR(255) NOT NULL,
    created_at BIGINT NOT NULL,
    updated_at BIGINT NOT NULL,
    PRIMARY KEY (id, environment_id)
);
CREATE UNIQUE INDEX idx_experiment_iteration_sequence ON experiment_iteration (experiment_id, environment_id, sequence);

-- Every existing experiment becomes iteration 1, with the experiment ID as the
-- iteration ID, so its experiment_result row belongs to that iteration.
-- Holdout experiments have no iterations.
INSERT INTO experiment_iteration (
    id, experiment_id, environment_id, sequence, feature_version,
    feature_snapshot, enrollment, reset_sampling_seed, status,
    start_at, stop_at, stopped_at, created_by, created_at, updated_at
)
SELECT
    id, id, environment_id, 1, feature_version,
    NULL, enrollment, FALSE, status,
    start_at, stop_at, stopped_at, maintainer, created_at, updated_at
FROM experiment
WHERE kind = 0;

-- Results are read per experiment once each iteration has its own row.
CREATE INDEX idx_experiment_result_experiment ON experiment_result (experiment_id, environment_id);
