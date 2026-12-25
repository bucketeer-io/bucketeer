import { useCallback, useMemo } from 'react';
import { useNavigate, useParams } from 'react-router';
import {
  getFeatureEnvironmentsScope,
  useQueryFeatureEnvironments
} from '@queries/feature-environments';
import { canInOrganization, getEnvironmentsByProjectId, useAuth } from 'auth';
import { ENVIRONMENT_WITH_EMPTY_ID } from 'constants/app';
import { allowNavigation, useConfirm } from 'hooks/use-unsaved-leave-page';
import { useTranslation } from 'i18n';
import { setCurrentEnvIdStorage } from 'storage/environment';
import { setCurrentProjectEnvironmentStorage } from 'storage/project-environment';
import { Environment } from '@types';
import EnvironmentTabs from './environment-tabs';
import {
  getFlagPathInEnvironment,
  getNoOtherEnvironmentReason,
  getSwitchableEnvironments,
  withCurrentEnvironment
} from './utils';

interface EnvironmentSwitcherProps {
  flagId: string;
  currentEnvironment: Environment;
  // The state of the flag in the current environment, as the page shows it.
  enabled: boolean;
  archived: boolean;
  className?: string;
}

// Lets the user open the flag they are looking at in another environment of
// the same project, without going through the sidebar and the flag list.
const EnvironmentSwitcher = ({
  flagId,
  currentEnvironment,
  enabled,
  archived,
  className
}: EnvironmentSwitcherProps) => {
  const { t } = useTranslation(['table']);
  const navigate = useNavigate();
  const params = useParams();
  const { consoleAccount } = useAuth();
  const { isShow: hasUnsavedChanges, confirm, setIsShow } = useConfirm();

  const account = consoleAccount!;
  const isOrganizationAdmin = canInOrganization(account, 'account:manage');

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
      withCurrentEnvironment(
        getSwitchableEnvironments(
          data?.environments ?? [],
          getEnvironmentsByProjectId(
            account.environmentRoles,
            currentEnvironment.projectId
          )
        ),
        { environment: currentEnvironment, enabled, archived }
      ),
    [data, account, currentEnvironment, enabled, archived]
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

  const onSwitch = useCallback(
    (target: Environment) => {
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
    [hasUnsavedChanges, confirm, setIsShow, switchTo]
  );

  const noOtherEnvironmentReason = useMemo(
    () =>
      getNoOtherEnvironmentReason({
        seesEveryEnvironment: !!account.isSystemAdmin || isOrganizationAdmin,
        featureEnvironments: data?.environments ?? [],
        current: currentEnvironment
      }),
    [account.isSystemAdmin, isOrganizationAdmin, data, currentEnvironment]
  );

  // No reason while the environments are loading: there may be some.
  const disabledReason = isLoading
    ? undefined
    : t(
        `feature-flags.environment-switcher.${isError ? 'load-failed' : noOtherEnvironmentReason}`
      );

  return (
    <EnvironmentTabs
      environments={environments}
      currentEnvironment={currentEnvironment}
      disabledReason={disabledReason}
      className={className}
      onSwitch={onSwitch}
    />
  );
};

export default EnvironmentSwitcher;
