/**
 * Single source of truth for cross-entity cache invalidation.
 *
 * Every successful non-GET response that goes through the shared `axiosClient`
 * is matched against this table by the response interceptor in
 * `axios-client.ts`, and every matching query key is invalidated on the shared
 * `queryClient`.
 *
 * Adding a new mutating endpoint or a new cross-entity dependency only
 * requires editing this file.
 *
 * Notes:
 * - Keys are the literal strings used as the first element of `queryKey`
 *   tuples in `src/@queries/*.ts`. Adding a new query module means the new key
 *   should be referenced here for any endpoint that mutates data it depends
 *   on.
 * - `audit-logs` is listed for almost every mutation because the audit log
 *   is a global feed of every change; under-invalidating leads to stale audit
 *   log views.
 */
export type HttpMethod = 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE';

export type CacheInvalidationRule = {
  match: RegExp;
  methods?: readonly HttpMethod[];
  keys: readonly string[];
};

export const URL_TO_KEYS: readonly CacheInvalidationRule[] = [
  // Feature flags (create / update / clone / bulk_clone). The coverage report
  // of a holdout group lists the flags created during its period that are
  // not archived, with whether each is enabled, so a flag write changes it.
  // The environment switcher on the flag details page lists the environments
  // where the flag exists with whether it is enabled and archived in each, so
  // a flag write or a clone changes it too.
  {
    match: /\/v1\/feature(\/clone|\/bulk_clone)?(\?|$)/,
    keys: [
      'features',
      'feature-details',
      'feature-environments',
      'holdout-group-coverage-report',
      'experiments',
      'experiment-details',
      'evaluation-timeseries',
      'auto-ops-rules',
      'auto-ops-count',
      'rollouts',
      'triggers',
      'scheduled-flag-changes-query-key',
      'scheduled-flag-change-query-key',
      'scheduled-flag-change-summary-query-key',
      'schedule-flags-query-key',
      'tags',
      'user-segments',
      'segment-details',
      'code-refs',
      'histories',
      'audit-logs'
    ]
  },

  // Scheduled flag change (create / update / delete / execute)
  {
    match: /\/v1\/scheduled_flag_change(\/execute)?(\?|$)/,
    keys: [
      'scheduled-flag-changes-query-key',
      'scheduled-flag-change-query-key',
      'scheduled-flag-change-summary-query-key',
      'features',
      'feature-details',
      'evaluation-timeseries',
      'histories',
      'audit-logs'
    ]
  },

  // Executing a scheduled flag change or a step of a progressive rollout
  // writes the flag: a scheduled change can rename, enable, disable or
  // archive it, and the first step of a rollout enables it. The coverage
  // report of a holdout group shows the flag as it is now, so it goes stale
  // with the flag. Creating, changing or deleting the schedule or the
  // rollout writes no flag. The environment switcher on the flag details
  // page shows whether the flag is enabled and archived, so it goes stale the
  // same way.
  {
    match: /\/v1\/(scheduled_flag_change|progressive_rollout)\/execute(\?|$)/,
    keys: ['holdout-group-coverage-report', 'feature-environments']
  },

  // Legacy schedule flag (create / update / delete)
  {
    match: /\/v1\/schedule_flag(\?|$)/,
    keys: [
      'schedule-flags-query-key',
      'features',
      'feature-details',
      'evaluation-timeseries',
      'histories',
      'audit-logs'
    ]
  },

  // Goals
  {
    match: /\/v1\/goal(\?|$)/,
    keys: [
      'goals',
      'goal-details',
      'experiments',
      'experiment-details',
      'experiment-result-details',
      'histories',
      'audit-logs'
    ]
  },

  // Experiment iterations. A start can reset the sampling seed or write the
  // rollout onto the flag.
  {
    match: /\/v1\/experiment\/iteration\/(start|stop)(\?|$)/,
    keys: [
      'experiments',
      'experiment-details',
      'experiment-iterations',
      'experiment-result-details',
      'features',
      'feature-details',
      'histories',
      'audit-logs'
    ]
  },

  // Experiments
  {
    match: /\/v1\/experiment(\?|$)/,
    keys: [
      'experiments',
      'experiment-details',
      'experiment-iterations',
      'experiment-result-details',
      'evaluation-timeseries',
      'features',
      'feature-details',
      'histories',
      'audit-logs'
    ]
  },

  // Holdout groups (create / update / delete / start / start analysis / stop /
  // archive / add and remove target flags). A transition creates or closes
  // the experiments that measure the group, a target flag is served by the
  // group, and the segment of a serving group is locked, so those caches go
  // stale with the group. The coverage report follows the period and the
  // target flags of the group.
  {
    match:
      /\/v1\/holdout_group(\/(start|start_analysis|stop|archive|features|remove_features))?(\?|$)/,
    keys: [
      'holdout-groups',
      'holdout-group-details',
      'holdout-group-coverage-report',
      'experiments',
      'experiment-details',
      'experiment-result-details',
      'goals',
      'goal-details',
      'features',
      'feature-details',
      'user-segments',
      'segment-details',
      'histories',
      'audit-logs'
    ]
  },

  // Coverage report of a holdout group (dismiss / restore an entry). Neither
  // changes the group, so the group caches are left alone.
  {
    match: /\/v1\/holdout_group\/coverage_report\/(dismiss|restore)(\?|$)/,
    keys: ['holdout-group-coverage-report', 'histories', 'audit-logs']
  },

  // User segments
  {
    match: /\/v1\/segment(\?|$)/,
    keys: [
      'user-segments',
      'segment-details',
      'features',
      'feature-details',
      'histories',
      'audit-logs'
    ]
  },
  {
    match: /\/v1\/segment_users\//,
    keys: [
      'user-segments',
      'segment-details',
      'user-attribute-keys',
      'histories',
      'audit-logs'
    ]
  },

  // Auto-ops rules (create / update / delete / stop)
  {
    match: /\/v1\/auto_ops_rule(\/stop)?(\?|$)/,
    keys: [
      'auto-ops-rules',
      'auto-ops-count',
      'features',
      'feature-details',
      'evaluation-timeseries',
      'histories',
      'audit-logs'
    ]
  },

  // Progressive rollouts (create / stop / execute / delete)
  {
    match: /\/v1\/progressive_rollout(\/stop|\/execute)?(\?|$)/,
    keys: [
      'rollouts',
      'features',
      'feature-details',
      'evaluation-timeseries',
      'auto-ops-count',
      'histories',
      'audit-logs'
    ]
  },

  // Triggers
  {
    match: /\/v1\/flag_trigger(\?|$)/,
    keys: ['triggers', 'features', 'feature-details', 'histories', 'audit-logs']
  },

  // Tags
  {
    match: /\/v1\/tag(\?|$)/,
    keys: ['tags', 'features', 'feature-details', 'audit-logs']
  },

  // Notification subscriptions
  {
    match: /\/v1\/subscription(\?|$)/,
    keys: ['notifications', 'notification-details', 'audit-logs']
  },

  // Pushes
  {
    match: /\/v1\/push(\?|$)/,
    keys: ['pushes', 'push-details', 'audit-logs']
  },

  // Environments (create / update / archive / unarchive all hit these endpoints)
  {
    match: /\/v1\/environment\/(create|update)_environment/,
    keys: [
      'environments',
      'environment-details',
      'environments-multiple-ids',
      'projects',
      'project-details',
      'organizations',
      'organization-details',
      'accounts',
      'api-keys',
      'histories',
      'audit-logs'
    ]
  },

  // Projects
  {
    match: /\/v1\/environment\/(create|update)_project/,
    keys: [
      'projects',
      'project-details',
      'environments',
      'environment-details',
      'organizations',
      'organization-details',
      'accounts',
      'audit-logs'
    ]
  },

  // Organizations (incl. archive / unarchive / demo)
  {
    match: /\/v1\/environment\/(create|update|archive|unarchive)_organization/,
    keys: [
      'organizations',
      'organization-details',
      'projects',
      'project-details',
      'accounts',
      'audit-logs'
    ]
  },
  {
    match: /\/v1\/environment\/create_demo_organization/,
    keys: [
      'organizations',
      'organization-details',
      'projects',
      'project-details',
      'accounts',
      'audit-logs'
    ]
  },

  // Accounts (create / update / enable / disable / delete)
  {
    match: /\/v1\/account\/(create|update|enable|disable|delete)_account/,
    keys: ['accounts', 'teams', 'audit-logs']
  },

  // API keys
  {
    match: /\/v1\/account\/(create|update)_api_key/,
    keys: ['api-keys', 'api-keys-details', 'audit-logs']
  },

  // Teams
  {
    match: /\/v1\/team(\?|$)/,
    keys: ['teams', 'accounts', 'audit-logs']
  },

  // Notification center draft (create / update)
  {
    match: /\/v1\/admin_notification(\?|$)/,
    methods: ['POST', 'PATCH'],
    keys: ['notification', 'notification-drafts', 'audit-logs']
  },

  {
    match: /\/v1\/admin_notification(\?|$)/,
    methods: ['DELETE'],
    keys: [
      'notification',
      'notification-drafts',
      'notification-feed',
      'notification-unread-count',
      'audit-logs'
    ]
  },

  // Notification center publish — the notification leaves the drafts list
  // and becomes visible in every user's unread feed.
  {
    match: /\/v1\/admin_notification\/publish(\?|$)/,
    keys: [
      'notification',
      'notification-drafts',
      'notification-feed',
      'notification-unread-count',
      'audit-logs'
    ]
  },

  // Notification center read-state (mark as read / mark all as read)
  {
    match: /\/v1\/notifications\/mark_(all_)?as_read(\?|$)/,
    keys: ['notification-feed', 'notification-unread-count', 'notification']
  }
];

/**
 * Resolve the union of query keys to invalidate for a given request URL and
 * HTTP method. `method` is optional so existing callers/tests that only care
 * about the URL shape keep working; rules with a `methods` restriction are
 * simply skipped when no method is supplied.
 * Returns an empty array when no rule matches (e.g. read-only endpoints,
 * auth/exchange flows, AI chat suggestions, etc.).
 */
export const resolveInvalidationKeys = (
  url: string,
  method?: HttpMethod
): string[] => {
  const keys = new Set<string>();
  for (const { match, methods, keys: ruleKeys } of URL_TO_KEYS) {
    if (!match.test(url)) continue;
    if (methods && (!method || !methods.includes(method))) continue;
    ruleKeys.forEach(key => keys.add(key));
  }
  return Array.from(keys);
};
