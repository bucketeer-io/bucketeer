import { useFormContext } from 'react-hook-form';
import { cn } from 'utils/style';
import Form from 'components/form';
import Input from 'components/input';
import InputGroup from 'components/input-group';
import { VariationOption } from './variation';

interface Props {
  name: string;
  variationOptions?: VariationOption[];
  variationId?: string;
  showVariationName?: boolean;
  isDisabled?: boolean;
  compact?: boolean;
  handleChangeRolloutWeight: (value: number) => void;
}

const PercentageInput = ({
  name,
  variationOptions,
  variationId,
  showVariationName = true,
  isDisabled,
  compact,
  handleChangeRolloutWeight
}: Props) => {
  const { control, watch } = useFormContext();
  const currentOption = variationOptions?.find(
    item => item.value === variationId
  );

  return (
    <Form.Field
      control={control}
      name={name}
      render={({ field }) => {
        let value = String(watch(name));

        value =
          value.startsWith('0') && value.length > 1
            ? value.toString().slice(1)
            : value;
        return (
          <Form.Item className="flex flex-col gap-y-2 py-0">
            <Form.Control>
              <div className="flex items-center gap-x-2">
                {showVariationName && (
                  <div className="flex items-center flex-1 gap-x-2 typo-para-small text-gray-600">
                    {currentOption?.label}
                  </div>
                )}
                <div className="flex-1">
                  <InputGroup
                    addon={'%'}
                    addonSlot="right"
                    className="w-[82px] overflow-hidden"
                    addonClassName={cn(
                      'top-[1px] bottom-[1px] right-[1px] translate-x-0 translate-y-0 !flex-center rounded-r-lg bg-gray-200 w-[29px] text-gray-700',
                      compact ? 'typo-para-small' : 'typo-para-medium'
                    )}
                  >
                    <Input
                      {...field}
                      disabled={isDisabled}
                      value={value}
                      onChange={value => {
                        field.onChange(+value);
                        handleChangeRolloutWeight(+value);
                      }}
                      onWheel={e => e.currentTarget.blur()}
                      type="number"
                      size={compact ? 'sm' : 'md'}
                      className={cn(
                        'text-right pl-[5px]',
                        compact && 'typo-para-small'
                      )}
                    />
                  </InputGroup>
                </div>
              </div>
            </Form.Control>
            <Form.Message />
          </Form.Item>
        );
      }}
    />
  );
};

export default PercentageInput;
