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

  const tooltipContent = useMemo(() => {
    if (content) return content;
    if (can(consoleAccount!, permission)) return '';
    return t(
      requiredAccess(permission) === 'admin'
        ? 'need-admin-access-tooltip'
        : 'disabled-button-tooltip'
    );
  }, [consoleAccount, permission, content]);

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
