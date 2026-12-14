import { ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import { useFormContext } from 'react-hook-form';
import { Trans } from 'react-i18next';
import useOptions from 'hooks/use-options';
import { useTranslation } from 'i18n';
import { RuleStrategyVariation, StrategyType } from '@types';
import { cn } from 'utils/style';
import { IconInfo } from '@icons';
import Divider from 'components/divider';
import Dropdown, { DropdownValue } from 'components/dropdown';
import Form from 'components/form';
import Icon from 'components/icon';
import Input from 'components/input';
import InputGroup from 'components/input-group';
import { RadioGroup, RadioGroupItem } from 'components/radio';
import { Tooltip } from 'components/tooltip';
import { StrategySchema } from '../form-schema';
import { isEquallyVariations } from '../utils';
import AudienceSelect from './audience-select';
import PercentageBar from './percentage-bar';
import PercentageInput from './percentage-input';
import { VariationOption } from './variation';

interface Props {
  rootName: string;
  strategyName: 'rolloutStrategy';
  variationOptions: VariationOption[];
  percentageValueCount: number;
  label?: string;
  isRequired?: boolean;
  isDisabled?: boolean;
  showServe?: boolean;
  // Smaller text for the labels, to sit inside a form card.
  compact?: boolean;
  variationAllocationLabel?: string;
  // An experiment picks its baseline among the served variations here.
  baseline?: {
    value: string;
    onChange: (variationId: string) => void;
    getName: (variationId: string) => string;
    tooltip?: string;
  };
  handleSelectStrategy: (item: VariationOption) => void;
}

type SplitOptionType = 'equally' | 'percentage';

const ROWS_CLASS = 'flex flex-col gap-y-3 px-2';

// The rows are a radio group only when they also pick the baseline.
const RowGroup = ({
  baseline,
  isDisabled,
  children
}: {
  baseline: Props['baseline'];
  isDisabled?: boolean;
  children: ReactNode;
}) =>
  baseline ? (
    <RadioGroup
      value={baseline.value}
      onValueChange={baseline.onChange}
      disabled={isDisabled}
      className={ROWS_CLASS}
    >
      {children}
    </RadioGroup>
  ) : (
    <div className={ROWS_CLASS}>{children}</div>
  );
type StrategyVariation = StrategySchema['rolloutStrategy']['variations'];

const Strategy = ({
  rootName,
  strategyName,
  variationOptions,
  percentageValueCount,
  label,
  isRequired = true,
  isDisabled,
  showServe = true,
  compact = false,
  variationAllocationLabel,
  baseline,
  handleSelectStrategy
}: Props) => {
  const { t } = useTranslation(['table', 'common', 'form', 'message']);
  const { control, watch, setError, setValue, clearErrors, setFocus } =
    useFormContext();
  const { splitExperimentOptions, audienceTrafficOptions } = useOptions();

  const type = watch(`${rootName}.type`);
  const currentOption = watch(`${rootName}.currentOption`);
  const rolloutStrategy = watch(`${rootName}.${strategyName}`);
  const experimentPercentage = rolloutStrategy?.audience?.percentage || 0;
  const variations = (rolloutStrategy?.variations as StrategyVariation) || [];

  const weightedVariationCount = variations.filter(
    item => Number(item.weight) > 0
  ).length;
  const showPercentageBar =
    weightedVariationCount > 0 || percentageValueCount > 0;
  // The rollout can list its variations in another order than the flag, and
  // the labels take their color from the order of the flag.
  const variationColorIndex = (variationId: string, rowIndex: number) => {
    const found = variationOptions.findIndex(
      option => option.value === variationId
    );
    return found < 0 ? rowIndex : found;
  };

  const subtitleClass = compact
    ? 'typo-para-small text-gray-600'
    : 'typo-para-medium text-gray-700';
  const bodyText = compact ? 'typo-para-small' : 'typo-para-medium';

  const [isCustomExperiment, setIsCustomExperiment] = useState(false);
  const [splitOptionType, setSplitOptionType] = useState<SplitOptionType>();
  const inputRef = useRef<HTMLInputElement>(null);

  const handleCheckError = (values: StrategyVariation) => {
    const total = values
      ?.map(v => Number(v.weight))
      .reduce((acc: number, current: number) => {
        return acc + (current || 0);
      }, 0);

    // Round to 2 decimals before comparing so floating-point summation drift
    if (Math.round((total || 0) * 100) / 100 !== 100) {
      return setError(`${rootName}.${strategyName}.variations`, {
        message: t('message:validation.should-be-percent')
      });
    } else {
      return clearErrors(`${rootName}.${strategyName}.variations`);
    }
  };

  const isShowPercentage =
    (type === StrategyType.ROLLOUT && strategyName === 'rolloutStrategy') ||
    currentOption === StrategyType.MANUAL;

  const options = useMemo(
    () =>
      variationOptions.map(opt => {
        return {
          label: (
            <div className="flex items-center gap-x-2 typo-para-medium text-gray-700">
              {opt.icon && <Icon icon={opt.icon} size={'sm'} />}
              {opt.label}
            </div>
          ),
          value: opt.value,
          type: opt.type,
          variationValue: opt?.variationValue
        };
      }),
    [variationOptions]
  );
  const handleChangeStrategy = (
    val: DropdownValue | DropdownValue[],
    onChange: (item: DropdownValue | DropdownValue[]) => void
  ) => {
    onChange(val);
    const selected = variationOptions.find(opt => opt.value === val);
    if (selected) handleSelectStrategy(selected);
  };

  const handleSelectExperiment = (value: number | string) => {
    if (value === 'custom') {
      let timerId: NodeJS.Timeout | null = null;
      if (timerId) clearTimeout(timerId);
      setIsCustomExperiment(true);
      timerId = setTimeout(() => inputRef.current?.focus(), 100);
      setValue(`${rootName}.${strategyName}.audience.percentage`, '', {
        shouldDirty: true
      });
    } else {
      setIsCustomExperiment(false);
      setValue(
        `${rootName}.${strategyName}.audience.defaultVariation`,
        value === 100 ? '' : rolloutStrategy.audience?.defaultVariation,
        { shouldDirty: true }
      );
      setValue(`${rootName}.${strategyName}.audience.percentage`, value, {
        shouldDirty: true,
        shouldValidate: true
      });
    }
  };

  const onChangeSplitType = (value: SplitOptionType) => {
    setSplitOptionType(value);
    let timerId: NodeJS.Timeout | null = null;
    if (timerId) clearTimeout(timerId);
    timerId = setTimeout(
      () => setFocus(`${rootName}.${strategyName}.variations.0.weight`),
      100
    );
    if (value === 'equally') {
      const count = variations.length;
      const base = Math.floor((100 / count) * 100) / 100;
      const remainder = Math.round((100 - base * count) * 100);

      const equallyVariations = variations.map((item, index) => ({
        ...item,
        // Round to 2 decimals to avoid floating-point drift
        weight: Math.round((index < remainder ? base + 0.01 : base) * 100) / 100
      }));

      setValue(`${rootName}.${strategyName}.variations`, equallyVariations, {
        shouldDirty: true,
        shouldValidate: true
      });
    } else {
      const percentVariations = variations.map((item, index) => ({
        ...item,
        weight: index === 0 ? 100 : 0
      }));
      setValue(`${rootName}.${strategyName}.variations`, percentVariations, {
        shouldDirty: true,
        shouldValidate: true
      });
    }
  };

  useEffect(() => {
    const isActiveCustomExperiment = !audienceTrafficOptions
      .map(i => i.value)
      .includes(experimentPercentage);

    const variationsTotal = variations.reduce(
      (acc, item) => acc + (item.weight || 0),
      0
    );

    if (experimentPercentage > 0) {
      setIsCustomExperiment(isActiveCustomExperiment);
    }

    if (variationsTotal > 0) {
      setSplitOptionType(
        isEquallyVariations(variations) ? 'equally' : 'percentage'
      );
    }
  }, [variations, rolloutStrategy]);

  return (
    <div className="px-2">
      {label && (
        <Form.Label
          required={isRequired}
          className={cn('relative w-fit mb-2 ml-14 text-gray-700')}
        >
          {label}
        </Form.Label>
      )}
      {showServe && (
        <div className="flex w-full gap-x-4">
          <p className="typo-para-small text-gray-600 mt-3 uppercase min-w-fit">
            {t('feature-flags.serve')}
          </p>
          <Form.Field
            control={control}
            name={`${rootName}.currentOption`}
            render={({ field }) => {
              return (
                <Form.Item className="flex flex-col flex-1 py-0 w-full">
                  <Form.Control>
                    <Dropdown
                      value={currentOption}
                      options={options}
                      onChange={val =>
                        handleChangeStrategy(val, field.onChange)
                      }
                      disabled={isDisabled}
                      wrapTriggerStyle="flex flex-col grap-y-2 w-full"
                      className="w-full"
                    />
                  </Form.Control>
                  <Form.Message />
                </Form.Item>
              );
            }}
          />
        </div>
      )}

      {isShowPercentage && (
        <>
          <div className="flex items-center gap-x-1">
            <div className={cn(subtitleClass, 'my-5')}>
              {t('form:experiments.define-audience.audience-traffic')}
            </div>
            <Tooltip
              align="start"
              alignOffset={-68}
              content={t(
                'form:experiments.define-audience.audience-traffic-desc'
              )}
              trigger={
                <div className="flex-center size-fit mt-1">
                  <Icon icon={IconInfo} size={'xxs'} color="gray-500" />
                </div>
              }
              className="max-w-[400px]"
            />
          </div>
          <Form.Field
            control={control}
            name={`${rootName}.${strategyName}.audience.percentage`}
            render={({ field }) => {
              return (
                <Form.Item className="flex flex-col flex-1 py-0 w-full">
                  <Form.Control>
                    <div>
                      <div className="flex items-center w-full gap-x-2">
                        {audienceTrafficOptions.map((item, index) => {
                          return (
                            <AudienceSelect
                              key={index}
                              disabled={isDisabled}
                              compact={compact}
                              label={item.label}
                              value={item.value}
                              isActive={
                                item.value === 'custom'
                                  ? isCustomExperiment
                                  : !isCustomExperiment &&
                                    experimentPercentage === item.value
                              }
                              onSelect={handleSelectExperiment}
                            />
                          );
                        })}

                        {isCustomExperiment && (
                          <div className="flex-1 relative">
                            <InputGroup
                              addon={'%'}
                              addonSlot="right"
                              className="w-32 overflow-hidden"
                              addonClassName={cn(
                                'top-[1px] bottom-[1px] right-[1px] translate-x-0 translate-y-0 !flex-center rounded-r-lg bg-gray-200 w-[29px] text-gray-700',
                                bodyText
                              )}
                            >
                              <Input
                                {...field}
                                ref={inputRef}
                                value={
                                  experimentPercentage > 0
                                    ? experimentPercentage
                                    : ''
                                }
                                onWheel={e => e.currentTarget.blur()}
                                onChange={value => field.onChange(value)}
                                type="number"
                                size={compact ? 'sm' : 'md'}
                                className={cn('text-right pl-[5px]', bodyText)}
                              />
                            </InputGroup>
                          </div>
                        )}
                      </div>
                    </div>
                  </Form.Control>
                  <Form.Message />
                </Form.Item>
              );
            }}
          />
          <div className="flex flex-col w-full gap-y-4 typo-para-small leading-[14px] text-gray-600 mt-6">
            <div className="w-full h-3 p-[1px] border border-gray-400 rounded-full ">
              <div
                className={cn('h-full bg-primary-500 rounded-l-full', {
                  'rounded-r-full': experimentPercentage >= 100
                })}
                style={{
                  width: `${experimentPercentage > 100 ? 100 : experimentPercentage}%`
                }}
              />
            </div>
            <div className="flex items-center w-full gap-x-4">
              <div className="flex items-center gap-x-2">
                <div className="flex-center size-5 m-0.5 rounded bg-primary-500" />
                <p>{`${experimentPercentage}% ${t('form:experiments.define-audience.included')}`}</p>
              </div>
              <div className="flex items-center gap-x-2">
                <div className="flex-center size-5 m-0.5 border border-gray-400 rounded bg-gray-100" />
                <p>{`${100 - experimentPercentage}% ${t('form:experiments.define-audience.excluded')}`}</p>
              </div>
            </div>
          </div>

          {experimentPercentage > 0 && Number(experimentPercentage) !== 100 && (
            <div
              className={cn(
                'flex items-center w-full gap-x-2 mt-4 leading-5 text-gray-600 whitespace-nowrap',
                bodyText
              )}
            >
              <Trans
                i18nKey={
                  'form:experiments.define-audience.not-included-allocation'
                }
                values={{
                  percent: `${100 - experimentPercentage}%`
                }}
                components={{
                  highlight: (
                    <div
                      className={cn(
                        'flex-center size-fit rounded-lg leading-5 text-gray-700 bg-gray-additional-2',
                        compact ? 'p-2' : 'p-3',
                        bodyText
                      )}
                    />
                  ),
                  select: (
                    <Form.Field
                      control={control}
                      name={`${rootName}.${strategyName}.audience.defaultVariation`}
                      render={({ field }) => (
                        <Form.Item className="flex flex-col flex-1 py-0 w-full">
                          <Form.Control>
                            <Dropdown
                              options={options.slice(0, -1)}
                              value={field.value}
                              onChange={field.onChange}
                              disabled={isDisabled}
                              className="w-full"
                              wrapTriggerStyle="flex flex-col grap-y-2 w-full"
                            />
                          </Form.Control>
                          <Form.Message />
                        </Form.Item>
                      )}
                    />
                  )
                }}
              />
            </div>
          )}
          <Divider className="my-5 border-gray-300" />
          <div className="flex items-center gap-x-1">
            <div className={subtitleClass}>
              {variationAllocationLabel ??
                t('form:experiments.define-audience.variation-allocation')}
            </div>
            <Tooltip
              align="start"
              alignOffset={-68}
              content={t(
                'form:experiments.define-audience.variation-allocation-desc'
              )}
              trigger={
                <div className="flex-center size-fit mt-1">
                  <Icon icon={IconInfo} size={'xxs'} color="gray-500" />
                </div>
              }
              className="max-w-[400px]"
            />
          </div>
          <RadioGroup
            disabled={isDisabled}
            value={splitOptionType ?? ''}
            onValueChange={onChangeSplitType}
            className="flex gap-x-6 mt-5 px-1"
          >
            {splitExperimentOptions.map(({ label, value }) => (
              <div key={value} className="flex items-center gap-x-2">
                <RadioGroupItem
                  value={value}
                  id={`${value}-${rootName}`}
                  disabled={isDisabled}
                />
                <label
                  htmlFor={`${value}-${rootName}`}
                  className={cn(
                    'leading-4 text-gray-600',
                    bodyText,
                    isDisabled
                      ? 'cursor-not-allowed pointer-events-none'
                      : 'cursor-pointer'
                  )}
                >
                  {label}
                </label>
              </div>
            ))}
          </RadioGroup>
          <div className="typo-para-small text-gray-500 mt-6">
            {t('form:experiments.define-audience.audience-split')}
          </div>

          <Form.Field
            control={control}
            name={`${rootName}.${strategyName}.variations`}
            render={({ field }) => {
              return (
                <Form.Item className="flex flex-col w-full gap-y-2">
                  <Form.Control>
                    <div>
                      {showPercentageBar && (
                        <div className="flex items-center w-full p-0.5 border border-gray-400 rounded-full">
                          {(field.value as RuleStrategyVariation[])?.map(
                            (item: RuleStrategyVariation, index: number) => (
                              <PercentageBar
                                key={index}
                                weight={item.weight}
                                currentIndex={variationColorIndex(
                                  item.variation,
                                  index
                                )}
                                isRoundedFull={weightedVariationCount === 1}
                              />
                            )
                          )}
                        </div>
                      )}
                      <div className="flex items-center w-full mb-3 mt-5 px-2">
                        <div className="typo-para-small text-gray-500 uppercase flex-1">
                          {t('common:name')}
                        </div>
                        <div className="typo-para-small text-gray-500 uppercase flex-1">
                          {t(`common:percentage`)}
                        </div>
                        {baseline && (
                          <div className="flex items-center justify-end gap-x-1 w-24 typo-para-small text-gray-500 uppercase">
                            {t('form:experiments.baseline')}
                            {baseline.tooltip && (
                              <Tooltip
                                align="end"
                                content={baseline.tooltip}
                                trigger={
                                  <div className="flex-center">
                                    <Icon
                                      icon={IconInfo}
                                      size="xxs"
                                      color="gray-500"
                                    />
                                  </div>
                                }
                                className="max-w-[300px] normal-case"
                              />
                            )}
                          </div>
                        )}
                      </div>
                      <RowGroup baseline={baseline} isDisabled={isDisabled}>
                        {field.value?.map(
                          (rollout: RuleStrategyVariation, index: number) => (
                            <div
                              key={index}
                              className="flex items-start w-full"
                            >
                              <div className="flex-1 min-w-0">
                                <PercentageInput
                                  isDisabled={isDisabled || !splitOptionType}
                                  compact={compact}
                                  variationOptions={variationOptions}
                                  name={`${rootName}.${strategyName}.variations.${index}.weight`}
                                  variationId={rollout.variation}
                                  handleChangeRolloutWeight={value => {
                                    const updated = field.value.map(
                                      (v: RuleStrategyVariation, i: number) =>
                                        i === index
                                          ? { ...v, weight: +value }
                                          : v
                                    );
                                    field.onChange(updated, {
                                      shouldValidate: true
                                    });
                                    handleCheckError(updated);
                                  }}
                                />
                              </div>
                              {baseline && (
                                <div
                                  className={cn(
                                    'flex items-center justify-end w-24',
                                    compact ? 'h-9' : 'h-10'
                                  )}
                                >
                                  <RadioGroupItem
                                    value={rollout.variation}
                                    disabled={
                                      isDisabled ||
                                      !(Number(rollout.weight) > 0)
                                    }
                                    aria-label={t(
                                      'form:experiments.baseline-of',
                                      {
                                        variation: baseline.getName(
                                          rollout.variation
                                        )
                                      }
                                    )}
                                  />
                                </div>
                              )}
                            </div>
                          )
                        )}
                      </RowGroup>
                    </div>
                  </Form.Control>
                  {splitOptionType && <Form.Message />}
                </Form.Item>
              );
            }}
          />
        </>
      )}
    </div>
  );
};

export default Strategy;
