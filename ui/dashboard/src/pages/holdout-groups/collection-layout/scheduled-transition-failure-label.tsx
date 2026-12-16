import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import {
  getHoldoutScheduledTransitionFailure,
  toHoldoutScheduledTransitionFailureTexts
} from 'utils/holdout-group';
import { IconToastError } from '@icons';
import Icon from 'components/icon';
import { Tooltip } from 'components/tooltip';
import { formatHoldoutGroupDateTime } from '../format';

// The last failed scheduled transition of a group in the list: a label that
// names the transition. Its tooltip says what the page of the group says:
// when it failed and what happens next, why, and what can be done about it.
// Nothing is rendered for a group without one.
const ScheduledTransitionFailureLabel = ({
  holdoutGroup
}: {
  holdoutGroup: HoldoutGroup;
}) => {
  const { t } = useTranslation(['holdout']);
  const failure = getHoldoutScheduledTransitionFailure(holdoutGroup);
  if (!failure) return null;

  const texts = toHoldoutScheduledTransitionFailureTexts(
    failure,
    (key, values) => t(key, values),
    formatHoldoutGroupDateTime
  );

  return (
    <Tooltip
      align="start"
      className="max-w-[400px]"
      content={
        <div className="flex flex-col gap-y-2 py-1">
          <p className="font-bold">{texts.title}</p>
          {[...texts.when, ...texts.why, ...texts.whatToDo].map(text => (
            <p key={text}>{text}</p>
          ))}
        </div>
      }
      trigger={
        // A button, so that the keyboard reaches the tooltip too.
        <button
          type="button"
          className="flex items-center w-fit gap-x-1 typo-para-small text-accent-red-500 cursor-default"
        >
          <Icon icon={IconToastError} size="xxs" color="accent-red-500" />
          <span>{texts.label}</span>
        </button>
      }
    />
  );
};

export default ScheduledTransitionFailureLabel;
