// The body of an error response of the web API.
interface ApiErrorBody {
  message?: string;
  details?: { metadata?: Record<string, string | undefined> }[];
}

interface ApiError {
  response?: { data?: ApiErrorBody };
}

export interface ParsedHoldoutError {
  // The message key of the error, e.g. `HoldoutPeriodOverlap`. Undefined when
  // the response carries none.
  messageKey?: string;
  // What the error names (the other group, the flag, the segment, the limit),
  // under the names the translation of the message key interpolates. Empty for
  // a key that names nothing. Undefined when the key names something and it
  // could not be read from the message.
  values?: Record<string, string>;
  // The message of the server without its package prefix and field suffix.
  serverMessage?: string;
}

const HOLDOUT_PACKAGE_PREFIX = 'holdout:';
// A validation error ends with the field and the error type, e.g.
// `[holdout_variation_id:InvalidArgumentNotMatchFormatError]`.
const FIELD_SUFFIX = /\[[\w.]+:\w+\]$/;

// The group is written as `<name> (<id>)`. The name may hold any character,
// parentheses included, so the ID is read from the end.
const GROUP = '(?<groupName>.+) \\((?<groupId>[^()\\s]+)\\)';

// The errors that name something only in their message. The web API puts
// nothing but the message key into the metadata of a holdout error, so the
// names are read from the message text.
const NAMED: Record<string, RegExp> = {
  HoldoutPeriodOverlap: new RegExp(`^period overlaps holdout group ${GROUP}$`),
  HoldoutServingGroupExists: new RegExp(
    `^holdout group ${GROUP} is already serving$`
  ),
  HoldoutFeatureInUse: new RegExp(
    `^feature (?<featureId>\\S+) is a target of holdout group ${GROUP}$`
  ),
  HoldoutFeatureTargeted: new RegExp(
    `^feature (?<featureId>\\S+) is a target of holdout group ${GROUP}$`
  ),
  HoldoutSegmentLocked: new RegExp(
    `^segment (?<segmentId>\\S+) is referenced by serving holdout group ${GROUP}$`
  ),
  HoldoutSegmentTooLarge:
    /^segment (?<segmentId>\S+) includes more than (?<limit>\d+) users/,
  HoldoutFeatureUnavailable:
    /^feature (?<featureId>\S+) is archived or deleted$/,
  HoldoutFeatureNotServable:
    /^feature (?<featureId>\S+) is disabled and has no off variation$/,
  HoldoutVariationNotOnFeature:
    /^variation (?<variationId>\S+) is not on feature (?<featureId>\S+)$/,
  HoldoutFeatureAlreadyAdded:
    /^feature (?<featureId>\S+) is already a target of this holdout group$/
};

const stripMessage = (message?: string) => {
  if (!message) return undefined;
  const withoutPrefix = message.startsWith(HOLDOUT_PACKAGE_PREFIX)
    ? message.slice(HOLDOUT_PACKAGE_PREFIX.length)
    : message;
  return withoutPrefix.replace(FIELD_SUFFIX, '').trim() || undefined;
};

// Reads the message key of a holdout error and what the error names.
export const parseHoldoutError = (error: unknown): ParsedHoldoutError => {
  const data = (error as ApiError | undefined)?.response?.data;
  const messageKey = data?.details?.find(detail => detail?.metadata?.messageKey)
    ?.metadata?.messageKey;
  const serverMessage = stripMessage(data?.message);
  if (!messageKey) return { serverMessage };

  const pattern = NAMED[messageKey];
  if (!pattern) return { messageKey, values: {}, serverMessage };

  const groups = serverMessage
    ? pattern.exec(serverMessage)?.groups
    : undefined;
  return {
    messageKey,
    values: groups ? { ...groups } : undefined,
    serverMessage
  };
};

export const isHoldoutMessageKey = (messageKey?: string) =>
  !!messageKey && messageKey.startsWith('Holdout');

// What the page shows for a failed request.
// TRANSLATION: the text of the dashboard for the message key, with what the
// error names.
// SERVER: the message of the server, for a holdout error the dashboard has no
// text for or could not read the names of.
// GENERIC: the error is not a holdout error, or carries nothing to show.
export type HoldoutErrorMessage =
  | { type: 'TRANSLATION'; key: string; values: Record<string, string> }
  | { type: 'SERVER'; message: string }
  | { type: 'GENERIC' };

export const HOLDOUT_ERROR_TRANSLATION_PREFIX = 'holdout:errors.';

export const resolveHoldoutErrorMessage = (
  error: unknown,
  hasTranslation: (key: string) => boolean
): HoldoutErrorMessage => {
  const { messageKey, values, serverMessage } = parseHoldoutError(error);
  if (!isHoldoutMessageKey(messageKey)) return { type: 'GENERIC' };

  const key = `${HOLDOUT_ERROR_TRANSLATION_PREFIX}${messageKey}`;
  if (values && hasTranslation(key)) {
    const limit = Number(values.limit);
    return {
      type: 'TRANSLATION',
      key,
      values:
        values.limit && Number.isFinite(limit)
          ? { ...values, limit: limit.toLocaleString() }
          : values
    };
  }
  return serverMessage
    ? { type: 'SERVER', message: serverMessage }
    : { type: 'GENERIC' };
};
