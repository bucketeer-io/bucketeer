import { useNavigate } from 'react-router';
import { getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_EXPERIMENTS } from 'constants/routing';
import { useTranslation } from 'i18n';
import PageDetailsHeader from 'elements/page-details-header';
import PageContent from './page-content';

const PageLoader = () => {
  const { t } = useTranslation(['common']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const navigate = useNavigate();
  return (
    <div className="w-full min-h-screen">
      <PageDetailsHeader
        onBack={() =>
          navigate(`/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}`)
        }
        title={t('new-experiment')}
      />
      <PageContent />
    </div>
  );
};

export default PageLoader;
