import { useFormContext } from 'react-hook-form';
import { ReactDatePicker } from 'components/date-time-picker';
import Form from 'components/form';
import { HoldoutGroupFormValues } from '../form-schema';
import { toHoldoutGroupTimestampValue } from '../form-values';

type TimestampField = 'startAt' | 'stopAt' | 'startAnalysisAt';

// The timestamps of the period are validated against each other, so a change
// of one validates all of them again.
const PERIOD_FIELDS: TimestampField[] = [
  'startAt',
  'stopAt',
  'startAnalysisAt'
];

const DateTimeField = ({
  name,
  label,
  required,
  disabled
}: {
  name: TimestampField;
  label: string;
  required?: boolean;
  disabled?: boolean;
}) => {
  const { control, trigger } = useFormContext<HoldoutGroupFormValues>();

  return (
    <Form.Field
      control={control}
      name={name}
      render={({ field }) => (
        <Form.Item className="flex flex-col flex-1 self-stretch">
          <Form.Label required={required}>{label}</Form.Label>
          <Form.Control>
            <ReactDatePicker
              disabled={disabled}
              dateFormat="yyyy/MM/dd HH:mm"
              timeIntervals={30}
              selected={field.value ? new Date(+field.value * 1000) : null}
              onChange={date => {
                field.onChange(toHoldoutGroupTimestampValue(date));
                trigger(PERIOD_FIELDS);
              }}
            />
          </Form.Control>
          <Form.Message />
        </Form.Item>
      )}
    />
  );
};

export default DateTimeField;
