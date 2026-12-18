-- atlas:txmode none

-- The organization and environment data deletion deletes by environment_id, so
-- every target table gets an index on it; without one the delete scans the
-- table and locks the rows of every other environment.
CREATE INDEX CONCURRENTLY idx_api_key_environment_id ON api_key (environment_id);
CREATE INDEX CONCURRENTLY idx_auto_ops_rule_environment_id ON auto_ops_rule (environment_id);
CREATE INDEX CONCURRENTLY idx_code_reference_environment_id ON code_reference (environment_id);
CREATE INDEX CONCURRENTLY idx_experiment_environment_id ON experiment (environment_id);
CREATE INDEX CONCURRENTLY idx_experiment_iteration_environment_id ON experiment_iteration (environment_id);
CREATE INDEX CONCURRENTLY idx_experiment_result_environment_id ON experiment_result (environment_id);
CREATE INDEX CONCURRENTLY idx_feature_environment_id ON feature (environment_id);
CREATE INDEX CONCURRENTLY idx_flag_trigger_environment_id ON flag_trigger (environment_id);
CREATE INDEX CONCURRENTLY idx_goal_environment_id ON goal (environment_id);
CREATE INDEX CONCURRENTLY idx_holdout_group_coverage_dismissal_environment_id ON holdout_group_coverage_dismissal (environment_id);
CREATE INDEX CONCURRENTLY idx_holdout_group_feature_environment_id ON holdout_group_feature (environment_id);
CREATE INDEX CONCURRENTLY idx_holdout_group_scheduled_transition_failure_environment_id ON holdout_group_scheduled_transition_failure (environment_id);
CREATE INDEX CONCURRENTLY idx_holdout_group_segment_user_environment_id ON holdout_group_segment_user (environment_id);
CREATE INDEX CONCURRENTLY idx_ops_count_environment_id ON ops_count (environment_id);
CREATE INDEX CONCURRENTLY idx_ops_progressive_rollout_environment_id ON ops_progressive_rollout (environment_id);
CREATE INDEX CONCURRENTLY idx_push_environment_id ON push (environment_id);
CREATE INDEX CONCURRENTLY idx_segment_environment_id ON segment (environment_id);
CREATE INDEX CONCURRENTLY idx_segment_user_environment_id ON segment_user (environment_id);
CREATE INDEX CONCURRENTLY idx_subscription_environment_id ON subscription (environment_id);
CREATE INDEX CONCURRENTLY idx_tag_environment_id ON tag (environment_id);
