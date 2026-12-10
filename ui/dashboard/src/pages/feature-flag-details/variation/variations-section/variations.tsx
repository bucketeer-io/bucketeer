import { useCallback, useMemo, useState } from 'react';
import { useFieldArray, useFormContext } from 'react-hook-form';
import { Trans } from 'react-i18next';
import { IconAddOutlined } from 'react-icons-material-design';
import { useHoldoutIndicatorGroups } from 'hooks/use-holdout-indicator-groups';
import { useTranslation } from 'i18n';
import uniqBy from 'lodash/uniqBy';
import { v4 as uuid } from 'uuid';
import {
  AutoOpsRule,
  Experiment,
  Feature,
  OperationStatus,
  OpsEventRateClause,
  Rollout,
  StrategyType
} from '@types';
import {
  heldVariationIds,
  variationHoldReason
} from 'utils/experiment-enrollment';
import {
  findHoldoutFlagTarget,
  isVariationDeleteBlockedByHoldout
} from 'utils/holdout-group';
import { cn } from 'utils/style';
import { IconTrash } from '@icons';
import { FlagVariationPolygon } from 'pages/feature-flags/collection-layout/elements';
import Button from 'components/button';
import ReactCodeEditor from 'components/code-editor';
import ReactCodeEditorModal from 'components/code-editor/code-editor-mode';
import Dropdown from 'components/dropdown';
import Form from 'components/form';
import Icon from 'components/icon';
import Input from 'components/input';
import { Tooltip } from 'components/tooltip';
import { VariationForm } from '../form-schema';

const VariationLabel = ({
  index,
  className,
  specificColor
}: {
  index: number;
  className?: string;
  specificColor?: string;
}) => (
  <div className={cn('flex items-center gap-x-2 text-gray-600', className)}>
    <FlagVariationPolygon index={index} specificColor={specificColor} />
    <Trans
      i18nKey={'form:feature-flags.variation'}
      values={{
        index: `${index + 1}`
      }}
    />
  </div>
);

const Variations = ({
  feature,
  rollouts,
  isRunningExperiment,
  waitingExperiments,
  eventRateOperations,
  editable,
  features
}: {
  feature: Feature;
  rollouts: Rollout[];
  isRunningExperiment?: boolean;
  waitingExperiments?: Experiment[];
  eventRateOperations: AutoOpsRule[];
  editable: boolean;
  features: Feature[];
}) => {
  const { t } = useTranslation(['common', 'form', 'table', 'holdout']);

  // The API rejects deleting a variation a waiting experiment holds.
  const experimentHolding = useCallback(
    (variationId: string) =>
      (waitingExperiments ?? []).find(experiment =>
        heldVariationIds(experiment).includes(variationId)
      ),
    [waitingExperiments]
  );

  // The API rejects deleting the variation a waiting or serving holdout
  // group serves to its held-out users.
  const { groups: holdoutGroups } = useHoldoutIndicatorGroups('ACTIVE');
  const holdoutTarget = useMemo(
    () => findHoldoutFlagTarget(holdoutGroups, feature.id),
    [holdoutGroups, feature.id]
  );

  const {
    control,
    watch,
    trigger,
    formState: { errors }
  } = useFormContext<VariationForm>();
  const [variationSelected, setVariationSelected] = useState<number | null>(
    null
  );
  const { fields, append, remove } = useFieldArray({
    control,
    name: 'variations',
    keyName: 'variationField'
  });

  const offVariation = watch('offVariation');
  const valueSchema = watch('variationValueSchema');

  const enumValueOptions = useMemo(() => {
    if (valueSchema?.type !== 'ENUM') return null;
    return (valueSchema.enumValidator?.values ?? []).map(value => ({
      // Keep empty-string values visible and selectable in the dropdown.
      label: value === '' ? '""' : value,
      value
    }));
  }, [valueSchema]);

  const isBoolean = useMemo(
    () => feature.variationType === 'BOOLEAN',
    [feature]
  );
  const isJSON = useMemo(() => feature.variationType === 'JSON', [feature]);
  const isYAML = useMemo(() => feature.variationType === 'YAML', [feature]);
  const formItemClassName = useMemo(
    () => 'flex flex-col flex-1 py-0 h-full self-stretch',
    []
  );

  const prerequisiteVariationIdsInOtherFlags = useMemo(() => {
    return uniqBy(
      features?.flatMap(item => item.prerequisites),
      'variationId'
    ).map(item => item.variationId);
  }, [features]);

  const ruleVariationIdsInOtherFlags = useMemo(() => {
    const featureRules = features?.flatMap(item => item.rules);
    const variationIds: string[] = [];
    featureRules.forEach(rule => {
      rule.clauses.filter(item => {
        if (item.operator === 'FEATURE_FLAG' && item.attribute === feature.id) {
          variationIds.push(...item.values);
        }
      });
    });
    return [...new Set(variationIds)];
  }, [features]);

  const currentFeatureRuleVariationIds = useMemo(() => {
    if (feature?.rules?.length) {
      const arr: string[] = [];
      feature?.rules.forEach(rule => {
        const { strategy } = rule;
        if (strategy.type === StrategyType.FIXED) {
          arr.push(strategy.fixedStrategy.variation);
        } else if (strategy.type === StrategyType.ROLLOUT) {
          strategy.rolloutStrategy.variations.filter(item => {
            if (item.weight > 0) arr.push(item.variation);
          });
        }
      });
      return [...new Set(arr)];
    }
    return [];
  }, [feature]);

  const onVariationIds = useMemo(() => {
    if (feature?.defaultStrategy) {
      const { fixedStrategy, rolloutStrategy, type } = feature.defaultStrategy;
      if (type === StrategyType.FIXED) return [fixedStrategy.variation];
      if (type === StrategyType.ROLLOUT)
        return rolloutStrategy.variations
          .filter(v => v.weight > 0)
          ?.map(item => item?.variation);
    }
    return [];
  }, [feature]);

  const targetVariationIds = useMemo(() => {
    if (feature?.targets?.length) {
      const ids = feature.targets
        .filter(target => target.users?.length > 0)
        ?.map(item => item.variation);
      return [...new Set(ids)];
    }
    return [];
  }, [feature]);

  const prerequisiteVariationIds = useMemo(() => {
    if (feature?.prerequisites?.length) {
      const ids = feature.prerequisites.map(pre => pre.variationId);
      return [...new Set(ids)];
    }
    return [];
  }, [feature]);

  const rolloutVariationIds = useMemo(
    () => rollouts?.map(item => item.clause.variationId),
    [rollouts]
  );

  const eventRateVariationIds = useMemo(
    () =>
      eventRateOperations
        ?.flatMap(item => item.clauses)
        ?.map(item => (item?.clause as OpsEventRateClause)?.variationId),
    [eventRateOperations]
  );

  const isDisableRemoveBtn = useCallback(
    (variationId: string) => {
      return (
        !editable ||
        isBoolean ||
        isRunningExperiment ||
        fields.length <= 2 ||
        isVariationDeleteBlockedByHoldout(holdoutTarget, variationId) ||
        Boolean(experimentHolding(variationId)) ||
        [
          ...new Set([
            // variatiions in current feature
            offVariation,
            ...onVariationIds,
            ...currentFeatureRuleVariationIds,
            ...targetVariationIds,
            ...prerequisiteVariationIds,
            ...rolloutVariationIds,
            ...eventRateVariationIds,

            // variations in another feature
            ...prerequisiteVariationIdsInOtherFlags,
            ...ruleVariationIdsInOtherFlags
          ])
        ].includes(variationId)
      );
    },
    [
      editable,
      isBoolean,
      fields,
      isRunningExperiment,
      holdoutTarget,
      experimentHolding,
      onVariationIds,
      currentFeatureRuleVariationIds,
      offVariation,
      targetVariationIds,
      prerequisiteVariationIds,
      rolloutVariationIds,
      eventRateVariationIds,
      prerequisiteVariationIdsInOtherFlags,
      ruleVariationIdsInOtherFlags
    ]
  );
  const isProgressiveRolloutsRunningWaiting = (status: OperationStatus) =>
    ['RUNNING', 'WAITING'].includes(status);

  const isDisableAddBtn = useCallback(
    () =>
      !editable ||
      isBoolean ||
      isRunningExperiment ||
      rollouts.filter(item => isProgressiveRolloutsRunningWaiting(item.status))
        ?.length > 0,
    [isBoolean, rollouts, isRunningExperiment, editable]
  );

  const onAddVariation = () => {
    append({
      id: uuid(),
      value: isJSON ? '{}' : '',
      name: '',
      description: ''
    });
  };

  const getTooltipContent = useCallback(
    (variationId: string) => {
      // The holdout comes first: it is the one reason the flag cannot be
      // freed of from this page.
      if (
        holdoutTarget &&
        isVariationDeleteBlockedByHoldout(holdoutTarget, variationId)
      ) {
        return t('holdout:indicators.flag.variation-delete-blocked', {
          name: holdoutTarget.group.name
        });
      }
      const holding = experimentHolding(variationId);
      if (holding) {
        const reason = variationHoldReason(holding, variationId);
        return t(
          reason === 'baseline'
            ? 'form:experiments.variation-delete-baseline'
            : reason === 'outside'
              ? 'form:experiments.variation-delete-outside'
              : 'form:experiments.variation-delete-held',
          { name: holding.name }
        );
      }
      if (onVariationIds.includes(variationId)) {
        return t('table:feature-flags.default-variation-disabled-delete');
      } else if (offVariation === variationId) {
        return t('table:feature-flags.off-variation-disabled-delete');
      } else if (
        [
          ...currentFeatureRuleVariationIds,
          ...targetVariationIds,
          ...prerequisiteVariationIds
        ].includes(variationId)
      ) {
        return t('table:feature-flags.in-used-variation-disabled-delete');
      } else if (
        prerequisiteVariationIdsInOtherFlags.includes(variationId) ||
        ruleVariationIdsInOtherFlags.includes(variationId)
      ) {
        return t('table:feature-flags.in-used-another-flag-disabled-delete');
      }
      return '';
    },
    [
      holdoutTarget,
      experimentHolding,
      offVariation,
      onVariationIds,
      currentFeatureRuleVariationIds,
      targetVariationIds,
      prerequisiteVariationIds,
      ruleVariationIdsInOtherFlags,
      prerequisiteVariationIdsInOtherFlags
    ]
  );

  const reValidVariation = () => {
    if (!errors || !errors?.variations || !errors.variations.length) return;
    errors.variations.map?.((_, index) => {
      trigger(`variations.${index}.value`);
    });
  };

  return (
    <div className="flex flex-col w-full gap-y-6">
      {fields.map((variation, variationIndex) => (
        <div key={variation.variationField} className="flex w-full gap-x-2">
          <div className="flex flex-col w-full gap-y-3">
            <div className="flex items-center gap-x-2">
              <VariationLabel index={variationIndex} />
              {holdoutTarget &&
                isVariationDeleteBlockedByHoldout(
                  holdoutTarget,
                  variation.id
                ) && (
                  <Tooltip
                    asChild={false}
                    align="start"
                    className="max-w-[350px]"
                    content={t(
                      'holdout:indicators.flag.holdout-variation-tooltip',
                      { name: holdoutTarget.group.name }
                    )}
                    trigger={
                      <div className="flex-center w-fit px-2 py-1 typo-para-small rounded whitespace-nowrap bg-accent-blue-50 text-accent-blue-500">
                        {t('holdout:indicators.flag.holdout-variation')}
                      </div>
                    }
                  />
                )}
            </div>
            <div className="flex flex-col w-full gap-y-5">
              <div className="flex items-end w-full gap-x-2">
                {!isJSON && !isYAML && (
                  <Form.Field
                    control={control}
                    name={`variations.${variationIndex}.value`}
                    render={({ field }) => {
                      return (
                        <Form.Item className={cn(formItemClassName)}>
                          <Form.Label required>
                            {t('form:feature-flags.value')}
                          </Form.Label>
                          <Form.Control>
                            {enumValueOptions ? (
                              <Dropdown
                                options={enumValueOptions}
                                value={field.value}
                                // Resolve the label through the options so an
                                // empty-string value shows as '""' instead of
                                // falling back to the placeholder.
                                labelCustom={
                                  enumValueOptions.find(
                                    option => option.value === field.value
                                  )?.label
                                }
                                onChange={value => {
                                  field.onChange(String(value));
                                  reValidVariation();
                                }}
                                disabled={
                                  isBoolean || isRunningExperiment || !editable
                                }
                                placeholder={t('form:feature-flags.value')}
                              />
                            ) : (
                              <Input
                                {...field}
                                onChange={value => {
                                  field.onChange(value);
                                  reValidVariation();
                                }}
                                disabled={
                                  isBoolean || isRunningExperiment || !editable
                                }
                                placeholder={t('form:feature-flags.value')}
                                className="px-3"
                              />
                            )}
                          </Form.Control>
                          <Form.Message />
                        </Form.Item>
                      );
                    }}
                  />
                )}

                <Form.Field
                  control={control}
                  name={`variations.${variationIndex}.name`}
                  render={({ field }) => (
                    <Form.Item className={cn(formItemClassName)}>
                      <Form.Label required>{t('name')}</Form.Label>
                      <Form.Control>
                        <Input
                          {...field}
                          placeholder={t('name')}
                          disabled={isRunningExperiment || !editable}
                        />
                      </Form.Control>
                      <Form.Message />
                    </Form.Item>
                  )}
                />
                <Form.Field
                  control={control}
                  name={`variations.${variationIndex}.description`}
                  render={({ field }) => (
                    <Form.Item className={cn(formItemClassName)}>
                      <Form.Label>{t('form:description')}</Form.Label>
                      <Form.Control>
                        <Input
                          {...field}
                          placeholder={t('form:description')}
                          disabled={isRunningExperiment || !editable}
                        />
                      </Form.Control>
                      <Form.Message />
                    </Form.Item>
                  )}
                />
              </div>
              {(isJSON || isYAML) && (
                <Form.Field
                  control={control}
                  name={`variations.${variationIndex}.value`}
                  render={({ field }) => {
                    return (
                      <Form.Item className={cn(formItemClassName)}>
                        <Form.Label required>
                          {t('form:feature-flags.value')}
                        </Form.Label>
                        <Form.Control>
                          <div className="flex flex-col gap-y-2">
                            <ReactCodeEditor
                              defaultLanguage={isYAML ? 'yaml' : 'json'}
                              value={field.value}
                              onChange={value => {
                                field.onChange(value);
                                reValidVariation();
                              }}
                              onExpand={() =>
                                setVariationSelected(variationIndex)
                              }
                              readOnly={isRunningExperiment || !editable}
                            />
                            <ReactCodeEditorModal
                              isOpen={variationSelected === variationIndex}
                              onClose={() => {
                                setVariationSelected(null);
                              }}
                              defaultLanguage={isYAML ? 'yaml' : 'json'}
                              title={
                                <div className="flex items-center gap-x-2 typo-para-big text-gray-600 font-bold">
                                  <FlagVariationPolygon
                                    index={variationIndex}
                                  />
                                  <Trans
                                    i18nKey={'form:feature-flags.variation'}
                                    values={{
                                      index: `${variationIndex + 1}`
                                    }}
                                  />
                                </div>
                              }
                              value={field.value}
                              onChange={value => {
                                field.onChange(value);
                                reValidVariation();
                              }}
                              readOnly={isRunningExperiment || !editable}
                              error={
                                errors.variations?.[variationIndex]?.value
                                  ?.message as string
                              }
                            />
                          </div>
                        </Form.Control>
                        <Form.Message />
                      </Form.Item>
                    );
                  }}
                />
              )}
            </div>
          </div>
          <Tooltip
            align="end"
            alignOffset={-20}
            content={getTooltipContent(variation.id)}
            trigger={
              <Button
                variant="grey"
                size="icon"
                type="button"
                className="p-0 size-5 self-end mb-4"
                disabled={isDisableRemoveBtn(variation.id)}
                onClick={() => remove(variationIndex)}
              >
                <Icon icon={IconTrash} size="sm" />
              </Button>
            }
            className="max-w-[350px]"
          />
        </div>
      ))}
      <Button
        onClick={onAddVariation}
        variant="text"
        type="button"
        disabled={isDisableAddBtn()}
        className="h-6 px-0 self-start"
      >
        <Icon icon={IconAddOutlined} />
        {t(`form:feature-flags.add-variation`)}
      </Button>
    </div>
  );
};

export default Variations;
