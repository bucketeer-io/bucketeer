import {
  AutoOpsRule,
  DatetimeClause,
  Experiment,
  ExperimentEnrollment,
  FeatureRule,
  FeatureRuleStrategy,
  Rollout,
  StrategyType
} from '@types';

export type EnrollmentRejectReason = 'not-rollout' | 'one-variation';

export interface EnrollmentRuleChoice {
  ruleId: string;
  ruleIndex: number;
  isDefault: boolean;
  rejectReason: EnrollmentRejectReason | null;
  audiencePercentage: number;
  outsideVariationId: string;
  variations: {
    variation: string;
    weight: number;
  }[];
}

export function weightToPercent(weight: number): number {
  return weight / 1000;
}

export function hasEnrollment(
  enrollment: ExperimentEnrollment | null | undefined
): enrollment is ExperimentEnrollment {
  return (enrollment ?? null) !== null;
}

export function servedVariations(
  variations: { variation: string; weight: number }[] | undefined
) {
  const seen = new Set<string>();
  return (variations ?? []).filter(variation => {
    if (variation.weight <= 0 || seen.has(variation.variation)) return false;
    seen.add(variation.variation);
    return true;
  });
}

function choiceFromStrategy(
  ruleId: string,
  ruleIndex: number,
  isDefault: boolean,
  strategy: FeatureRuleStrategy | undefined
): EnrollmentRuleChoice {
  const rollout =
    strategy?.type === StrategyType.ROLLOUT
      ? strategy.rolloutStrategy
      : undefined;
  const variations = rollout?.variations ?? [];
  const served = servedVariations(variations);
  let rejectReason: EnrollmentRejectReason | null = null;
  if (!rollout) {
    rejectReason = 'not-rollout';
  } else if (served.length < 2) {
    rejectReason = 'one-variation';
  }
  return {
    ruleId,
    ruleIndex,
    isDefault,
    rejectReason,
    audiencePercentage: rollout?.audience?.percentage ?? 0,
    outsideVariationId: rollout?.audience?.defaultVariation ?? '',
    variations
  };
}

export function listEnrollmentRules(input: {
  rules?: FeatureRule[];
  defaultStrategy?: FeatureRuleStrategy;
}): EnrollmentRuleChoice[] {
  const rules = (input.rules ?? []).map((rule, index) =>
    choiceFromStrategy(rule.id, index + 1, false, rule.strategy)
  );
  return [...rules, choiceFromStrategy('', 0, true, input.defaultStrategy)];
}

// The audience gate runs only for a percentage from 1 to 99. At 0 and at 100
// every user the strategy serves is in the experiment.
export function audienceLeavesUsersOut(percentage: number): boolean {
  return percentage >= 1 && percentage <= 99;
}

export function hasWaitingOrRunningRollout(
  rollouts: Rollout[] | undefined
): boolean {
  return (rollouts ?? []).some(
    rollout => rollout.status === 'WAITING' || rollout.status === 'RUNNING'
  );
}

function asDatetimeClause(
  clause: AutoOpsRule['clauses'][number]['clause']
): DatetimeClause | null {
  if (!clause || typeof clause !== 'object' || !('time' in clause)) {
    return null;
  }
  return clause;
}

// Earliest execution that is still pending. Zero when the rule has none.
export function nextScheduleExecution(rule: AutoOpsRule): number {
  let earliest = Number.POSITIVE_INFINITY;
  for (const clause of rule.clauses ?? []) {
    const datetime = asDatetimeClause(clause.clause);
    if (!datetime) continue;
    if (clause.isRecurring) {
      const next = Number(datetime.nextExecutionAt ?? 0);
      if (next > 0 && next < earliest) earliest = next;
      continue;
    }
    if (Number(clause.executedAt ?? 0) !== 0) continue;
    const time = Number(datetime.time ?? 0);
    if (time > 0 && time < earliest) earliest = time;
  }
  return earliest === Number.POSITIVE_INFINITY ? 0 : earliest;
}

export function scheduleRunsBeforeStop(
  rules: AutoOpsRule[] | undefined,
  stopAt: number
): boolean {
  if (!stopAt) return false;
  return (rules ?? []).some(rule => {
    if (rule.deleted || rule.opsType !== 'SCHEDULE') return false;
    if (rule.autoOpsStatus !== 'WAITING' && rule.autoOpsStatus !== 'RUNNING') {
      return false;
    }
    const next = nextScheduleExecution(rule);
    return next > 0 && next <= stopAt;
  });
}

export function activeEnrollmentExperiment(
  experiments: Experiment[] | undefined
): Experiment | undefined {
  return (experiments ?? []).find(
    experiment =>
      hasEnrollment(experiment.enrollment) &&
      (experiment.status === 'WAITING' || experiment.status === 'RUNNING')
  );
}

export function variationLabel(
  variations: { id: string; name?: string; value?: string }[] | undefined,
  id: string
): string {
  const found = (variations ?? []).find(variation => variation.id === id);
  if (!found) return id;
  return found.name || found.value || id;
}
