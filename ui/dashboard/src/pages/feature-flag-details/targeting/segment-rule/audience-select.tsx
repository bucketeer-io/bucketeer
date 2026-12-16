import { useCallback } from 'react';
import { cn } from 'utils/style';

const AudienceSelect = ({
  label,
  value,
  isActive,
  disabled,
  compact,
  onSelect
}: {
  label: string;
  value: string | number;
  isActive: boolean;
  disabled?: boolean;
  compact?: boolean;
  onSelect: (value: string | number) => void;
}) => {
  const handleClick = useCallback(() => {
    if (!disabled) {
      onSelect(value);
    }
  }, [disabled, onSelect, value]);
  return (
    <div
      className={cn(
        'flex-center size-fit border border-gray-400 rounded-lg leading-5 text-gray-700 capitalize',
        compact
          ? 'min-w-14 py-2 px-3 typo-para-small'
          : 'min-w-20 py-[14px] px-3 typo-para-medium',
        disabled ? 'cursor-not-allowed bg-gray-100' : 'cursor-pointer',
        {
          'text-primary-500 border-primary-500': isActive && !disabled
        }
      )}
      onClick={handleClick}
    >
      {label}
    </div>
  );
};

export default AudienceSelect;
