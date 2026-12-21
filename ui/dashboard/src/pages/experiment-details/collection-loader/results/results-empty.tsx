import { useTranslation } from 'i18n';
import EmptyState from 'elements/empty-state';

export const EmptyCollection = ({
  awaitingResult,
  endedWithoutResult
}: {
  awaitingResult?: boolean;
  endedWithoutResult?: boolean;
}) => {
  const { t } = useTranslation(['common', 'table']);

  const [title, desc] = awaitingResult
    ? [
        t('table:empty.experiment-result-pending-title'),
        t('table:empty.experiment-result-pending-desc')
      ]
    : endedWithoutResult
      ? [
          t('table:empty.experiment-result-ended-title'),
          t('table:empty.experiment-result-ended-desc')
        ]
      : [t('no-data'), t('table:empty.experiment-details-desc')];

  return (
    <EmptyState.Root variant="no-data" size="lg" className="pt-60">
      <EmptyState.Illustration />
      <EmptyState.Body>
        <EmptyState.Title>{title}</EmptyState.Title>
        <EmptyState.Description>{desc}</EmptyState.Description>
      </EmptyState.Body>
    </EmptyState.Root>
  );
};
