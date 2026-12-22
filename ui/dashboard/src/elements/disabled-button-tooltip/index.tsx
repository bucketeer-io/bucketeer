import { useTranslation } from 'i18n';
import { Tooltip, TooltipProps } from 'components/tooltip';

interface Props extends TooltipProps {
  type?: 'editor' | 'admin' | 'owner';
}

const TOOLTIP_KEYS = {
  editor: 'disabled-button-tooltip',
  admin: 'need-admin-access-tooltip',
  owner: 'need-owner-access-tooltip'
} as const;

const DisabledButtonTooltip = ({
  align = 'end',
  trigger,
  hidden,
  type = 'editor',
  ...props
}: Props) => {
  const { t } = useTranslation(['common']);
  return (
    <Tooltip
      align={align}
      hidden={hidden}
      content={t(TOOLTIP_KEYS[type])}
      trigger={trigger}
      className="max-w-[300px]"
      {...props}
    />
  );
};

export default DisabledButtonTooltip;
