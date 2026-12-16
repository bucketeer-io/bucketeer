import { useNavigate, useParams } from 'react-router';
import { PAGE_PATH_HOLDOUTS } from 'constants/routing';
import { useTranslation } from 'i18n';
import ReadOnlyNotice from 'pages/holdout-groups/read-only-notice';
import { Tabs, TabsContent, TabsList, TabsTrigger } from 'components/tabs';
import PageLayout from 'elements/page-layout';
import ScheduledTransitionFailureNotice from './elements/scheduled-transition-failure-notice';
import { HOLDOUT_GROUP_DETAILS_TABS, HoldoutGroupTabProps } from './tabs';

const PageContent = ({
  holdoutGroup,
  isOrganizationAdmin
}: HoldoutGroupTabProps) => {
  const { t } = useTranslation(['holdout']);
  const { tab: currentTab, envUrlCode, holdoutGroupId } = useParams();
  const navigate = useNavigate();

  return (
    <PageLayout.Content className="p-6">
      {!isOrganizationAdmin && <ReadOnlyNotice className="pb-6" />}
      <ScheduledTransitionFailureNotice
        className="mb-6"
        holdoutGroup={holdoutGroup}
        isOrganizationAdmin={isOrganizationAdmin}
      />
      <Tabs
        className="flex-1 flex h-full flex-col"
        value={currentTab}
        onValueChange={value =>
          navigate(
            `/${envUrlCode}${PAGE_PATH_HOLDOUTS}/${holdoutGroupId}/${value}`
          )
        }
      >
        <TabsList>
          {HOLDOUT_GROUP_DETAILS_TABS.map(({ value, labelKey }) => (
            <TabsTrigger key={value} value={value}>
              {t(labelKey)}
            </TabsTrigger>
          ))}
        </TabsList>

        {HOLDOUT_GROUP_DETAILS_TABS.map(({ value, Component }) => (
          <TabsContent key={value} value={value}>
            {currentTab === value && (
              <Component
                holdoutGroup={holdoutGroup}
                isOrganizationAdmin={isOrganizationAdmin}
              />
            )}
          </TabsContent>
        ))}
      </Tabs>
    </PageLayout.Content>
  );
};

export default PageContent;
