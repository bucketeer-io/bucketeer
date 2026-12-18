import { useTranslation } from 'i18n';
import EmptyState from 'elements/empty-state';

export const EmptyCollection = ({
  awaitingResult
}: {
  awaitingResult?: boolean;
}) => {
  const { t } = useTranslation(['common', 'table']);

  return (
    <EmptyState.Root variant="no-data" size="lg" className="pt-60">
      <EmptyState.Illustration />
      <EmptyState.Body>
        <EmptyState.Title>
          {awaitingResult
            ? t('table:empty.experiment-result-pending-title')
            : t(`no-data`)}
        </EmptyState.Title>
        <EmptyState.Description>
          {t(
            awaitingResult
              ? 'table:empty.experiment-result-pending-desc'
              : 'table:empty.experiment-details-desc'
          )}
        </EmptyState.Description>
      </EmptyState.Body>
    </EmptyState.Root>
  );
};
