import { Link } from 'react-router';
import { getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_EXPERIMENTS } from 'constants/routing';
import { useTranslation } from 'i18n';
import { Experiment } from '@types';

const ExperimentBadge = ({ experiment }: { experiment: Experiment }) => {
  const { t } = useTranslation(['form']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  return (
    <Link
      target="_blank"
      rel="noopener noreferrer"
      to={`/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}/${experiment.id}/results`}
      className="inline-flex max-w-full items-center gap-x-1.5 rounded-lg bg-primary-50 px-2 py-0.5"
    >
      <span className="typo-para-small text-primary-500">
        {t(
          experiment.status === 'WAITING'
            ? 'experiments.enrollment-badge-waiting'
            : 'experiments.enrollment-badge'
        )}
      </span>
      <span className="truncate typo-para-small text-primary-500 underline">
        {experiment.name}
      </span>
    </Link>
  );
};

export default ExperimentBadge;
