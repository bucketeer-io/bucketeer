-- enrollment binds an experiment to one strategy of its flag: the ID of the
-- rule, and the sampling seed and the rollout strategy the flag had when the
-- experiment was created. NULL is an experiment that counts every evaluation
-- of the flag version, which is what every existing row is.
ALTER TABLE `experiment` ADD COLUMN `enrollment` JSON NULL, ALGORITHM=INSTANT;
