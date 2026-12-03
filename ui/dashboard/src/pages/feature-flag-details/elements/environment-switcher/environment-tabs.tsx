import { useMemo } from 'react';
import { useTranslation } from 'i18n';
import { Environment } from '@types';
import { cn } from 'utils/style';
import { IconFolder } from '@icons';
import Dropdown from 'components/dropdown';
import Icon from 'components/icon';
import { Tooltip } from 'components/tooltip';
import {
  isSameEnvironment,
  splitEnvironmentTabs,
  SwitchableEnvironment
} from './utils';

const getStateKey = ({ enabled, archived }: SwitchableEnvironment) =>
  archived
    ? 'common:archived'
    : `feature-flags.environment-switcher.${enabled ? 'on' : 'off'}`;

const getStateSentenceKey = ({ enabled, archived }: SwitchableEnvironment) =>
  `feature-flags.environment-switcher.flag-${archived ? 'archived' : enabled ? 'on' : 'off'}`;

// The state of the flag in an environment, as the dot of its tab.
const StateDot = ({ enabled, archived }: SwitchableEnvironment) => (
  <span
    className={cn(
      'size-2 min-w-2 rounded-full',
      archived
        ? 'border border-gray-500'
        : enabled
          ? 'bg-accent-green-500'
          : 'bg-gray-500'
    )}
  />
);

// The state of the flag in an environment, as the badge of its row in "More".
const StateBadge = (item: SwitchableEnvironment) => {
  const { t } = useTranslation(['table', 'common']);
  return (
    <span
      className={cn(
        'px-2 py-0.5 rounded-[3px] typo-para-small whitespace-nowrap',
        item.archived || !item.enabled
          ? 'bg-gray-200 !text-gray-600'
          : 'bg-accent-green-50 !text-accent-green-500'
      )}
    >
      {t(getStateKey(item))}
    </span>
  );
};

interface EnvironmentTabsProps {
  // The environments that contain the flag, the current one included.
  environments: SwitchableEnvironment[];
  currentEnvironment: Environment;
  // Why there is nothing to switch to, shown as a tooltip when the current
  // environment is the only one.
  disabledReason?: string;
  className?: string;
  onSwitch: (environment: Environment) => void;
}

// The environments that contain a flag, as tabs. The current one is selected
// and each of the others opens the flag there.
const EnvironmentTabs = ({
  environments,
  currentEnvironment,
  disabledReason,
  className,
  onSwitch
}: EnvironmentTabsProps) => {
  const { t } = useTranslation(['table', 'common']);

  const { tabs, more } = useMemo(
    () => splitEnvironmentTabs(environments, currentEnvironment),
    [environments, currentEnvironment]
  );
  const hasOtherEnvironment = environments.length > 1;

  const group = (
    <div
      role="group"
      aria-label={t('common:environment')}
      className="inline-flex items-center gap-x-0.5 p-[3px] rounded-lg bg-gray-200"
    >
      {tabs.map(item => {
        const isCurrent = isSameEnvironment(
          item.environment,
          currentEnvironment
        );
        const key = `${item.environment.projectId}/${item.environment.id}`;
        const tab = (
          <button
            key={key}
            type="button"
            aria-current={isCurrent ? 'true' : undefined}
            disabled={!hasOtherEnvironment}
            className={cn(
              'flex items-center gap-x-1.5 h-7 px-3 rounded-md typo-para-small whitespace-nowrap transition-colors',
              isCurrent
                ? 'bg-white text-gray-900 shadow'
                : 'text-gray-600 hover:text-gray-900 hover:bg-gray-300',
              !hasOtherEnvironment && 'text-gray-600 shadow-none'
            )}
            onClick={() => {
              if (!isCurrent) onSwitch(item.environment);
            }}
          >
            <StateDot {...item} />
            <span className="max-w-[160px] truncate">
              {item.environment.name}
            </span>
            {item.archived ? (
              <span className="text-gray-500">({t('common:archived')})</span>
            ) : (
              <span className="sr-only">{t(getStateKey(item))}</span>
            )}
          </button>
        );
        // With a single environment the tabs are disabled, and the tooltip
        // of the whole group says why.
        if (!hasOtherEnvironment) return tab;
        return (
          <Tooltip
            key={key}
            side="bottom"
            className="max-w-[320px]"
            trigger={tab}
            content={
              <div className="flex flex-col gap-y-0.5 py-0.5">
                <p className="font-bold break-words">{item.environment.name}</p>
                <p>{t(getStateSentenceKey(item))}</p>
              </div>
            }
          />
        );
      })}
      {more.length > 0 && (
        <Dropdown
          isTruncate={false}
          wrapTriggerStyle="w-fit"
          className={cn(
            'w-fit h-7 pl-3 pr-1 py-0 gap-x-0 rounded-md',
            'border-transparent bg-transparent hover:bg-gray-300 hover:!shadow-none'
          )}
          contentClassName="min-w-[260px] max-w-[360px]"
          trigger={
            <span className="typo-para-small whitespace-nowrap !text-gray-600">
              {t('feature-flags.environment-switcher.more')}
            </span>
          }
          title={t('feature-flags.environment-switcher.title')}
          options={more.map(item => ({
            label: item.environment.name,
            value: item.environment.urlCode
          }))}
          additionalElement={option => {
            const item = more.find(
              item => item.environment.urlCode === option.value
            );
            return item ? <StateBadge {...item} /> : null;
          }}
          onChange={value => {
            const item = more.find(item => item.environment.urlCode === value);
            if (item) onSwitch(item.environment);
          }}
        />
      )}
    </div>
  );

  return (
    // The icon takes the width of the back button of the page header and the
    // gap is the one after it, so the icon is under the button and the tabs
    // start where the title does.
    <div className={cn('flex items-center gap-x-4', className)}>
      <span className="flex-center size-6 min-w-6">
        <Icon icon={IconFolder} size="sm" color="gray-500" />
      </span>
      {hasOtherEnvironment || !disabledReason ? (
        group
      ) : (
        <Tooltip
          side="bottom"
          align="start"
          className="max-w-[360px]"
          trigger={
            // A disabled button gets no pointer or focus events, so the
            // tooltip is on a wrapper that does.
            <span
              tabIndex={0}
              className="flex w-fit rounded-lg cursor-not-allowed [&_button]:pointer-events-none"
            >
              {group}
            </span>
          }
          content={disabledReason}
        />
      )}
    </div>
  );
};

export default EnvironmentTabs;
