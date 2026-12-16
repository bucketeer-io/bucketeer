import { useTranslation } from 'i18n';
import InfoMessage from 'components/info-message';

// What an account below organization admin sees in place of an explanation
// on every disabled control: the page is read-only for it.
const ReadOnlyNotice = ({ className }: { className?: string }) => {
  const { t } = useTranslation(['holdout']);
  return (
    <div className={className}>
      <InfoMessage title={t('read-only-notice')} isToggleable={false} />
    </div>
  );
};

export default ReadOnlyNotice;
