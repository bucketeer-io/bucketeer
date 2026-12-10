import { memo, useRef } from 'react';
import DatePicker, { DatePickerProps } from 'react-datepicker';
import 'react-datepicker/dist/react-datepicker.css';
import { useTranslation } from 'react-i18next';
import { cn } from 'utils/style';
import { IconCalendar } from '@icons';
import Icon from 'components/icon';
import './custom-datepicker.css';
import CustomizeHeader from './customize-header';

type ReactDatetimePickerProps = DatePickerProps & {
  iconPosition?: 'left' | 'right';
};

export const ReactDatePicker = memo<ReactDatetimePickerProps>(
  ({
    selected,
    disabled,
    dateFormat = 'yyyy/MM/dd HH:mm',
    timeIntervals = 60,
    showIcon = true,
    showTimeSelect = true,
    icon = (
      <Icon icon={IconCalendar} color="gray-600" className="flex-center" />
    ),
    wrapperClassName,
    placeholderText,
    calendarIconClassName,
    popperPlacement = 'bottom-start',
    toggleCalendarOnIconClick = true,
    className,
    iconPosition = 'right',
    ...props
  }) => {
    const { t } = useTranslation(['form']);
    const ref = useRef<DatePicker>(null);
    const opensOnIconClick = toggleCalendarOnIconClick && !disabled;

    return (
      <DatePicker
        ref={ref}
        selected={selected}
        dateFormat={dateFormat}
        showTimeSelect={showTimeSelect}
        showIcon={showIcon}
        icon={
          <div
            onClick={() => opensOnIconClick && ref.current?.setOpen(true)}
            className={cn('flex-center', {
              'cursor-pointer': opensOnIconClick
            })}
          >
            {icon}
          </div>
        }
        calendarIconClassName={cn(
          'flex-center top-1/2 -translate-y-1/2',
          iconPosition === 'left' ? 'left-1' : 'right-1',
          calendarIconClassName
        )}
        className={cn(
          '!py-[11px] w-full disabled:border-gray-400 disabled:bg-gray-100',
          iconPosition === 'left' ? '!pl-10 !pr-4' : '!pl-4 !pr-10',
          className
        )}
        timeIntervals={timeIntervals}
        placeholderText={placeholderText || t('select-date')}
        wrapperClassName={cn('flex items-center w-full', wrapperClassName)}
        disabled={disabled}
        popperPlacement={popperPlacement}
        toggleCalendarOnIconClick={opensOnIconClick}
        renderCustomHeader={props => <CustomizeHeader {...props} />}
        {...props}
      />
    );
  }
);
