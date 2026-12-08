import { useTranslation } from 'i18n';
import PageHeader from 'elements/page-header';
import PageLayout from 'elements/page-layout';
import PageLoader from './page-loader';

const HoldoutGroupsPage = () => {
  const { t } = useTranslation(['holdout']);
  return (
    <PageLayout.Root title={t('title')}>
      <PageHeader title={t('title')} description={t('subtitle')} />
      <PageLoader />
    </PageLayout.Root>
  );
};

export default HoldoutGroupsPage;
