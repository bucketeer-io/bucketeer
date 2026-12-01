import { ReactNode } from 'react';
import { Link } from 'react-router';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import { getHoldoutGroupDetailsPath } from 'utils/holdout-console';
import { cn } from 'utils/style';
import InfoMessage from 'components/info-message';
import { Tooltip } from 'components/tooltip';

// The name of a holdout group as a link to its page. It renders the name
// itself, so a text can place it with an empty `<group/>` tag and the name is
// never read as markup.
export const HoldoutGroupLink = ({
  group,
  className
}: {
  group: Pick<HoldoutGroup, 'id' | 'name'>;
  className?: string;
}) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const path = getHoldoutGroupDetailsPath(currentEnvironment.urlCode, group.id);

  if (!path) return <span className={className}>{group.name}</span>;
  return (
    <Link
      to={path}
      className={cn('text-primary-500 underline break-all', className)}
    >
      {group.name}
    </Link>
  );
};

// What a page says about a holdout: a title and, below it, the sentence with
// the link to the group. The sentence is dark on both backgrounds, so a
// warning of several lines stays readable.
export const HoldoutNotice = ({
  type = 'info',
  title,
  children,
  className
}: {
  type?: 'info' | 'warning';
  title: ReactNode;
  children?: ReactNode;
  className?: string;
}) => (
  <InfoMessage
    typeOfIcon={type}
    isToggleable={false}
    title={title}
    description={
      children ? <span className="text-gray-700">{children}</span> : undefined
    }
    className={className}
  />
);

// The mark of a row that a holdout applies to, with what it means on hover.
export const HoldoutBadge = ({
  tooltip,
  className
}: {
  tooltip?: ReactNode;
  className?: string;
}) => {
  const { t } = useTranslation(['holdout']);
  const badge = (
    <div
      className={cn(
        'flex-center w-fit px-2 py-1 typo-para-small rounded whitespace-nowrap bg-accent-blue-50 text-accent-blue-500',
        className
      )}
    >
      {t('indicators.badge')}
    </div>
  );
  if (!tooltip) return badge;
  return (
    <Tooltip
      asChild={false}
      trigger={badge}
      content={tooltip}
      className="max-w-[320px]"
    />
  );
};
