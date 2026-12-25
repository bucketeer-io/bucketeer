import { useCallback, useEffect, useMemo, useState } from 'react';
import { IconLaunchOutlined } from 'react-icons-material-design';
import { Link } from 'react-router';
import { apiKeysFetcher } from '@api/api-key';
import { useQueryEnvironments } from '@queries/environments';
import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'i18n';
import { Account, APIKey, Environment } from '@types';
import { cn } from 'utils/style';
import Icon from 'components/icon';
import InfoMessage from 'components/info-message';
import { RadioGroup, RadioGroupItem } from 'components/radio';
import Spinner from 'components/spinner';
import FeatureFlagStatus from 'elements/feature-flag-status';
import {
  APIKeyDisableReport,
  APIKeyDisableTarget,
  DEFAULT_MEMBER_API_KEY_ACTION,
  fetchAllMaintainerAPIKeys,
  getAPIKeyPageUrl,
  getAPIKeyRoleLabelKey,
  getAPIKeysToDisable,
  isAPIKeyDisabled,
  MemberAccountChangeResult,
  MemberAPIKeyAction,
  reconcileDisabledIds,
  resolveAPIKeyEnvironmentId,
  UnresolvedEnvironmentError
} from '../../utils';

// The first element is 'api-keys' so that updating a key refreshes this list
// through the shared cache invalidation map.
export const MEMBER_API_KEYS_QUERY_KEY = 'api-keys';

// useMemberAPIKeys loads every API key the member maintains in their
// organization, and the organization environments used to resolve the
// environment id each key update needs. The key list is refetched every time
// the modal opens, and is paused while keys are being updated so that each
// update does not refetch the whole list; it is refetched once afterwards.
export const useMemberAPIKeys = (member: Account, paused = false) => {
  const organizationId = member.organizationId;
  const maintainerEmail = member.email;

  const apiKeysQuery = useQuery({
    queryKey: [
      MEMBER_API_KEYS_QUERY_KEY,
      'maintainer',
      organizationId,
      maintainerEmail
    ],
    queryFn: () =>
      fetchAllMaintainerAPIKeys(apiKeysFetcher, {
        organizationId,
        maintainerEmail
      }),
    enabled: !!organizationId && !!maintainerEmail && !paused,
    staleTime: 0,
    refetchOnMount: 'always'
  });

  const apiKeys = apiKeysQuery.data ?? [];
  const hasAPIKeys = apiKeys.length > 0;

  const environmentsQuery = useQueryEnvironments({
    params: { cursor: '0', organizationId },
    enabled: !!organizationId && hasAPIKeys
  });

  return {
    apiKeys,
    environments: environmentsQuery.data?.environments ?? [],
    isLoading:
      apiKeysQuery.isLoading || (hasAPIKeys && environmentsQuery.isLoading),
    // isFetching stays true while cached keys are being refreshed, so the
    // admin cannot confirm with a list that may miss newly created keys.
    isFetching: apiKeysQuery.isFetching,
    // keysUpdatedAt is when the key list was last fetched successfully.
    keysUpdatedAt: apiKeysQuery.dataUpdatedAt,
    isError: apiKeysQuery.isError || (hasAPIKeys && environmentsQuery.isError)
  };
};

// useMemberAPIKeyChoices keeps the Keep or Disable choice per key and the
// result of the last attempt. Keys disabled by an earlier attempt are
// remembered so that a retry only updates keys that are still enabled, until
// the key list is fetched again and the server state takes over.
export const useMemberAPIKeyChoices = (
  member: Account,
  result?: MemberAccountChangeResult,
  paused = false
) => {
  const {
    apiKeys,
    environments,
    isLoading,
    isFetching,
    keysUpdatedAt,
    isError
  } = useMemberAPIKeys(member, paused);
  const [actions, setActions] = useState<Record<string, MemberAPIKeyAction>>(
    {}
  );
  const [recorded, setRecorded] = useState<{
    ids: ReadonlySet<string>;
    at: number;
  }>({ ids: new Set(), at: 0 });

  useEffect(() => {
    if (result?.report.disabled.length) {
      setRecorded({
        ids: new Set(result.report.disabled.map(item => item.id)),
        at: Date.now()
      });
    }
  }, [result]);

  const disabledIds = useMemo(
    () => reconcileDisabledIds(recorded.ids, recorded.at, keysUpdatedAt),
    [recorded, keysUpdatedAt]
  );

  const onChangeAction = useCallback(
    (id: string, action: MemberAPIKeyAction) =>
      setActions(prev => ({ ...prev, [id]: action })),
    []
  );

  const getTargets = useCallback(
    (): APIKeyDisableTarget[] =>
      getAPIKeysToDisable(apiKeys, actions, environments, disabledIds),
    [apiKeys, actions, environments, disabledIds]
  );

  return {
    apiKeys,
    environments,
    isLoading,
    isFetching,
    isError,
    hasAPIKeys: apiKeys.length > 0,
    actions,
    disabledIds,
    report: result?.report,
    onChangeAction,
    getTargets
  };
};

type MemberAPIKeysTableProps = {
  apiKeys: APIKey[];
  environments: Pick<Environment, 'id' | 'name' | 'urlCode'>[];
  actions: Record<string, MemberAPIKeyAction>;
  disabledIds: ReadonlySet<string>;
  report?: APIKeyDisableReport;
  disabled?: boolean;
  onChangeAction: (id: string, action: MemberAPIKeyAction) => void;
};

// MemberAPIKeysTable lists the API keys a member maintains, with a choice per
// key to keep it or disable it before the member is disabled or deleted.
export const MemberAPIKeysTable = ({
  apiKeys,
  environments,
  actions,
  disabledIds,
  report,
  disabled,
  onChangeAction
}: MemberAPIKeysTableProps) => {
  const { t } = useTranslation(['table', 'common', 'form']);

  const failures = useMemo(
    () => new Map(report?.failed.map(item => [item.apiKey.id, item.error])),
    [report]
  );

  return (
    <div className="flex flex-col w-full gap-y-4">
      <InfoMessage
        typeOfIcon="warning"
        isToggleable={false}
        title={t('table:members.api-keys-warning-title', {
          count: apiKeys.length
        })}
        description={
          <p className="typo-para-small text-gray-700">
            {t('table:members.api-keys-warning-desc')}
          </p>
        }
      />
      {report && report.failed.length > 0 && (
        <div className="flex flex-col w-full gap-y-1 rounded border-l-4 border-accent-red-500 bg-accent-red-50 p-4 typo-para-small text-accent-red-500">
          <p>
            {t('table:members.api-keys-failed', {
              count: report.failed.length
            })}
          </p>
          {report.disabled.length > 0 && (
            <p>
              {t('table:members.api-keys-partially-disabled', {
                count: report.disabled.length
              })}
            </p>
          )}
        </div>
      )}
      <div className="w-full max-h-[320px] overflow-auto">
        <table className="w-full typo-para-small text-gray-700">
          <thead>
            <tr className="text-left text-gray-500 border-b border-gray-200">
              <th className="py-2 pr-2 font-normal">{t('common:name')}</th>
              <th className="py-2 pr-2 font-normal">{t('common:role')}</th>
              <th className="py-2 pr-2 font-normal">
                {t('common:environment')}
              </th>
              <th className="py-2 pr-2 font-normal">{t('common:status')}</th>
              <th className="py-2 font-normal">
                {t('table:members.api-key-action')}
              </th>
            </tr>
          </thead>
          <tbody>
            {apiKeys.map(apiKey => {
              const isKeyDisabled = isAPIKeyDisabled(apiKey, disabledIds);
              const pageUrl = getAPIKeyPageUrl(apiKey, environments);
              const isUnresolved =
                !isKeyDisabled &&
                !resolveAPIKeyEnvironmentId(apiKey, environments);
              const error = failures.get(apiKey.id);
              const action =
                actions[apiKey.id] ?? DEFAULT_MEMBER_API_KEY_ACTION;
              return (
                <tr
                  key={apiKey.id}
                  className="border-b border-gray-200 align-top"
                >
                  <td className="py-2 pr-2 break-all">
                    {pageUrl ? (
                      <Link
                        to={pageUrl}
                        target="_blank"
                        rel="noopener noreferrer"
                        className="inline-flex items-center gap-x-1 text-primary-500 hover:underline"
                      >
                        <span>{apiKey.name}</span>
                        <Icon icon={IconLaunchOutlined} size="xs" />
                      </Link>
                    ) : (
                      <p>{apiKey.name}</p>
                    )}
                    {(isUnresolved ||
                      error instanceof UnresolvedEnvironmentError) && (
                      <p className="text-accent-red-500">
                        {t('table:members.api-key-environment-unresolved')}
                      </p>
                    )}
                    {!!error &&
                      !(error instanceof UnresolvedEnvironmentError) && (
                        <p className="text-accent-red-500">
                          {t('table:members.api-key-disable-failed')}
                        </p>
                      )}
                  </td>
                  <td className="py-2 pr-2">
                    {t(getAPIKeyRoleLabelKey(apiKey.role))}
                  </td>
                  <td className="py-2 pr-2 break-all">
                    {apiKey.environmentName}
                  </td>
                  <td className="py-2 pr-2">
                    <FeatureFlagStatus
                      status={t(
                        isKeyDisabled
                          ? 'form:experiments.off'
                          : 'form:experiments.on'
                      )}
                      enabled={!isKeyDisabled}
                    />
                  </td>
                  <td className="py-2 whitespace-nowrap">
                    {isKeyDisabled ? (
                      <span className="text-gray-500">-</span>
                    ) : (
                      <RadioGroup
                        aria-label={t('table:members.api-key-action-label', {
                          name: apiKey.name,
                          environment: apiKey.environmentName
                        })}
                        value={action}
                        disabled={disabled}
                        className="flex gap-x-4"
                        onValueChange={value =>
                          onChangeAction(apiKey.id, value as MemberAPIKeyAction)
                        }
                      >
                        {(['DISABLE', 'KEEP'] as MemberAPIKeyAction[]).map(
                          item => (
                            <div
                              key={item}
                              className="flex items-center gap-x-2"
                            >
                              <RadioGroupItem
                                id={`${apiKey.id}-${item}`}
                                value={item}
                              />
                              <label
                                htmlFor={`${apiKey.id}-${item}`}
                                className={cn(
                                  'cursor-pointer',
                                  disabled && 'cursor-not-allowed'
                                )}
                              >
                                {t(
                                  item === 'DISABLE'
                                    ? 'table:members.api-key-disable'
                                    : 'table:members.api-key-keep'
                                )}
                              </label>
                            </div>
                          )
                        )}
                      </RadioGroup>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </div>
  );
};

type MemberAPIKeysSectionProps = {
  choices: ReturnType<typeof useMemberAPIKeyChoices>;
  disabled?: boolean;
};

// MemberAPIKeysSection shows the loading state, a load error, or the table of
// keys. It renders nothing when the member maintains no key.
export const MemberAPIKeysSection = ({
  choices,
  disabled
}: MemberAPIKeysSectionProps) => {
  const { t } = useTranslation(['table']);

  if (choices.isLoading) {
    return (
      <div className="flex w-full justify-center py-4">
        <Spinner />
      </div>
    );
  }
  if (choices.isError) {
    return (
      <p className="w-full typo-para-small text-accent-red-500">
        {t('table:members.api-keys-load-failed')}
      </p>
    );
  }
  if (!choices.hasAPIKeys) {
    return null;
  }
  return (
    <MemberAPIKeysTable
      apiKeys={choices.apiKeys}
      environments={choices.environments}
      actions={choices.actions}
      disabledIds={choices.disabledIds}
      report={choices.report}
      disabled={disabled}
      onChangeAction={choices.onChangeAction}
    />
  );
};
