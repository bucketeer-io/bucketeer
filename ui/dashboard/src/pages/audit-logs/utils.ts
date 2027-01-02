import { PAGE_PATH_HOLDOUTS } from 'constants/routing';
import {
  AuditLog,
  AuditLogEditor,
  DomainEventEntityType,
  DomainEventType
} from '@types';

export const getActionText = (
  type: DomainEventType,
  isLanguageJapanese: boolean
) => {
  if (type.endsWith('_APPLIED_NOW')) {
    return isLanguageJapanese ? '即時適用' : 'applied';
  }
  switch (type.split('_').at(-1)) {
    case 'CREATED':
      return isLanguageJapanese ? '作成' : 'created';
    case 'DELETED':
      return isLanguageJapanese ? '削除' : 'deleted';
    case 'CLONED':
      return isLanguageJapanese ? '複製' : 'cloned';
    case 'ARCHIVED':
      return isLanguageJapanese ? 'アーカイブ' : 'archived';
    case 'UNARCHIVED':
      return isLanguageJapanese ? 'アンアーカイブ' : 'unarchived';
    case 'ENABLED':
      return isLanguageJapanese ? '有効' : 'enabled';
    case 'DISABLED':
      return isLanguageJapanese ? '無効' : 'disabled';
    case 'STARTED':
      return isLanguageJapanese ? '開始' : 'started';
    case 'STOPPED':
      return isLanguageJapanese ? '停止' : 'stopped';
    case 'CANCELLED':
      return isLanguageJapanese ? 'キャンセル' : 'cancelled';
    case 'EXECUTED':
      return isLanguageJapanese ? '実行' : 'executed';
    case 'FAILED':
      return isLanguageJapanese ? '失敗' : 'failed';
    case 'SKIPPED':
      return isLanguageJapanese ? 'スキップ' : 'skipped';
    case 'UPDATED':
    default:
      return isLanguageJapanese ? '更新' : 'updated';
  }
};

// The holdout group events whose title cannot be said as "<action> the
// holdout group <name>": each has a sentence of its own in the table locale.
// The coverage events carry a dismissal and not the group, so their sentence
// names the flag of the entry.
const HOLDOUT_GROUP_TITLE_KEYS: Partial<Record<DomainEventType, string>> = {
  HOLDOUT_GROUP_FEATURE_ADDED: 'table:audit-log-title-holdout-feature-added',
  HOLDOUT_GROUP_FEATURE_REMOVED:
    'table:audit-log-title-holdout-feature-removed',
  HOLDOUT_GROUP_ANALYSIS_STARTED:
    'table:audit-log-title-holdout-analysis-started',
  HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED:
    'table:audit-log-title-holdout-coverage-entry-dismissed',
  HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED:
    'table:audit-log-title-holdout-coverage-entry-restored'
};

const isHoldoutGroupCoverageEvent = (
  type: DomainEventType,
  entityType: DomainEventEntityType
) =>
  entityType === 'HOLDOUT_GROUP' &&
  (type === 'HOLDOUT_GROUP_COVERAGE_ENTRY_DISMISSED' ||
    type === 'HOLDOUT_GROUP_COVERAGE_ENTRY_RESTORED');

const SCHEDULED_FLAG_CHANGE_TITLE_KEYS: Partial<
  Record<DomainEventType, string>
> = {
  SCHEDULED_FLAG_CHANGE_FAILED:
    'table:audit-log-title-scheduled-flag-change-failed',
  SCHEDULED_FLAG_CHANGE_APPLIED_NOW:
    'table:audit-log-title-scheduled-flag-change-applied-now'
};

// The translation key of the title of an audit log. Adding a flag to a
// holdout group and removing one are also recorded on the flag, with the same
// type and the entity type FEATURE; those keep the common title.
export const getAuditLogTitleKey = (
  type: DomainEventType,
  entityType: DomainEventEntityType,
  isHaveEntityData: boolean
) => {
  if (!isHaveEntityData) return 'table:audit-log-title-no-entity';
  if (entityType === 'HOLDOUT_GROUP') {
    return HOLDOUT_GROUP_TITLE_KEYS[type] ?? 'table:audit-log-title';
  }
  if (entityType === 'SCHEDULED_FLAG_CHANGE') {
    return SCHEDULED_FLAG_CHANGE_TITLE_KEYS[type] ?? 'table:audit-log-title';
  }
  return 'table:audit-log-title';
};

// The entity data of an audit log, parsed. It is the JSON of the entity as
// the backend stored it, so its fields are in snake case.
type ParsedEntityData = {
  id?: string;
  name?: string;
  feature_name?: string;
  feature_id?: string;
  holdout_group_id?: string;
} | null;

// The ID the title of an audit log links to. The entity data of a coverage
// event of a holdout group is a dismissal, which has the ID of the group as
// `holdout_group_id` and no `id`. A scheduled flag change links to its flag,
// so its target ID is `feature_id` rather than the schedule's own `id`.
export const resolveAuditLogEntityId = (
  auditLog: Pick<AuditLog, 'entityId'> &
    Partial<Pick<AuditLog, 'entityType' | 'event'>>,
  parsedEntityData: ParsedEntityData
): string | undefined => {
  if (auditLog.entityType === 'SCHEDULED_FLAG_CHANGE') {
    const eventFeatureId =
      typeof auditLog.event?.featureId === 'string'
        ? auditLog.event.featureId
        : '';
    return parsedEntityData?.feature_id || eventFeatureId || undefined;
  }
  return (
    parsedEntityData?.id ||
    parsedEntityData?.holdout_group_id ||
    auditLog.entityId ||
    undefined
  );
};

// The name the title of an audit log shows as its link. A coverage event of a
// holdout group has no name of the group, so it shows the ID of the flag of
// the entry. A scheduled flag change snapshot has `feature_id` and no `name`,
// while the domain event carries `featureName`.
export const resolveAuditLogEntityName = (
  auditLog: Pick<AuditLog, 'type' | 'entityType'> &
    Partial<Pick<AuditLog, 'event'>>,
  parsedEntityData: ParsedEntityData
): string => {
  if (isHoldoutGroupCoverageEvent(auditLog.type, auditLog.entityType)) {
    return parsedEntityData?.feature_id || '';
  }
  if (auditLog.entityType === 'SCHEDULED_FLAG_CHANGE') {
    const eventFeatureName =
      typeof auditLog.event?.featureName === 'string'
        ? auditLog.event.featureName
        : '';
    const eventFeatureId =
      typeof auditLog.event?.featureId === 'string'
        ? auditLog.event.featureId
        : '';
    return (
      parsedEntityData?.feature_name ||
      eventFeatureName ||
      parsedEntityData?.feature_id ||
      eventFeatureId ||
      ''
    );
  }
  return parsedEntityData?.name || parsedEntityData?.feature_name || '';
};

// The highlighted JSON is inserted into the DOM as HTML (element text inside
// the <span> wrappers added below), so the characters that would otherwise be
// parsed as markup or character references must be escaped before the
// highlighting regexes run. Quotes are left as-is: they are inert in text
// content and the highlighting regexes rely on them to find JSON strings.
const escapeHTML = (text: string) =>
  text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

export const convertJSONToRender = (json: string | null) => {
  if (!json) return null;
  if (typeof json != 'string') {
    json = JSON.stringify(json, null, 4);
  }
  json = escapeHTML(json)
    .replace(
      /("(\\u[\da-fA-F]{4}|\\[^u]|[^\\"])*"(?=\s*:))/g,
      '<span style="color: #e439ac">$1</span>'
    )
    .replace(
      /(:\s*)("(\\u[\da-fA-F]{4}|\\[^u]|[^\\"])*")/g,
      '$1<span style="color: #40BF42">$2</span>'
    )
    .replace(/(:\s*)(\d+)/g, '$1<span style="color: #64748B">$2</span>'); // numeric values
  return json;
};

export const formatJSONWithIndent = (json: string) => {
  try {
    const parsedJSON = JSON.parse(json) || {};
    return JSON.stringify(parsedJSON, null, 4);
  } catch {
    return null;
  }
};

export const truncNumber = (num: number) => Math.trunc(num);

export const getPathName = (
  id: string | undefined,
  entityType: DomainEventEntityType,
  type?: DomainEventType
) => {
  if (!id) return null;
  switch (entityType) {
    case 'HOLDOUT_GROUP':
      // The last segment is a tab of the page of the group
      // (HOLDOUT_GROUP_DETAILS_TABS). A coverage event leads to the tab that
      // lists the entry, every other event to the default tab.
      return type && isHoldoutGroupCoverageEvent(type, entityType)
        ? `${PAGE_PATH_HOLDOUTS}/${id}/coverage-report`
        : `${PAGE_PATH_HOLDOUTS}/${id}/overview`;
    case 'APIKEY':
      return '/api-keys';
    case 'PROGRESSIVE_ROLLOUT':
    case 'AUTOOPS_RULE':
      return `/features/${id}/operations`;
    case 'FEATURE':
    case 'SCHEDULED_FLAG_CHANGE':
      return `/features/${id}/targeting`;
    case 'ADMIN_ACCOUNT':
    case 'ACCOUNT':
      return '/members';
    case 'FLAG_TRIGGER':
      return `/features/${id}/trigger`;
    case 'GOAL':
      return `/goals/${id}`;
    case 'PROJECT':
      return `/projects/${id}`;
    case 'ORGANIZATION':
      return `/organizations/${id}`;
    case 'PUSH':
      return `/pushes`;
    case 'EXPERIMENT':
      return `/experiments/${id}/results`;
    case 'SEGMENT':
      return '/segments';
    default:
      return null;
  }
};

type EditorAvatar = Pick<AuditLogEditor, 'avatarImage' | 'avatarFileType'>;

// The list API sends each editor's avatar on their first row only, so copy it to their other rows.
export const fillEditorAvatars = (auditLogs: AuditLog[]): AuditLog[] => {
  const avatars = new Map<string, EditorAvatar>();
  auditLogs.forEach(({ editor }) => {
    if (editor?.avatarImage && !avatars.has(editor.email)) {
      avatars.set(editor.email, {
        avatarImage: editor.avatarImage,
        avatarFileType: editor.avatarFileType
      });
    }
  });
  if (!avatars.size) return auditLogs;
  return auditLogs.map(item => {
    const avatar =
      item.editor && !item.editor.avatarImage
        ? avatars.get(item.editor.email)
        : undefined;
    return avatar ? { ...item, editor: { ...item.editor, ...avatar } } : item;
  });
};
