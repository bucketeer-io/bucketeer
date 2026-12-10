import {
  AutoOpsRule,
  DatetimeClause,
  Experiment,
  ExperimentEnrollment,
  FeatureRule,
  FeatureRuleClauseOperator,
  FeatureRuleStrategy,
  Rollout,
  StrategyType
} from '@types';

export interface EnrollmentRuleChoice {
  ruleId: string;
  ruleIndex: number;
  isDefault: boolean;
  strategy?: FeatureRuleStrategy;
}

type EnrollmentRolloutStrategy = ExperimentEnrollment['rolloutStrategy'];

// The rollout of an experiment as the targeting controls edit it: weights and
// the audience are percents.
export interface EnrollmentRolloutForm {
  variations: { variation: string; weight: number }[];
  audience: { percentage: number; defaultVariation: string };
}

export type EnrollmentRolloutIssue =
  | 'weight-range'
  | 'weights-sum'
  | 'one-variation'
  | 'audience-range'
  | 'outside-variation'
  | 'baseline-unserved';

const FULL_WEIGHT = 100000;

export function weightToPercent(weight: number): number {
  return weight / 1000;
}

export function percentToWeight(percent: number): number {
  return Math.round(Number(percent || 0) * 1000);
}

// The split the targeting page gives for "Split equally": hundredths, with the
// remainder on the first variations.
export function evenSplit(
  variationIds: string[]
): EnrollmentRolloutForm['variations'] {
  const count = variationIds.length;
  if (count === 0) return [];
  const base = Math.floor((100 / count) * 100) / 100;
  const remainder = Math.round((100 - base * count) * 100);
  return variationIds.map((variation, index) => ({
    variation,
    weight: Math.round((index < remainder ? base + 0.01 : base) * 100) / 100
  }));
}

// The variations in `entries` that the flag still has, in their order,
// followed by the other variations of the flag. Users are bucketed in the
// order of the rollout, so reordering it would move them.
function inRolloutOrder<T extends { variation: string }>(
  entries: T[],
  variationIds: string[],
  added: (variation: string) => T
): T[] {
  const known = new Set(variationIds);
  const seen = new Set<string>();
  const kept = entries.filter(item => {
    if (!known.has(item.variation) || seen.has(item.variation)) return false;
    seen.add(item.variation);
    return true;
  });
  return [...kept, ...variationIds.filter(id => !seen.has(id)).map(added)];
}

// The share of users a stored rollout enrolls. The API treats an audience of
// 0, or none, as everyone.
export function storedAudiencePercentage(
  rollout: EnrollmentRolloutStrategy | undefined
): number {
  const percentage = Number(rollout?.audience?.percentage ?? 0);
  return audienceLeavesUsersOut(percentage) ? percentage : 100;
}

// Every variation of the flag with the weight the rollout gives it, in the
// order of the rollout. An audience of 0 serves everyone, as 100 does.
export function rolloutToForm(
  variationIds: string[],
  rollout: EnrollmentRolloutStrategy | undefined
): EnrollmentRolloutForm {
  const percentage = storedAudiencePercentage(rollout);
  const gated = audienceLeavesUsersOut(percentage);
  return {
    variations: inRolloutOrder(
      (rollout?.variations ?? []).map(item => ({
        variation: item.variation,
        weight: weightToPercent(Number(item.weight))
      })),
      variationIds,
      variation => ({ variation, weight: 0 })
    ),
    audience: {
      percentage,
      defaultVariation: gated ? (rollout?.audience?.defaultVariation ?? '') : ''
    }
  };
}

// Fits an edited rollout to the current variations of the flag: kept
// variations keep their weight and place, new ones join at the end at 0%,
// and removed ones leave. Returns the same object when nothing changes.
export function reconcileEnrollmentRollout(
  form: EnrollmentRolloutForm,
  variationIds: string[]
): EnrollmentRolloutForm {
  const variations = inRolloutOrder(form.variations, variationIds, id => ({
    variation: id,
    weight: 0
  }));
  const outside = form.audience.defaultVariation;
  const defaultVariation = variationIds.includes(outside) ? outside : '';
  const unchanged =
    defaultVariation === outside &&
    variations.length === form.variations.length &&
    variations.every(
      (item, index) => item.variation === form.variations[index].variation
    );
  if (unchanged) return form;
  return {
    variations,
    audience: { ...form.audience, defaultVariation }
  };
}

// The editor opens with the rollout of a rollout strategy, and with an even
// split for every user otherwise.
export function initialEnrollmentRollout(
  variationIds: string[],
  strategy: FeatureRuleStrategy | undefined
): EnrollmentRolloutForm {
  if (strategy?.type === StrategyType.ROLLOUT) {
    const form = rolloutToForm(variationIds, strategy.rolloutStrategy);
    if (servedVariations(form.variations).length > 0) return form;
  }
  return {
    variations: evenSplit(variationIds),
    audience: { percentage: 100, defaultVariation: '' }
  };
}

export function toRolloutStrategy(
  form: EnrollmentRolloutForm
): EnrollmentRolloutStrategy {
  const percentage = Number(form.audience?.percentage || 0);
  return {
    variations: form.variations.map(item => ({
      variation: item.variation,
      weight: percentToWeight(item.weight)
    })),
    audience: {
      percentage,
      defaultVariation: audienceLeavesUsersOut(percentage)
        ? form.audience.defaultVariation
        : ''
    }
  };
}

// The first reason the API would reject the rollout, in the order of the form.
export function enrollmentRolloutIssue(
  form: EnrollmentRolloutForm | undefined,
  baseVariationId: string
): EnrollmentRolloutIssue | null {
  if (!form) return 'weights-sum';
  const outOfRange = form.variations.some(item => {
    const weight = Number(item.weight);
    return !Number.isFinite(weight) || weight < 0 || weight > 100;
  });
  if (outOfRange) return 'weight-range';
  const rollout = toRolloutStrategy(form);
  const total = rollout.variations.reduce((sum, item) => sum + item.weight, 0);
  if (total !== FULL_WEIGHT) return 'weights-sum';
  const served = servedVariations(rollout.variations);
  if (served.length < 2) return 'one-variation';
  const percentage = rollout.audience?.percentage ?? 0;
  const audienceEntered = String(form.audience?.percentage ?? '').trim() !== '';
  // The API reads an audience of 0 as everyone, which the editor would show
  // as nobody, so the editor takes 1 to 100.
  if (
    !audienceEntered ||
    !Number.isInteger(percentage) ||
    percentage < 1 ||
    percentage > 100
  ) {
    return 'audience-range';
  }
  if (audienceLeavesUsersOut(percentage) && !rollout.audience?.defaultVariation)
    return 'outside-variation';
  if (
    baseVariationId &&
    !served.some(item => item.variation === baseVariationId)
  ) {
    return 'baseline-unserved';
  }
  return null;
}

// The variations a waiting experiment holds on the flag: the ones it counts,
// and the one its audience serves to the users it leaves out.
export function heldVariationIds(experiment: Experiment): string[] {
  const ids = (experiment.variations ?? []).map(variation => variation.id);
  const audience = experiment.enrollment?.rolloutStrategy?.audience;
  if (
    audience &&
    audienceLeavesUsersOut(Number(audience.percentage ?? 0)) &&
    audience.defaultVariation
  ) {
    ids.push(audience.defaultVariation);
  }
  return [...new Set(ids)];
}

// Why a waiting experiment holds the variation, which decides how to free
// it: the baseline only by stopping, the outside variation by choosing
// another one for those users, a counted one also by a weight of 0%.
export function variationHoldReason(
  experiment: Experiment,
  variationId: string
): 'baseline' | 'outside' | 'served' | undefined {
  if (!heldVariationIds(experiment).includes(variationId)) return undefined;
  if (experiment.baseVariationId === variationId) return 'baseline';
  const audience = experiment.enrollment?.rolloutStrategy?.audience;
  if (
    audience &&
    audienceLeavesUsersOut(Number(audience.percentage ?? 0)) &&
    audience.defaultVariation === variationId
  ) {
    return 'outside';
  }
  return 'served';
}

// A waiting experiment cannot start on a disabled flag. Once its start time
// has passed, it starts on the first run after the flag is enabled.
export function startsWhenFlagEnabled(
  experiment: Pick<Experiment, 'status' | 'startAt'>,
  flagEnabled: boolean | undefined,
  nowSeconds: number
): boolean {
  if (experiment.status !== 'WAITING' || flagEnabled !== false) return false;
  const startAt = Number(experiment.startAt ?? 0);
  return startAt > 0 && startAt <= nowSeconds;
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

// Every rule of the flag and the default strategy can be bound: the
// experiment replaces what the strategy serves when it starts.
export function listEnrollmentRules(input: {
  rules?: FeatureRule[];
  defaultStrategy?: FeatureRuleStrategy;
}): EnrollmentRuleChoice[] {
  const rules = (input.rules ?? []).map((rule, index) => ({
    ruleId: rule.id,
    ruleIndex: index + 1,
    isDefault: false,
    strategy: rule.strategy
  }));
  return [
    ...rules,
    {
      ruleId: '',
      ruleIndex: 0,
      isDefault: true,
      strategy: input.defaultStrategy
    }
  ];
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

// The earliest pending schedule run up to the stop time, in seconds. Zero
// when no schedule runs before the stop.
export function earliestScheduleBeforeStop(
  rules: AutoOpsRule[] | undefined,
  stopAt: number
): number {
  if (!stopAt) return 0;
  let earliest = 0;
  for (const rule of rules ?? []) {
    if (rule.deleted || rule.opsType !== 'SCHEDULE') continue;
    if (rule.autoOpsStatus !== 'WAITING' && rule.autoOpsStatus !== 'RUNNING') {
      continue;
    }
    const next = nextScheduleExecution(rule);
    if (next > 0 && next <= stopAt && (earliest === 0 || next < earliest)) {
      earliest = next;
    }
  }
  return earliest;
}

export function scheduleRunsBeforeStop(
  rules: AutoOpsRule[] | undefined,
  stopAt: number
): boolean {
  return earliestScheduleBeforeStop(rules, stopAt) > 0;
}

export function experimentsInStatus(
  experiments: Experiment[] | undefined,
  status: 'WAITING' | 'RUNNING'
): Experiment[] {
  return (experiments ?? []).filter(experiment => experiment.status === status);
}

// Several experiments can hold rules of one flag when their periods do not
// overlap, so each rule looks up its own, and a running one comes before a
// later waiting one. An empty ruleId is the default strategy.
export function enrollmentExperimentForRule(
  experiments: Experiment[] | undefined,
  ruleId: string
): Experiment | undefined {
  const bound = (experiments ?? []).filter(
    experiment =>
      hasEnrollment(experiment.enrollment) &&
      experiment.enrollment.ruleId === ruleId
  );
  return (
    bound.find(experiment => experiment.status === 'RUNNING') ??
    bound.find(experiment => experiment.status === 'WAITING')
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

const CLAUSE_SENTENCE_KEYS: Record<FeatureRuleClauseOperator, string> = {
  [FeatureRuleClauseOperator.EQUALS]: 'equals',
  [FeatureRuleClauseOperator.IN]: 'equals',
  [FeatureRuleClauseOperator.NOT_EQUALS]: 'not-equals',
  [FeatureRuleClauseOperator.GREATER]: 'greater',
  [FeatureRuleClauseOperator.GREATER_OR_EQUAL]: 'greater-or-equal',
  [FeatureRuleClauseOperator.LESS]: 'less',
  [FeatureRuleClauseOperator.LESS_OR_EQUAL]: 'less-or-equal',
  [FeatureRuleClauseOperator.PARTIALLY_MATCH]: 'contains',
  [FeatureRuleClauseOperator.STARTS_WITH]: 'starts-with',
  [FeatureRuleClauseOperator.ENDS_WITH]: 'ends-with',
  [FeatureRuleClauseOperator.BEFORE]: 'before',
  [FeatureRuleClauseOperator.AFTER]: 'after',
  [FeatureRuleClauseOperator.SEGMENT]: 'segment',
  [FeatureRuleClauseOperator.FEATURE_FLAG]: 'flag'
};

// The i18n key of a clause read as a sentence. A clause matches when the
// attribute matches any of its values (none of them for NOT_EQUALS).
export function clauseSentenceKey(
  operator: FeatureRuleClauseOperator,
  valueCount: number
): string {
  const sentence = CLAUSE_SENTENCE_KEYS[operator] ?? 'equals';
  return `experiments.clause.${sentence}.${valueCount > 1 ? 'many' : 'one'}`;
}

// Milliseconds until the start or stop time that changes the status: 0 once
// that time has passed, undefined when no time-based change is pending.
export function statusChangeDelay(
  experiment: { status: string; startAt: string; stopAt: string },
  now: number = Date.now()
): number | undefined {
  const at =
    experiment.status === 'WAITING'
      ? experiment.startAt
      : experiment.status === 'RUNNING'
        ? experiment.stopAt
        : undefined;
  if (at === undefined) return undefined;
  return Math.max(0, Number(at) * 1000 - now);
}

// The earliest status change among the experiments, as statusChangeDelay
// counts it.
export function nextStatusChangeDelay(
  experiments: { status: string; startAt: string; stopAt: string }[],
  now: number = Date.now()
): number | undefined {
  let next: number | undefined;
  for (const experiment of experiments) {
    const delay = statusChangeDelay(experiment, now);
    if (delay !== undefined && (next === undefined || delay < next)) {
      next = delay;
    }
  }
  return next;
}

// Position of the variation in the flag, which picks its color.
export function variationIndex(
  variations: { id: string }[] | undefined,
  id: string
): number {
  return Math.max(
    0,
    (variations ?? []).findIndex(variation => variation.id === id)
  );
}
