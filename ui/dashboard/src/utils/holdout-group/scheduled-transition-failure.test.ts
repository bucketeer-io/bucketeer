import enHoldout from '@locales/en/holdout.json';
import jaHoldout from '@locales/ja/holdout.json';
import { describe, expect, it } from 'vitest';
import {
  HoldoutGroupScheduledTransition,
  HoldoutGroupScheduledTransitionFailure,
  HoldoutGroupScheduledTransitionFailureReason,
  HoldoutGroupStatus
} from '@types';
import {
  getHoldoutScheduledTransitionFailure,
  HoldoutScheduledTransitionFailureSummary,
  toHoldoutScheduledTransitionFailureTexts
} from './scheduled-transition-failure';

const STATUSES: HoldoutGroupStatus[] = [
  'WAITING',
  'RUNNING',
  'ANALYSIS',
  'STOPPED',
  'FORCE_STOPPED'
];

const TRANSITIONS: HoldoutGroupScheduledTransition[] = [
  'TRANSITION_UNSPECIFIED',
  'START',
  'START_ANALYSIS',
  'STOP'
];

const REASONS: HoldoutGroupScheduledTransitionFailureReason[] = [
  'INTERNAL',
  'SEGMENT_NOT_FOUND',
  'SEGMENT_UPLOADING',
  'SEGMENT_TOO_LARGE',
  'SERVING_GROUP_EXISTS',
  'PERIOD_OVERLAP',
  'TIMED_OUT'
];

const failure = (
  overrides: Partial<HoldoutGroupScheduledTransitionFailure> = {}
): HoldoutGroupScheduledTransitionFailure => ({
  transition: 'START',
  reason: 'SEGMENT_NOT_FOUND',
  firstFailedAt: '1800000000',
  lastFailedAt: '1800003600',
  count: 3,
  ...overrides
});

const summarize = (
  status: HoldoutGroupStatus,
  overrides: Partial<HoldoutGroupScheduledTransitionFailure> = {}
) =>
  getHoldoutScheduledTransitionFailure({
    status,
    lastScheduledTransitionFailure: failure(overrides)
  }) as HoldoutScheduledTransitionFailureSummary;

type Tree = { [key: string]: string | Tree };

// The text of a translation key such as `holdout:failure.title.start`.
const textOf = (tree: Tree, key: string): string | undefined => {
  const value = key
    .replace(/^holdout:/, '')
    .split('.')
    .reduce<string | Tree | undefined>(
      (node, part) =>
        node && typeof node !== 'string' ? node[part] : undefined,
      tree
    );
  return typeof value === 'string' ? value : undefined;
};

const placeholders = (text: string) =>
  [...text.matchAll(/{{(\w+)}}/g)].map(match => match[1]);

describe('getHoldoutScheduledTransitionFailure', () => {
  it('returns nothing for a group without a failure', () => {
    expect(
      getHoldoutScheduledTransitionFailure({
        status: 'WAITING',
        lastScheduledTransitionFailure: null
      })
    ).toBeUndefined();
  });

  it('returns nothing for a group of a server that does not send the field', () => {
    expect(
      getHoldoutScheduledTransitionFailure({ status: 'WAITING' })
    ).toBeUndefined();
  });

  it('says which transition failed, when and how often', () => {
    expect(summarize('WAITING')).toMatchObject({
      kind: 'START',
      reason: 'SEGMENT_NOT_FOUND',
      firstFailedAt: '1800000000',
      lastFailedAt: '1800003600',
      count: 3,
      isRetried: true,
      titleKey: 'holdout:failure.title.start',
      labelKey: 'holdout:failure.label.start',
      whenKey: 'holdout:failure.failed-repeatedly',
      reasonKey: 'holdout:failure.reason.segment-not-found'
    });
  });

  it('names the failed start of the analysis period and the failed stop', () => {
    expect(
      summarize('RUNNING', { transition: 'START_ANALYSIS', reason: 'INTERNAL' })
    ).toMatchObject({
      kind: 'START_ANALYSIS',
      titleKey: 'holdout:failure.title.start-analysis',
      labelKey: 'holdout:failure.label.start-analysis',
      retryKey: 'holdout:failure.retried',
      adviceKey: 'holdout:failure.advice.start-analysis'
    });
    expect(
      summarize('ANALYSIS', { transition: 'STOP', reason: 'TIMED_OUT' })
    ).toMatchObject({
      kind: 'STOP',
      titleKey: 'holdout:failure.title.stop',
      labelKey: 'holdout:failure.label.stop',
      retryKey: 'holdout:failure.retried',
      reasonKey: 'holdout:failure.reason.timed-out',
      adviceKey: 'holdout:failure.advice.stop'
    });
  });

  it('says a single failure without a first and a last time', () => {
    expect(summarize('WAITING', { count: 1 }).whenKey).toBe(
      'holdout:failure.failed-once'
    );
  });

  it('counts a failure at least once', () => {
    [0, -2, Number.NaN, undefined as unknown as number].forEach(count => {
      const summary = summarize('WAITING', { count });
      expect(summary.count).toBe(1);
      expect(summary.whenKey).toBe('holdout:failure.failed-once');
    });
  });

  it('says that a failed start ends in a stop when it never succeeds', () => {
    expect(summarize('WAITING').retryKey).toBe('holdout:failure.retried-start');
  });

  it('advises on a failed start by its reason', () => {
    const advice = REASONS.map(
      reason => summarize('WAITING', { reason }).adviceKey
    );
    expect(advice).toEqual([
      'holdout:failure.advice.start.internal',
      'holdout:failure.advice.start.segment-not-found',
      'holdout:failure.advice.start.segment-uploading',
      'holdout:failure.advice.start.segment-too-large',
      'holdout:failure.advice.start.serving-group-exists',
      'holdout:failure.advice.start.period-overlap',
      'holdout:failure.advice.start.timed-out'
    ]);
  });

  it('takes the failed start of a stopped group for a start that was missed', () => {
    (['STOPPED', 'FORCE_STOPPED'] as const).forEach(status =>
      expect(summarize(status)).toMatchObject({
        kind: 'START_MISSED',
        isRetried: false,
        titleKey: 'holdout:failure.title.start-missed',
        labelKey: 'holdout:failure.label.start-missed',
        retryKey: 'holdout:failure.not-retried',
        reasonKey: 'holdout:failure.reason.segment-not-found',
        adviceKey: 'holdout:failure.advice.start-missed'
      })
    );
  });

  it('does not advise to stop a group that has not started', () => {
    expect(summarize('WAITING', { transition: 'STOP' }).adviceKey).toBe(
      'holdout:failure.advice.stop-waiting'
    );
    (['RUNNING', 'ANALYSIS'] as const).forEach(status =>
      expect(summarize(status, { transition: 'STOP' }).adviceKey).toBe(
        'holdout:failure.advice.stop'
      )
    );
  });

  it('shows the text of an internal error for a reason it does not know', () => {
    const summary = summarize('WAITING', {
      reason: 'QUOTA_EXCEEDED' as HoldoutGroupScheduledTransitionFailureReason
    });
    expect(summary.reason).toBe('INTERNAL');
    expect(summary.reasonKey).toBe('holdout:failure.reason.internal');
    expect(summary.adviceKey).toBe('holdout:failure.advice.start.internal');
  });

  it('does not take a property of every object for a reason', () => {
    ['toString', 'constructor', '__proto__'].forEach(reason =>
      expect(
        summarize('WAITING', {
          reason: reason as HoldoutGroupScheduledTransitionFailureReason
        }).reasonKey
      ).toBe('holdout:failure.reason.internal')
    );
  });

  it('still shows a failure of a transition it does not know', () => {
    (
      ['TRANSITION_UNSPECIFIED', 'ARCHIVE'] as HoldoutGroupScheduledTransition[]
    ).forEach(transition =>
      expect(
        summarize('RUNNING', { transition, reason: 'TIMED_OUT' })
      ).toMatchObject({
        kind: 'UNKNOWN',
        isRetried: true,
        titleKey: 'holdout:failure.title.unknown',
        labelKey: 'holdout:failure.label.unknown',
        retryKey: 'holdout:failure.retried',
        reasonKey: 'holdout:failure.reason.timed-out',
        adviceKey: 'holdout:failure.advice.unknown'
      })
    );
  });

  it('formats the limit of the segment size', () => {
    expect(summarize('WAITING').values).toEqual({
      limit: (100000).toLocaleString()
    });
  });
});

describe('the texts of a scheduled-transition failure', () => {
  const locales: Record<string, Tree> = { en: enHoldout, ja: jaHoldout };

  // Every failure the API can return at every status, and one with a
  // transition and a reason the dashboard does not know.
  const summaries = STATUSES.flatMap(status =>
    [...TRANSITIONS, 'ARCHIVE' as HoldoutGroupScheduledTransition].flatMap(
      transition =>
        [
          ...REASONS,
          'QUOTA_EXCEEDED' as HoldoutGroupScheduledTransitionFailureReason
        ].flatMap(reason =>
          [1, 4].map(count => summarize(status, { transition, reason, count }))
        )
    )
  );

  it('has a text in both languages for every key', () => {
    Object.entries(locales).forEach(([locale, tree]) =>
      summaries.forEach(summary =>
        [
          summary.titleKey,
          summary.labelKey,
          summary.whenKey,
          summary.retryKey,
          summary.reasonKey,
          summary.adviceKey
        ].forEach(key =>
          expect({ locale, key, text: textOf(tree, key) }).toEqual({
            locale,
            key,
            text: expect.stringMatching(/\S/)
          })
        )
      )
    );
  });

  it('interpolates only what the page passes', () => {
    Object.values(locales).forEach(tree =>
      summaries.forEach(summary => {
        [summary.reasonKey, summary.adviceKey].forEach(key =>
          placeholders(textOf(tree, key) || '').forEach(name =>
            expect(summary.values).toHaveProperty(name)
          )
        );
        [summary.titleKey, summary.labelKey, summary.retryKey].forEach(key =>
          expect(placeholders(textOf(tree, key) || '')).toEqual([])
        );
        placeholders(textOf(tree, summary.whenKey) || '').forEach(name =>
          expect(['times', 'first', 'last']).toContain(name)
        );
      })
    );
  });

  // Translates as the dashboard does, from the texts of one language.
  const translator =
    (tree: Tree) =>
    (key: string, values: Record<string, string> = {}) =>
      (textOf(tree, key) ?? key).replace(
        /{{(\w+)}}/g,
        (placeholder, name) => values[name] ?? placeholder
      );
  const formatDateTime = (value: string) => `at ${value}`;

  // The page of the group and the list render these texts, and nothing
  // else about the failure.
  it('says when, what happens next, why and what can be done', () => {
    const texts = toHoldoutScheduledTransitionFailureTexts(
      summarize('WAITING', { reason: 'SEGMENT_TOO_LARGE', count: 8 }),
      translator(enHoldout),
      formatDateTime
    );
    expect(texts).toEqual({
      title: enHoldout.failure.title.start,
      label: enHoldout.failure.label.start,
      when: [
        'Failed 8 times, first on at 1800000000 and last on at 1800003600.',
        enHoldout.failure['retried-start']
      ],
      why: [
        'The user segment includes more than 100,000 users, the limit for a holdout group.'
      ],
      whatToDo: [enHoldout.failure.advice.start['segment-too-large']]
    });
  });

  it('says what happens next for every failure', () => {
    const en = translator(enHoldout);
    const next = (
      status: HoldoutGroupStatus,
      transition: HoldoutGroupScheduledTransition
    ) =>
      toHoldoutScheduledTransitionFailureTexts(
        summarize(status, { transition }),
        en,
        formatDateTime
      ).when[1];
    expect(next('WAITING', 'START')).toBe(enHoldout.failure['retried-start']);
    expect(next('STOPPED', 'START')).toBe(enHoldout.failure['not-retried']);
    expect(next('RUNNING', 'START_ANALYSIS')).toBe(enHoldout.failure.retried);
    expect(next('ANALYSIS', 'STOP')).toBe(enHoldout.failure.retried);
  });

  it('fills every placeholder in both languages', () => {
    Object.values(locales).forEach(tree =>
      summaries.forEach(summary => {
        const texts = toHoldoutScheduledTransitionFailureTexts(
          summary,
          translator(tree),
          formatDateTime
        );
        [
          texts.title,
          texts.label,
          ...texts.when,
          ...texts.why,
          ...texts.whatToDo
        ].forEach(text => {
          expect(text).toMatch(/\S/);
          expect(text).not.toMatch(/{{|}}|^holdout:/);
        });
      })
    );
  });

  it('has no text the dashboard cannot reach', () => {
    const used = new Set(
      summaries.flatMap(summary => [
        summary.titleKey,
        summary.labelKey,
        summary.whenKey,
        summary.retryKey,
        summary.reasonKey,
        summary.adviceKey
      ])
    );
    // The texts the page shows around a failure, whatever the failure is.
    const fixed = ['when', 'why', 'what-to-do', 'needs-admin'].map(
      key => `holdout:failure.${key}`
    );
    const flatten = (tree: Tree, prefix: string): string[] =>
      Object.entries(tree).flatMap(([key, value]) =>
        typeof value === 'string'
          ? [`${prefix}${key}`]
          : flatten(value, `${prefix}${key}.`)
      );
    expect(flatten(enHoldout.failure, 'holdout:failure.').sort()).toEqual(
      [...used, ...fixed].sort()
    );
  });
});
