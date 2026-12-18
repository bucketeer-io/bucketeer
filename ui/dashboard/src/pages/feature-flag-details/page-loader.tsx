import { useNavigate, useParams } from 'react-router';
import { useQueryFeature } from '@queries/feature-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_FEATURES } from 'constants/routing';
import { useTranslation } from 'i18n';
import { FlagStatus } from 'pages/feature-flags/collection-layout/elements';
import { getFlagStatus } from 'pages/feature-flags/collection-layout/elements/utils';
import { Tooltip } from 'components/tooltip';
import { HoldoutFlagBadge } from 'elements/holdout-indicator/flag-indicators';
import PageDetailsHeader from 'elements/page-details-header';
import HeaderDetailsID from 'elements/page-details-header/header-details-id';
import PageLayout from 'elements/page-layout';
import EnvironmentSwitcher from './elements/environment-switcher';
import PageContent from './page-content';

const PageLoader = () => {
  const { t } = useTranslation(['table']);
  const params = useParams();
  const navigate = useNavigate();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  const {
    data: collection,
    isLoading,
    refetch
  } = useQueryFeature({
    params: {
      environmentId: currentEnvironment?.id,
      id: params?.flagId || ''
    },
    enabled:
      !!params?.flagId &&
      (!!currentEnvironment?.id || !!currentEnvironment?.urlCode),
    gcTime: 0
  });

  const feature = collection?.feature;
  // A failed background refetch keeps the cached flag, so the open editors
  // and their unsaved edits stay.
  const isErrorState = !feature;

  if (isLoading) return <PageLayout.LoadingState />;
  if (isErrorState) return <PageLayout.ErrorState onRetry={refetch} />;

  const flagStatus = getFlagStatus(feature);

  return (
    <>
      <PageDetailsHeader
        onBack={() =>
          navigate(`/${currentEnvironment?.urlCode}${PAGE_PATH_FEATURES}`)
        }
        title={feature.name}
        createdAt={feature.createdAt}
        additionElement={
          <>
            <Tooltip
              asChild={false}
              align="end"
              trigger={<FlagStatus status={flagStatus} />}
              content={t(`feature-flags.${flagStatus}-description`)}
              className="max-w-[300px]"
            />
          </>
        }
      >
        <HeaderDetailsID id={feature.id} />
        <EnvironmentSwitcher
          flagId={feature.id}
          currentEnvironment={currentEnvironment}
          enabled={feature.enabled}
          archived={feature.archived}
          className="mt-3"
        />
        <HoldoutFlagBadge feature={feature} className="mt-3 ml-10" />
      </PageDetailsHeader>
      {/*
        The tabs keep the flag in form state. The environment switcher moves
        to the same flag in another environment without leaving this page, and
        when that flag is already in the cache there is no loading state in
        between to unmount them. The key makes every environment and flag
        start from its own values instead of the ones on screen.
      */}
      <PageContent
        key={`${currentEnvironment.projectId}/${currentEnvironment.id}/${feature.id}`}
        feature={feature}
        refetchFeature={refetch}
      />
    </>
  );
};

export default PageLoader;
