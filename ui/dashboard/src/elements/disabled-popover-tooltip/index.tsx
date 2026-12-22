import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { IconMoreHorizOutlined } from 'react-icons-material-design';
import { can, requiredAccess, useAuth } from 'auth';
import { Permission } from '@types';
import { Popover, PopoverProps, PopoverValue } from 'components/popover';
import { formatPopoverOptions } from './utils';

interface Props extends PopoverProps<PopoverValue> {
  permission: Permission;
  content?: string;
}

const TOOLTIP_KEYS = {
  editor: 'disabled-button-tooltip',
  admin: 'need-admin-access-tooltip',
  owner: 'need-owner-access-tooltip'
} as const;

const DisabledPopoverTooltip = ({
  permission,
  options,
  icon,
  align = 'end',
  content,
  ...props
}: Props) => {
  const { t } = useTranslation(['common']);
  const { consoleAccount } = useAuth();

  // The active environment changes without replacing consoleAccount, so the
  // permission is evaluated on every render and not memoized with the account.
  const allowed = can(consoleAccount!, permission);

  const tooltipContent = useMemo(() => {
    if (content) return content;
    if (allowed) return '';
    return t(TOOLTIP_KEYS[requiredAccess(permission)]);
  }, [allowed, permission, content]);

  const formattedOptions = useMemo(
    () => formatPopoverOptions(options, tooltipContent, content),
    [tooltipContent, options, content]
  );

  return (
    <Popover
      {...props}
      options={formattedOptions}
      icon={icon || IconMoreHorizOutlined}
      align={align}
    />
  );
};

export default DisabledPopoverTooltip;
