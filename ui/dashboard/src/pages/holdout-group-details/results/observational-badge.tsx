import { useTranslation } from 'i18n';

// Marks a result of a group that holds out a user segment. Its users were
// not chosen at random, so the result is an observation.
const ObservationalBadge = () => {
  const { t } = useTranslation(['holdout']);
  return (
    <span className="shrink-0 px-2 py-0.5 rounded bg-accent-yellow-50 typo-para-small font-medium text-accent-yellow-500 whitespace-nowrap">
      {t('results.observational.badge')}
    </span>
  );
};

export default ObservationalBadge;
