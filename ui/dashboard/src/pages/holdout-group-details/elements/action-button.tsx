import { HoldoutGroupActionAvailability } from 'utils/holdout-group';
import Button, { ButtonProps } from 'components/button';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';

// A button for an action on a holdout group. It is not rendered when the
// group does not allow the action, and is disabled with the reason when the
// group allows it and the role of the account does not.
const ActionButton = ({
  availability,
  ...props
}: ButtonProps & { availability: HoldoutGroupActionAvailability }) => {
  if (availability === 'UNAVAILABLE') return null;
  const enabled = availability === 'ENABLED';

  return (
    <DisabledButtonTooltip
      type="admin"
      hidden={enabled}
      trigger={<Button {...props} disabled={!enabled || props.disabled} />}
    />
  );
};

export default ActionButton;
