import { ReactNode } from 'react';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import {
  getHoldoutScheduledTransitionFailure,
  toHoldoutScheduledTransitionFailureTexts
} from 'utils/holdout-group';
import { cn } from 'utils/style';
import { IconToastError } from '@icons';
import { formatHoldoutGroupDateTime } from 'pages/holdout-groups/format';
import Icon from 'components/icon';

const Row = ({ label, children }: { label: string; children: ReactNode }) => (
  <div className="flex flex-col gap-y-1 sm:flex-row sm:gap-x-4">
    <dt className="sm:w-[140px] sm:min-w-[140px] typo-para-small text-gray-600 pt-0.5">
      {label}
    </dt>
    <dd className="flex-1 typo-para-medium text-gray-700 break-words">
      {children}
    </dd>
  </div>
);

// The last failed scheduled transition of a holdout group: which transition
// failed, when, why, and what can be done about it. Nothing is rendered for
// a group without one.
const ScheduledTransitionFailureNotice = ({
  holdoutGroup,
  isOrganizationAdmin,
  className
}: {
  holdoutGroup: HoldoutGroup;
  isOrganizationAdmin: boolean;
  className?: string;
}) => {
  const { t } = useTranslation(['holdout']);
  const failure = getHoldoutScheduledTransitionFailure(holdoutGroup);
  if (!failure) return null;

  const texts = toHoldoutScheduledTransitionFailureTexts(
    failure,
    (key, values) => t(key, values),
    formatHoldoutGroupDateTime
  );
  const paragraphs = (items: string[]) =>
    items.map(text => <p key={text}>{text}</p>);

  return (
    <div
      role="alert"
      className={cn(
        'flex flex-col w-full gap-y-3 rounded border-l-4 p-4',
        'border-accent-red-500 bg-accent-red-50',
        className
      )}
    >
      <div className="flex items-center w-full gap-x-2">
        <Icon icon={IconToastError} size="xxs" color="accent-red-500" />
        <p className="typo-para-medium font-bold text-accent-red-500">
          {texts.title}
        </p>
      </div>
      <dl className="flex flex-col gap-y-2 pl-6">
        <Row label={t('failure.when')}>{paragraphs(texts.when)}</Row>
        <Row label={t('failure.why')}>{paragraphs(texts.why)}</Row>
        <Row label={t('failure.what-to-do')}>
          {paragraphs(texts.whatToDo)}
          {!isOrganizationAdmin && <p>{t('failure.needs-admin')}</p>}
        </Row>
      </dl>
    </div>
  );
};

export default ScheduledTransitionFailureNotice;
