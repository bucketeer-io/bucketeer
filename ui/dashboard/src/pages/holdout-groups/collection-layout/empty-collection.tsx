import { IconAddOutlined } from 'react-icons-material-design';
import { useTranslation } from 'i18n';
import EmptyState from 'elements/empty-state';

export const EmptyCollection = ({
  isArchivedTab,
  onAdd
}: {
  isArchivedTab: boolean;
  onAdd: () => void;
}) => {
  const { t } = useTranslation(['holdout']);

  return (
    <EmptyState.Root variant="no-data" size="lg">
      <EmptyState.Illustration />
      <EmptyState.Body>
        <EmptyState.Title>
          {t(isArchivedTab ? 'empty.archived-title' : 'empty.title')}
        </EmptyState.Title>
        <EmptyState.Description>
          {t(isArchivedTab ? 'empty.archived-desc' : 'empty.desc')}
        </EmptyState.Description>
      </EmptyState.Body>
      {!isArchivedTab && (
        <EmptyState.Actions>
          <EmptyState.ActionButton
            type="new"
            permission="holdout_group:manage"
            variant="primary"
            onClick={onAdd}
          >
            <IconAddOutlined />
            {t('new-holdout-group')}
          </EmptyState.ActionButton>
        </EmptyState.Actions>
      )}
    </EmptyState.Root>
  );
};
