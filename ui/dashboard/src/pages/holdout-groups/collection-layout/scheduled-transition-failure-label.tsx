import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import { getHoldoutScheduledTransitionFailure } from 'utils/holdout-group';
import { IconToastError } from '@icons';
import Icon from 'components/icon';
import { Tooltip } from 'components/tooltip';
import { formatHoldoutGroupDateTime } from '../format';

// The last failed scheduled transition of a group in the list: a label that
// names the transition, with when and why it failed and what can be done
// about it in its tooltip. Nothing is rendered for a group without one.
const ScheduledTransitionFailureLabel = ({
  holdoutGroup
}: {
  holdoutGroup: HoldoutGroup;
}) => {
  const { t } = useTranslation(['holdout']);
  const failure = getHoldoutScheduledTransitionFailure(holdoutGroup);
  if (!failure) return null;

  return (
    <Tooltip
      align="start"
      className="max-w-[400px]"
      content={
        <div className="flex flex-col gap-y-2 py-1">
          <p className="font-bold">{t(failure.titleKey)}</p>
          <p>
            {t(failure.whenKey, {
              times: failure.count.toLocaleString(),
              first: formatHoldoutGroupDateTime(failure.firstFailedAt),
              last: formatHoldoutGroupDateTime(failure.lastFailedAt)
            })}
          </p>
          <p>{t(failure.reasonKey, failure.values)}</p>
          <p>{t(failure.adviceKey, failure.values)}</p>
        </div>
      }
      trigger={
        // A button, so that the keyboard reaches the tooltip too.
        <button
          type="button"
          className="flex items-center w-fit gap-x-1 typo-para-small text-accent-red-500 cursor-default"
        >
          <Icon icon={IconToastError} size="xxs" color="accent-red-500" />
          <span>{t(failure.labelKey)}</span>
        </button>
      }
    />
  );
};

export default ScheduledTransitionFailureLabel;
