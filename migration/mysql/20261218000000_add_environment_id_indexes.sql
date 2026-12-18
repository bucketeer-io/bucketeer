-- The organization and environment data deletion deletes by environment_id, so
-- every target table gets an index on it; without one the delete scans the
-- table and locks the rows of every other environment.
ALTER TABLE `api_key` ADD INDEX `idx_api_key_environment_id` (`environment_id`);
ALTER TABLE `auto_ops_rule` ADD INDEX `idx_auto_ops_rule_environment_id` (`environment_id`);
ALTER TABLE `code_reference` ADD INDEX `idx_code_reference_environment_id` (`environment_id`);
ALTER TABLE `experiment` ADD INDEX `idx_experiment_environment_id` (`environment_id`);
ALTER TABLE `experiment_iteration` ADD INDEX `idx_experiment_iteration_environment_id` (`environment_id`);
ALTER TABLE `experiment_result` ADD INDEX `idx_experiment_result_environment_id` (`environment_id`);
ALTER TABLE `feature` ADD INDEX `idx_feature_environment_id` (`environment_id`);
ALTER TABLE `flag_trigger` ADD INDEX `idx_flag_trigger_environment_id` (`environment_id`);
ALTER TABLE `goal` ADD INDEX `idx_goal_environment_id` (`environment_id`);
ALTER TABLE `holdout_group_coverage_dismissal` ADD INDEX `idx_holdout_group_coverage_dismissal_environment_id` (`environment_id`);
ALTER TABLE `holdout_group_feature` ADD INDEX `idx_holdout_group_feature_environment_id` (`environment_id`);
ALTER TABLE `holdout_group_scheduled_transition_failure` ADD INDEX `idx_holdout_group_scheduled_transition_failure_environment_id` (`environment_id`);
ALTER TABLE `holdout_group_segment_user` ADD INDEX `idx_holdout_group_segment_user_environment_id` (`environment_id`);
ALTER TABLE `ops_count` ADD INDEX `idx_ops_count_environment_id` (`environment_id`);
ALTER TABLE `ops_progressive_rollout` ADD INDEX `idx_ops_progressive_rollout_environment_id` (`environment_id`);
ALTER TABLE `push` ADD INDEX `idx_push_environment_id` (`environment_id`);
ALTER TABLE `segment` ADD INDEX `idx_segment_environment_id` (`environment_id`);
ALTER TABLE `segment_user` ADD INDEX `idx_segment_user_environment_id` (`environment_id`);
ALTER TABLE `subscription` ADD INDEX `idx_subscription_environment_id` (`environment_id`);
ALTER TABLE `tag` ADD INDEX `idx_tag_environment_id` (`environment_id`);
