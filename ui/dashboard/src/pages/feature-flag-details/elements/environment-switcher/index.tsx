import { useCallback, useMemo } from 'react';
import { useNavigate, useParams } from 'react-router';
import {
  getFeatureEnvironmentsScope,
  useQueryFeatureEnvironments
} from '@queries/feature-environments';
import { getEnvironmentsByProjectId, useAuth } from 'auth';
import { ENVIRONMENT_WITH_EMPTY_ID } from 'constants/app';
import { allowNavigation, useConfirm } from 'hooks/use-unsaved-leave-page';
import { useTranslation } from 'i18n';
import { setCurrentEnvIdStorage } from 'storage/environment';
import { setCurrentProjectEnvironmentStorage } from 'storage/project-environment';
import { Environment } from '@types';
import { cn } from 'utils/style';
import Dropdown, { DropdownValue } from 'components/dropdown';
import { Tooltip } from 'components/tooltip';
import {
  getFlagPathInEnvironment,
  getSwitchableEnvironments,
  isSameEnvironment,
  SwitchableEnvironment
} from './utils';

const FlagState = ({ enabled, archived }: SwitchableEnvironment) => {
  const { t } = useTranslation(['table', 'common']);
  return (
    <span
      className={cn(
        'px-2 py-0.5 rounded-[3px] typo-para-small whitespace-nowrap',
        archived || !enabled
          ? 'bg-gray-200 !text-gray-600'
          : 'bg-accent-green-50 !text-accent-green-500'
      )}
    >
      {archived
        ? t('common:archived')
        : t(`feature-flags.environment-switcher.${enabled ? 'on' : 'off'}`)}
    </span>
  );
};

const CurrentEnvironment = ({ name }: { name: string }) => {
  const { t } = useTranslation(['common']);
  return (
    <span className="flex items-center gap-x-1.5 typo-para-small whitespace-nowrap">
      <span className="!text-gray-500">{t('environment')}</span>
      <span className="max-w-[200px] truncate !text-gray-700">{name}</span>
    </span>
  );
};

// Lets the user open the flag they are looking at in another environment of
// the same project, without going through the sidebar and the flag list.
const EnvironmentSwitcher = ({
  flagId,
  currentEnvironment
}: {
  flagId: string;
  currentEnvironment: Environment;
}) => {
  const { t } = useTranslation(['table', 'common']);
  const navigate = useNavigate();
  const params = useParams();
  const { consoleAccount } = useAuth();
  const { isShow: hasUnsavedChanges, confirm, setIsShow } = useConfirm();

  const account = consoleAccount!;

  const scope = useMemo(
    () => getFeatureEnvironmentsScope(account, currentEnvironment.projectId),
    [account, currentEnvironment.projectId]
  );
  const { data, isLoading, isError } = useQueryFeatureEnvironments({
    params: {
      id: flagId,
      environmentId: currentEnvironment.id
    },
    scope
  });

  const environments = useMemo(
    () =>
      getSwitchableEnvironments(
        data?.environments ?? [],
        getEnvironmentsByProjectId(
          account.environmentRoles,
          currentEnvironment.projectId
        )
      ),
    [data, account, currentEnvironment.projectId]
  );

  const switchTo = useCallback(
    (environment: Environment) => {
      // The dashboard resolves the current environment from the storage, and
      // URL codes are unique only within a project, so the storage has to
      // change before the URL does.
      setCurrentEnvIdStorage(environment.id || ENVIRONMENT_WITH_EMPTY_ID);
      setCurrentProjectEnvironmentStorage({
        environmentId: environment.id || ENVIRONMENT_WITH_EMPTY_ID,
        projectId: environment.projectId
      });
      allowNavigation(() =>
        navigate(
          getFlagPathInEnvironment({
            urlCode: environment.urlCode,
            flagId,
            subPath: params['*']
          })
        )
      );
    },
    [flagId, navigate, params]
  );

  const onChange = useCallback(
    (value: DropdownValue | DropdownValue[]) => {
      const target = environments.find(
        item => item.environment.urlCode === value
      )?.environment;
      if (!target || isSameEnvironment(target, currentEnvironment)) return;
      if (!hasUnsavedChanges) return switchTo(target);
      confirm({
        title: 'message:leave-page-unsaved-changes',
        message: 'message:leave-page-unsaved-changes-content',
        onConfirm: () => {
          setIsShow(false);
          switchTo(target);
        }
      });
    },
    [
      environments,
      currentEnvironment,
      hasUnsavedChanges,
      confirm,
      setIsShow,
      switchTo
    ]
  );

  const hasOtherEnvironment = environments.some(
    item => !isSameEnvironment(item.environment, currentEnvironment)
  );

  if (!hasOtherEnvironment) {
    const label = (
      <div
        tabIndex={isLoading ? undefined : 0}
        className="flex items-center h-[26px] px-2 border border-gray-300 rounded-[3px] bg-gray-100 cursor-default"
      >
        <CurrentEnvironment name={currentEnvironment.name} />
      </div>
    );
    if (isLoading) return label;
    return (
      <Tooltip
        align="start"
        className="max-w-[300px]"
        trigger={label}
        content={t(
          `feature-flags.environment-switcher.${isError ? 'load-failed' : 'only-environment'}`
        )}
      />
    );
  }

  return (
    <Dropdown
      isTruncate={false}
      wrapTriggerStyle="w-fit"
      className="w-fit h-[26px] pl-2 pr-0.5 py-0 gap-x-1 rounded-[3px]"
      contentClassName="min-w-[260px] max-w-[360px]"
      trigger={<CurrentEnvironment name={currentEnvironment.name} />}
      title={t('feature-flags.environment-switcher.title')}
      value={
        environments.find(item =>
          isSameEnvironment(item.environment, currentEnvironment)
        )?.environment.urlCode
      }
      options={environments.map(item => ({
        label: item.environment.name,
        value: item.environment.urlCode
      }))}
      additionalElement={option => {
        const item = environments.find(
          item => item.environment.urlCode === option.value
        );
        return item ? <FlagState {...item} /> : null;
      }}
      onChange={onChange}
    />
  );
};

export default EnvironmentSwitcher;
