import { useTranslation } from 'i18n';
import PageLayout from 'elements/page-layout';
import PageLoader from './page-loader';

const HoldoutGroupDetailsPage = () => {
  const { t } = useTranslation(['holdout']);

  return (
    <PageLayout.Root title={t('title')}>
      <PageLoader />
    </PageLayout.Root>
  );
};

export default HoldoutGroupDetailsPage;
