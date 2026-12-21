import { useMemo, useState } from 'react';
import { useQueryExperimentResultDetails } from '@queries/experiment-result';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useTranslation } from 'i18n';
import { TFunction } from 'i18next';
import {
  Experiment,
  ExperimentFeatureSnapshot,
  ExperimentIteration,
  Feature,
  FeatureRule,
  FeatureRuleStrategy,
  FeatureVariation
} from '@types';
import { isPastIteration } from 'utils/experiment-iteration';
import {
  IconArrowLeft,
  IconChevronRight,
  IconSorting,
  IconSortingDown,
  IconSortingUp
} from '@icons';
import Icon from 'components/icon';
import PageLayout from 'elements/page-layout';
import Results from '../results';

const formatDate = (value?: string) => {
  if (!value || value === '0') return '—';
  return new Date(Number(value) * 1000).toLocaleDateString('ja-JP', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit'
  });
};

const endOf = (it: ExperimentIteration) =>
  it.stoppedAt && it.stoppedAt !== '0' ? it.stoppedAt : it.stopAt;

const OPERATORS: Record<string, string> = {
  EQUALS: '=',
  NOT_EQUALS: '≠',
  GREATER_OR_EQUAL: '≥',
  GREATER: '>',
  LESS_OR_EQUAL: '≤',
  LESS: '<',
  IN: 'in',
  PARTIALLY_MATCH: 'contains',
  STARTS_WITH: 'starts with',
  ENDS_WITH: 'ends with',
  BEFORE: 'before',
  AFTER: 'after',
  SEGMENT: 'in segment',
  FEATURE_FLAG: 'flag'
};

const variationName = (variations: FeatureVariation[], id: string) => {
  const v = variations.find(v => v.id === id);
  return v?.name || v?.value || id.slice(0, 8);
};

const describeStrategy = (
  t: TFunction,
  strategy: FeatureRuleStrategy | null | undefined,
  variations: FeatureVariation[]
) => {
  if (!strategy) return '—';
  if (strategy.type === 'FIXED')
    return variationName(variations, strategy.fixedStrategy?.variation);
  if (strategy.type === 'ROLLOUT') {
    const split = (strategy.rolloutStrategy?.variations ?? [])
      .map(v => `${variationName(variations, v.variation)} ${v.weight / 1000}%`)
      .join(' · ');
    const audience = strategy.rolloutStrategy?.audience;
    if (!audience || audience.percentage < 1 || audience.percentage > 99)
      return split;
    return t('table:experiment-iteration.audience-split', {
      split,
      percentage: audience.percentage,
      variation: variationName(variations, audience.defaultVariation)
    });
  }
  return strategy.type;
};

const describeRule = (rule: FeatureRule) =>
  rule.clauses
    .map(
      c =>
        `${c.attribute} ${OPERATORS[c.operator] ?? c.operator} ${c.values.join(', ')}`
    )
    .join(' & ') || 'Rule';

const describeRules = (s?: ExperimentFeatureSnapshot | null) =>
  s?.rules?.length ? s.rules.map(describeRule).join(', ') : '—';

const changesFrom = (
  t: TFunction,
  prev: ExperimentIteration | undefined,
  it: ExperimentIteration
): string[] => {
  const k = (key: string, values?: Record<string, unknown>) =>
    t(`table:experiment-iteration.${key}`, values);
  if (!prev) return [k('change-experiment-started')];
  const changes: string[] = [];
  const a = prev.featureSnapshot,
    b = it.featureSnapshot;
  if (a && b) {
    const before = new Set((a.variations ?? []).map(v => v.id)),
      after = new Set((b.variations ?? []).map(v => v.id));
    (b.variations ?? [])
      .filter(v => !before.has(v.id))
      .forEach(v =>
        changes.push(k('change-variation-added', { name: v.name || v.value }))
      );
    (a.variations ?? [])
      .filter(v => !after.has(v.id))
      .forEach(v =>
        changes.push(k('change-variation-removed', { name: v.name || v.value }))
      );
    const oldRules = new Map((a.rules ?? []).map(r => [r.id, r]));
    const newRules = new Set((b.rules ?? []).map(r => r.id));
    (b.rules ?? []).forEach(r => {
      const old = oldRules.get(r.id);
      if (!old) changes.push(k('change-rule-added', { rule: describeRule(r) }));
      else if (JSON.stringify(old.strategy) !== JSON.stringify(r.strategy))
        changes.push(
          k('change-rule-changed', {
            rule: describeRule(r),
            from: describeStrategy(t, old.strategy, a.variations),
            to: describeStrategy(t, r.strategy, b.variations)
          })
        );
    });
    (a.rules ?? [])
      .filter(r => !newRules.has(r.id))
      .forEach(r =>
        changes.push(k('change-rule-removed', { rule: describeRule(r) }))
      );
    if (JSON.stringify(a.defaultStrategy) !== JSON.stringify(b.defaultStrategy))
      changes.push(
        k('change-default-rule', {
          from: describeStrategy(t, a.defaultStrategy, a.variations),
          to: describeStrategy(t, b.defaultStrategy, b.variations)
        })
      );
  } else if (prev.featureVersion !== it.featureVersion) {
    changes.push(
      k('change-flag-version', {
        from: prev.featureVersion,
        to: it.featureVersion
      })
    );
  }
  // Clause or variation value edits are not compared field by field.
  if (a && b && !changes.length && prev.featureVersion !== it.featureVersion)
    changes.push(
      k('change-flag-version', {
        from: prev.featureVersion,
        to: it.featureVersion
      })
    );
  if (it.resetSamplingSeed) changes.push(k('change-sampling-reset'));
  return changes.length ? changes : [k('change-none')];
};

type SortKey = 'start' | 'end';
type Sort = { key: SortKey; desc: boolean } | null;

const SortHeader = ({
  label,
  sortKey,
  sort,
  onSort
}: {
  label: string;
  sortKey: SortKey;
  sort: Sort;
  onSort: (key: SortKey) => void;
}) => (
  <button
    className="flex items-center gap-x-1 uppercase"
    onClick={() => onSort(sortKey)}
  >
    {label}
    <Icon
      icon={
        sort?.key !== sortKey
          ? IconSorting
          : sort.desc
            ? IconSortingDown
            : IconSortingUp
      }
      size="xxs"
    />
  </button>
);

const Stat = ({ label, value }: { label: string; value: string }) => (
  <div className="flex-1 min-w-0 flex flex-col gap-y-2 p-4 rounded-lg bg-gray-50">
    <p className="typo-para-tiny uppercase text-gray-500">{label}</p>
    <p className="typo-para-medium text-gray-800 truncate" title={value}>
      {value}
    </p>
  </div>
);

const IterationUsers = ({
  experimentId,
  iterationId
}: {
  experimentId: string;
  iterationId: string;
}) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { data } = useQueryExperimentResultDetails({
    params: {
      experimentId,
      environmentId: currentEnvironment.id,
      iterationId
    },
    retry: false
  });
  const count = data?.experimentResult?.totalEvaluationUserCount;
  return <>{count ? Number(count).toLocaleString() : '—'}</>;
};

const IterationResults = ({
  experiment,
  iteration,
  feature
}: {
  experiment: Experiment;
  iteration: ExperimentIteration;
  feature?: Feature;
}) => {
  const { t } = useTranslation(['table']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { data, isLoading, isError } = useQueryExperimentResultDetails({
    params: {
      experimentId: experiment.id,
      environmentId: currentEnvironment.id,
      iterationId: iteration.id
    },
    retry: false
  });
  const result = data?.experimentResult;
  if (!isLoading && (isError || !result)) {
    return (
      <p className="typo-para-small text-gray-500">
        {t('experiment-iteration.results-not-calculated')}
      </p>
    );
  }
  return (
    <Results
      isLoading={isLoading}
      isErrorState={false}
      isFinished
      experiment={{
        ...experiment,
        featureVersion: iteration.featureVersion,
        enrollment: iteration.enrollment,
        variations: iteration.featureSnapshot?.variations?.length
          ? iteration.featureSnapshot.variations
          : experiment.variations
      }}
      experimentResult={result}
      feature={
        feature && iteration.featureSnapshot
          ? { ...feature, rules: iteration.featureSnapshot.rules ?? [] }
          : feature
      }
    />
  );
};

const IterationDetail = ({
  experiment,
  iterations,
  iteration,
  feature,
  onBack
}: {
  experiment: Experiment;
  iterations: ExperimentIteration[];
  iteration: ExperimentIteration;
  feature?: Feature;
  onBack: () => void;
}) => {
  const { t } = useTranslation(['table']);
  const all = iterations;
  const prev = all.find(it => it.sequence === iteration.sequence - 1);
  const next = all.find(it => it.sequence === iteration.sequence + 1);
  const nextVersion = next?.featureVersion ?? feature?.version;
  const snapshot = iteration.featureSnapshot;
  const variations = snapshot?.variations ?? experiment.variations ?? [];
  const note =
    nextVersion !== undefined &&
    Number(nextVersion) !== Number(iteration.featureVersion)
      ? t('experiment-iteration.stopped-then-updated', {
          from: iteration.featureVersion,
          to: nextVersion
        })
      : t('experiment-iteration.stopped');

  return (
    <div className="flex flex-col gap-y-4 w-full">
      <button
        className="flex items-center gap-x-2 w-fit typo-para-medium text-primary-500"
        onClick={onBack}
      >
        <Icon icon={IconArrowLeft} size="sm" color="primary-500" />
        {t('experiment-iteration.all-iterations')}
      </button>
      <div className="flex flex-col gap-y-5 p-6 bg-white rounded-lg shadow-card">
        <div className="flex items-center justify-between gap-x-4">
          <div className="flex items-baseline gap-x-3">
            <p className="typo-head-bold-medium text-gray-800">
              {t('experiment-iteration.iteration', {
                sequence: iteration.sequence
              })}
            </p>
            <p className="typo-para-small text-gray-500">
              {formatDate(iteration.startAt)} – {formatDate(endOf(iteration))}
            </p>
          </div>
          <p className="typo-para-small text-gray-500">{note}</p>
        </div>
        <div className="flex gap-x-3">
          <Stat
            label={t('experiment-iteration.flag-version')}
            value={`v${iteration.featureVersion}`}
          />
          <Stat
            label={t('experiment-iteration.default-rule')}
            value={describeStrategy(t, snapshot?.defaultStrategy, variations)}
          />
          <Stat
            label={t('experiment-iteration.targeting-rules')}
            value={describeRules(snapshot)}
          />
          <Stat
            label={t('experiment-iteration.random-sampling')}
            value={t(
              iteration.resetSamplingSeed
                ? 'experiment-iteration.sampling-reset'
                : 'experiment-iteration.sampling-kept'
            )}
          />
        </div>
        <div className="flex flex-wrap items-center gap-2 typo-para-small">
          <p className="text-gray-500 mr-1">
            {t('experiment-iteration.changes-from-previous')}
          </p>
          {changesFrom(t, prev, iteration).map(c => (
            <span
              key={c}
              className="px-3 py-1 rounded bg-gray-100 text-gray-700"
            >
              {c}
            </span>
          ))}
        </div>
        <div className="border-t border-gray-200" />
        <IterationResults
          experiment={experiment}
          iteration={iteration}
          feature={feature}
        />
        <p className="typo-para-tiny text-gray-500">
          {t('experiment-iteration.counts-note', {
            version: iteration.featureVersion
          })}
        </p>
      </div>
    </div>
  );
};

const ExperimentIterations = ({
  experiment,
  feature,
  iterations: data,
  isLoading,
  isError,
  onRetry
}: {
  experiment: Experiment;
  feature?: Feature;
  iterations?: ExperimentIteration[];
  isLoading: boolean;
  isError: boolean;
  onRetry: () => void;
}) => {
  const { t } = useTranslation(['table']);
  const iterations = useMemo(() => data ?? [], [data]);
  const [sort, setSort] = useState<Sort>(null);
  const [selectedId, setSelectedId] = useState<string>();

  const past = useMemo(() => {
    const list = iterations.filter(isPastIteration);
    const value = (it: ExperimentIteration) =>
      Number(sort?.key === 'end' ? endOf(it) : it.startAt);
    return sort
      ? [...list].sort((a, b) =>
          sort.desc ? value(b) - value(a) : value(a) - value(b)
        )
      : [...list].sort((a, b) => b.sequence - a.sequence);
  }, [iterations, sort]);

  const selected = past.find(it => it.id === selectedId);
  if (selected)
    return (
      <IterationDetail
        experiment={experiment}
        iterations={iterations}
        iteration={selected}
        feature={feature}
        onBack={() => setSelectedId(undefined)}
      />
    );

  if (isLoading) return <PageLayout.LoadingState />;
  if (isError) return <PageLayout.ErrorState onRetry={onRetry} />;

  const onSort = (key: SortKey) =>
    setSort(s =>
      s?.key === key
        ? s.desc
          ? { key, desc: false }
          : null
        : { key, desc: true }
    );

  return (
    <div className="w-full bg-white rounded-lg shadow-card typo-para-medium">
      <table className="w-full">
        <thead className="typo-para-small text-gray-500 text-left uppercase">
          <tr>
            <th className="px-6 py-4 font-normal">
              {t('experiment-iteration.iteration-column')}
            </th>
            <th className="px-4 py-4 font-normal">
              <SortHeader
                label={t('experiment-iteration.start')}
                sortKey="start"
                sort={sort}
                onSort={onSort}
              />
            </th>
            <th className="px-4 py-4 font-normal">
              <SortHeader
                label={t('experiment-iteration.end')}
                sortKey="end"
                sort={sort}
                onSort={onSort}
              />
            </th>
            <th className="px-4 py-4 font-normal">
              {t('experiment-iteration.flag-version')}
            </th>
            <th className="px-4 py-4 font-normal">
              {t('experiment-iteration.change-that-started')}
            </th>
            <th className="px-4 py-4 font-normal">
              {t('experiment-iteration.users')}
            </th>
            <th className="w-12" />
          </tr>
        </thead>
        <tbody>
          {past.map(it => {
            const prev = iterations.find(p => p.sequence === it.sequence - 1);
            return (
              <tr
                key={it.id}
                onClick={() => setSelectedId(it.id)}
                className="cursor-pointer border-t border-gray-200 hover:bg-gray-50 text-gray-700"
              >
                <td className="px-6 py-5 typo-head-bold-small text-gray-800">
                  <button
                    type="button"
                    onClick={e => {
                      e.stopPropagation();
                      setSelectedId(it.id);
                    }}
                    className="hover:underline"
                  >
                    {t('experiment-iteration.iteration', {
                      sequence: it.sequence
                    })}
                  </button>
                </td>
                <td className="px-4 py-5">{formatDate(it.startAt)}</td>
                <td className="px-4 py-5">{formatDate(endOf(it))}</td>
                <td className="px-4 py-5">v{it.featureVersion}</td>
                <td className="px-4 py-5">
                  {changesFrom(t, prev, it).join(', ')}
                </td>
                <td className="px-4 py-5">
                  <IterationUsers
                    experimentId={experiment.id}
                    iterationId={it.id}
                  />
                </td>
                <td className="pr-6">
                  <Icon icon={IconChevronRight} size="sm" color="gray-500" />
                </td>
              </tr>
            );
          })}
          {!past.length && (
            <tr>
              <td colSpan={7} className="px-6 py-8 text-center text-gray-500">
                {t('experiment-iteration.no-past-iterations')}
              </td>
            </tr>
          )}
        </tbody>
      </table>
    </div>
  );
};

export default ExperimentIterations;
