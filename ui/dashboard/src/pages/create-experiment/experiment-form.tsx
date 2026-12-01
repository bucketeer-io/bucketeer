import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  FormProvider,
  SubmitHandler,
  useForm,
  useWatch
} from 'react-hook-form';
import { IconLaunchOutlined } from 'react-icons-material-design';
import { Link, useNavigate } from 'react-router';
import { experimentCreator } from '@api/experiment';
import { yupResolver } from '@hookform/resolvers/yup';
import { useQueryAutoOpsRules } from '@queries/auto-ops-rules';
import { useQueryFeature } from '@queries/feature-details';
import { useQueryGoals } from '@queries/goals';
import { useQueryRollouts } from '@queries/rollouts';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import {
  PAGE_PATH_EXPERIMENTS,
  PAGE_PATH_FEATURE_AUTOOPS,
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES
} from 'constants/routing';
import { useToast, useToggleOpen } from 'hooks';
import { useFeatureFlagsLoader } from 'hooks/use-feature-loading-more';
import useFormSchema from 'hooks/use-form-schema';
import { useUnsavedLeavePage } from 'hooks/use-unsaved-leave-page';
import { useTranslation } from 'i18n';
import {
  audienceLeavesUsersOut,
  earliestScheduleBeforeStop,
  hasWaitingOrRunningRollout,
  listEnrollmentRules,
  reconcileEnrollmentRollout,
  servedVariations,
  toRolloutStrategy,
  variationIndex,
  variationLabel
} from 'utils/experiment-enrollment';
import { cn } from 'utils/style';
import { IconClock, IconInfo } from '@icons';
import EnrollmentRolloutEditor, {
  initialEditorValue
} from 'pages/experiments/enrollment-rollout-editor';
import {
  createExperimentPageSchema,
  EnrollmentEditorValue
} from 'pages/experiments/form-schema';
import CreateFlagForm from 'pages/feature-flags/flags-modal/add-flag-modal/create-flag-form';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import { ReactDatePicker } from 'components/date-time-picker';
import Form from 'components/form';
import Icon from 'components/icon';
import InfoMessage from 'components/info-message';
import Input from 'components/input';
import DialogModal from 'components/modal/dialog';
import TextArea from 'components/textarea';
import { Tooltip } from 'components/tooltip';
import CreateGoalModal from 'elements/create-goal-modal';
import CreateNewOptionButton from 'elements/create-new-option-button';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';
import DropdownMenuWithSearch from 'elements/dropdown-with-search';
import FeatureFlagStatus from 'elements/feature-flag-status';
import SelectedGoalsList from 'elements/selected-goals-list';
import EnrollmentPreview, {
  formatPeriod,
  formatTimestamp
} from './enrollment-preview';
import TargetingRuleField from './targeting-rule-field';

type StartType = 'manual' | 'schedule';

interface ExperimentCreateForm {
  baseVariationId: string;
  name: string;
  description?: string;
  startType: StartType;
  startAt: string;
  stopAt: string;
  featureId: string;
  goalIds: string[];
  ruleId: string | null;
  enrollment?: EnrollmentEditorValue;
}

const CARD = 'flex flex-col w-full p-5 shadow-card rounded-lg bg-white';

const Notice = ({
  children,
  link
}: {
  children: string;
  link?: { to: string; label: string };
}) => (
  <div className="flex items-start justify-between gap-x-3 rounded-lg border-l-4 border-accent-orange-500 bg-accent-orange-50 p-3 typo-para-small text-gray-700">
    <span>{children}</span>
    {link && (
      <Link
        to={link.to}
        target="_blank"
        rel="noopener noreferrer"
        className="flex items-center gap-x-1 shrink-0 font-medium text-gray-800 underline"
      >
        {link.label}
        <Icon icon={IconLaunchOutlined} size="xs" />
      </Link>
    )}
  </div>
);

const EditLink = ({ to }: { to: string }) => {
  const { t } = useTranslation(['form']);
  return (
    <Link
      to={to}
      target="_blank"
      rel="noopener noreferrer"
      className="flex items-center gap-x-1 shrink-0 typo-para-small text-primary-500 hover:underline"
    >
      {t('experiments.edit')}
      <Icon icon={IconLaunchOutlined} size="xs" />
    </Link>
  );
};

const ExperimentForm = () => {
  const { t } = useTranslation(['form', 'common', 'message', 'table']);
  const { notify, errorNotify } = useToast();
  const navigate = useNavigate();
  const formSchema = useFormSchema(createExperimentPageSchema);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const editable = can(consoleAccount!, 'experiment:write');

  const [
    isOpenCreateGoalModal,
    onOpenCreateGoalModal,
    onHiddenCreateGoalModal
  ] = useToggleOpen(false);
  const [
    isOpenCreateFlagModal,
    onOpenCreateFlagModal,
    onHiddenCreateFlagModal
  ] = useToggleOpen(false);

  const form = useForm<ExperimentCreateForm>({
    resolver: yupResolver(formSchema),
    defaultValues: {
      name: '',
      baseVariationId: '',
      description: '',
      startType: 'manual',
      startAt: '',
      stopAt: '',
      featureId: '',
      goalIds: [],
      ruleId: null
    },
    mode: 'onChange'
  });

  const {
    formState: { isDirty, isSubmitting, isValid }
  } = form;
  useUnsavedLeavePage({ isShow: isDirty && !isSubmitting });

  const featureId = useWatch({ control: form.control, name: 'featureId' });
  const ruleId = useWatch({ control: form.control, name: 'ruleId' });
  const rollout = useWatch({
    control: form.control,
    name: 'enrollment.rolloutStrategy'
  });
  const baseVariationId = useWatch({
    control: form.control,
    name: 'baseVariationId'
  });
  const name = useWatch({ control: form.control, name: 'name' });
  const goalIds = useWatch({ control: form.control, name: 'goalIds' });
  const startAt = useWatch({ control: form.control, name: 'startAt' });
  const stopAt = useWatch({ control: form.control, name: 'stopAt' });

  const { data: featureData, refetch: refetchFeature } = useQueryFeature({
    params: { id: featureId, environmentId: currentEnvironment.id },
    enabled: Boolean(featureId),
    staleTime: 0
  });
  const feature = featureData?.feature;

  const flagOff = feature ? !feature.enabled : false;

  const operationParams = {
    cursor: String(0),
    environmentId: currentEnvironment.id,
    featureIds: featureId ? [featureId] : []
  };
  const {
    data: rolloutCollection,
    isLoading: rolloutsLoading,
    refetch: refetchRollouts
  } = useQueryRollouts({
    params: operationParams,
    enabled: Boolean(featureId)
  });
  const {
    data: operationCollection,
    isLoading: operationsLoading,
    refetch: refetchOperations
  } = useQueryAutoOpsRules({
    params: operationParams,
    enabled: Boolean(featureId)
  });

  // React Query refetches on visibilitychange only, which does not fire when
  // the user returns from another window. The flag and the operations that
  // block it can both change there.
  useEffect(() => {
    if (!featureId) return;
    const onFocus = () => {
      refetchFeature({ cancelRefetch: false });
      refetchRollouts({ cancelRefetch: false });
      refetchOperations({ cancelRefetch: false });
    };
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [featureId, refetchFeature, refetchRollouts, refetchOperations]);

  const rolloutBlocks = hasWaitingOrRunningRollout(
    rolloutCollection?.progressiveRollouts
  );
  const scheduleAt = earliestScheduleBeforeStop(
    operationCollection?.autoOpsRules,
    Number(stopAt)
  );
  const scheduleBlocks = scheduleAt > 0;

  const {
    allAvailableFlags,
    remainingFlagOptions,
    isLoadingMore,
    isSearching: isSearchingFeature,
    isInitialLoading: isLoadingFeature,
    hasMore,
    onSearchChange,
    loadMore,
    refetch: refetchFlags
  } = useFeatureFlagsLoader({
    environmentId: currentEnvironment.id,
    selectedFlagIds: featureId ? [featureId] : [],
    filterSelected: true
  });
  // A flag enabled or disabled in another window changes which flags can be
  // chosen.
  useEffect(() => {
    const onFocus = () => refetchFlags({ cancelRefetch: false });
    window.addEventListener('focus', onFocus);
    return () => window.removeEventListener('focus', onFocus);
  }, [refetchFlags]);

  const featureFlagOptions = useMemo(
    () =>
      allAvailableFlags.map(item => ({
        value: item.id,
        label: item.name,
        enabled: item.enabled,
        disabled: !item.enabled || item.id === featureId
      })),
    [allAvailableFlags, featureId]
  );

  const { data: goalCollection, isLoading: isLoadingGoals } = useQueryGoals({
    params: { cursor: String(0), environmentId: currentEnvironment.id }
  });
  const goalOptions = useMemo(
    () =>
      goalCollection?.goals
        ?.filter(item => !item.archived && item.connectionType !== 'OPERATION')
        .map(item => ({ label: item.name, value: item.id })) || [],
    [goalCollection]
  );
  const getGoalName = useCallback(
    (id: string) => goalOptions.find(goal => goal.value === id)?.label || id,
    [goalOptions]
  );

  const choices = useMemo(
    () =>
      feature
        ? listEnrollmentRules({
            rules: feature.rules,
            defaultStrategy: feature.defaultStrategy
          })
        : [],
    [feature]
  );
  const selected = choices.find(choice => choice.ruleId === ruleId);

  const [flagUpdate, setFlagUpdate] = useState<{
    ruleRemoved: boolean;
  } | null>(null);
  const seenVersion = useRef<{ id: string; version: number } | null>(null);

  useEffect(() => {
    if (!feature) return;
    const seen = seenVersion.current;
    seenVersion.current = { id: feature.id, version: feature.version };
    if (!seen || seen.id !== feature.id || seen.version === feature.version) {
      return;
    }
    const variationIds = feature.variations.map(variation => variation.id);
    const currentRuleId = form.getValues('ruleId');
    const ruleRemoved =
      currentRuleId !== null &&
      !choices.some(choice => choice.ruleId === currentRuleId);
    if (ruleRemoved) {
      form.setValue('ruleId', null, { shouldValidate: true });
      form.setValue('enrollment', undefined, { shouldValidate: true });
      form.setValue('baseVariationId', '', { shouldValidate: true });
    } else {
      const current = form.getValues('enrollment');
      if (current) {
        const next = reconcileEnrollmentRollout(
          current.rolloutStrategy,
          variationIds
        );
        if (next !== current.rolloutStrategy) {
          form.setValue(
            'enrollment',
            { ...current, rolloutStrategy: next },
            { shouldDirty: true, shouldValidate: true }
          );
        }
      }
      if (!variationIds.includes(form.getValues('baseVariationId'))) {
        form.setValue('baseVariationId', '', { shouldValidate: true });
      }
    }
    setFlagUpdate({ ruleRemoved });
  }, [feature, choices, form]);
  const served = servedVariations(rollout?.variations);
  const audiencePercentage = Number(rollout?.audience?.percentage ?? 0);

  useEffect(() => {
    if (form.getValues('baseVariationId')) form.trigger('baseVariationId');
  }, [rollout, form]);

  const splits = served.map(item => ({
    id: item.variation,
    name: variationLabel(feature?.variations, item.variation),
    colorIndex: variationIndex(feature?.variations, item.variation),
    percent: Number(item.weight)
  }));
  const leavesUsersOut = audienceLeavesUsersOut(audiencePercentage);
  const outsideLabel = variationLabel(
    feature?.variations,
    rollout?.audience?.defaultVariation ?? ''
  );

  const targetingPath = `/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${featureId}${PAGE_PATH_FEATURE_TARGETING}`;
  const operationsPath = `/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${featureId}${PAGE_PATH_FEATURE_AUTOOPS}`;

  const resetRule = (nextFeatureId: string) => {
    setFlagUpdate(null);
    form.setValue('featureId', nextFeatureId, {
      shouldDirty: true,
      shouldValidate: true
    });
    form.setValue('ruleId', null, { shouldValidate: true });
    form.setValue('enrollment', undefined, { shouldValidate: true });
    form.setValue('baseVariationId', '', { shouldValidate: true });
  };

  const selectRule = (nextRuleId: string) => {
    if (!feature || nextRuleId === form.getValues('ruleId')) return;
    setFlagUpdate(null);
    form.setValue('ruleId', nextRuleId, {
      shouldDirty: true,
      shouldValidate: true
    });
    const choice = choices.find(item => item.ruleId === nextRuleId);
    const next = initialEditorValue(feature.variations, choice?.strategy);
    form.setValue('enrollment', next, {
      shouldDirty: true,
      shouldValidate: true
    });
    const nextServed = servedVariations(next.rolloutStrategy.variations);
    if (!nextServed.some(item => item.variation === baseVariationId)) {
      form.setValue('baseVariationId', nextServed[0]?.variation ?? '', {
        shouldDirty: true,
        shouldValidate: true
      });
    }
  };

  const onBack = useCallback(
    () => navigate(`/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}`),
    [currentEnvironment, navigate]
  );

  const onSubmit: SubmitHandler<ExperimentCreateForm> = async values => {
    if (
      values.ruleId === null ||
      !values.enrollment ||
      rolloutBlocks ||
      scheduleBlocks
    ) {
      return;
    }
    try {
      const resp = await experimentCreator({
        environmentId: currentEnvironment.id,
        featureId: values.featureId,
        goalIds: values.goalIds,
        name: values.name,
        description: values.description,
        baseVariationId: values.baseVariationId,
        startAt: Math.floor(Number(values.startAt)).toString(),
        stopAt: Math.floor(Number(values.stopAt)).toString(),
        enrollmentTarget: {
          ruleId: values.ruleId,
          rolloutStrategy: toRolloutStrategy(values.enrollment.rolloutStrategy)
        }
      });
      if (resp) {
        notify({
          message: t('message:collection-action-success', {
            collection: t('common:source-type.experiment'),
            action: t('common:created')
          })
        });
        navigate(
          `/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}/${resp.experiment.id}/results`
        );
      }
    } catch (error) {
      errorNotify(error);
    }
  };

  const blocked =
    !editable ||
    !isDirty ||
    !isValid ||
    flagOff ||
    rolloutBlocks ||
    scheduleBlocks ||
    rolloutsLoading ||
    operationsLoading;

  const ruleTitle = selected
    ? selected.isDefault
      ? t('targeting.default-rule')
      : t('table:feature-flags.rule-index', { index: selected.ruleIndex })
    : '';

  const hasNotices =
    Boolean(flagUpdate) ||
    flagOff ||
    Boolean(feature && (rolloutBlocks || scheduleBlocks));

  return (
    <FormProvider {...form}>
      <Form
        onSubmit={form.handleSubmit(onSubmit)}
        className="flex flex-col gap-y-6"
      >
        <div className="grid grid-cols-1 items-start gap-8 xl:grid-cols-[minmax(0,1fr)_380px]">
          <div className="flex flex-col gap-y-6 min-w-0">
            <div className={CARD}>
              <p className="typo-head-bold-small text-gray-800">
                {t('general-info')}
              </p>
              <Form.Field
                control={form.control}
                name="name"
                render={({ field }) => (
                  <Form.Item>
                    <Form.Label required>{t('common:name')}</Form.Label>
                    <Form.Control>
                      <Input
                        placeholder={t('placeholder-name')}
                        {...field}
                        name="experiment-name"
                      />
                    </Form.Control>
                    <Form.Message />
                  </Form.Item>
                )}
              />
              <Form.Field
                control={form.control}
                name="description"
                render={({ field }) => (
                  <Form.Item>
                    <Form.Label optional>{t('description')}</Form.Label>
                    <Form.Control>
                      <TextArea
                        placeholder={t('placeholder-desc')}
                        rows={3}
                        {...field}
                      />
                    </Form.Control>
                    <Form.Message />
                  </Form.Item>
                )}
              />
              <div className="flex w-full items-center gap-x-4">
                <Form.Field
                  control={form.control}
                  name="startAt"
                  render={({ field }) => (
                    <Form.Item className="flex h-full flex-1 flex-col self-stretch">
                      <Form.Label required>{t('start-at')}</Form.Label>
                      <Form.Control>
                        <ReactDatePicker
                          dateFormat="yyyy/MM/dd"
                          showTimeSelect={false}
                          iconPosition="left"
                          selected={
                            field.value ? new Date(+field.value * 1000) : null
                          }
                          onChange={date => {
                            if (!date) return;
                            field.onChange(new Date(date).getTime() / 1000);
                            form.trigger('startAt');
                          }}
                        />
                      </Form.Control>
                      <Form.Message />
                    </Form.Item>
                  )}
                />
                <Form.Field
                  control={form.control}
                  name="startAt"
                  render={({ field }) => (
                    <Form.Item className="flex h-full flex-1 flex-col self-stretch">
                      <Form.Label required>{t('experiments.time')}</Form.Label>
                      <Form.Control>
                        <ReactDatePicker
                          dateFormat="HH:mm"
                          showTimeSelect
                          showTimeSelectOnly
                          iconPosition="left"
                          placeholderText={t('select-time')}
                          icon={
                            <Icon
                              icon={IconClock}
                              color="gray-600"
                              className="flex-center"
                            />
                          }
                          selected={
                            field.value ? new Date(+field.value * 1000) : null
                          }
                          onChange={date => {
                            if (!date) return;
                            field.onChange(new Date(date).getTime() / 1000);
                            form.trigger('startAt');
                          }}
                        />
                      </Form.Control>
                      <Form.Message />
                    </Form.Item>
                  )}
                />
              </div>
              <div className="flex w-full items-center gap-x-4">
                <Form.Field
                  control={form.control}
                  name="stopAt"
                  render={({ field }) => (
                    <Form.Item className="flex h-full flex-1 flex-col self-stretch">
                      <Form.Label required>{t('end-at')}</Form.Label>
                      <Form.Control>
                        <ReactDatePicker
                          dateFormat="yyyy/MM/dd"
                          showTimeSelect={false}
                          iconPosition="left"
                          selected={
                            field.value ? new Date(+field.value * 1000) : null
                          }
                          onChange={date => {
                            if (!date) return;
                            field.onChange(new Date(date).getTime() / 1000);
                            form.trigger('stopAt');
                          }}
                        />
                      </Form.Control>
                      <Form.Message />
                    </Form.Item>
                  )}
                />
                <Form.Field
                  control={form.control}
                  name="stopAt"
                  render={({ field }) => (
                    <Form.Item className="flex h-full flex-1 flex-col self-stretch">
                      <Form.Label required>{t('experiments.time')}</Form.Label>
                      <Form.Control>
                        <ReactDatePicker
                          dateFormat="HH:mm"
                          showTimeSelect
                          showTimeSelectOnly
                          iconPosition="left"
                          placeholderText={t('select-time')}
                          icon={
                            <Icon
                              icon={IconClock}
                              color="gray-600"
                              className="flex-center"
                            />
                          }
                          selected={
                            field.value ? new Date(+field.value * 1000) : null
                          }
                          onChange={date => {
                            if (!date) return;
                            field.onChange(new Date(date).getTime() / 1000);
                            form.trigger('stopAt');
                          }}
                        />
                      </Form.Control>
                      <Form.Message />
                    </Form.Item>
                  )}
                />
              </div>
            </div>
            <div className={CARD}>
              <p className="typo-head-bold-small text-gray-800 mb-1">
                {t('experiments.flag-and-targeting')}
              </p>
              <p className="typo-para-small text-gray-500">
                {t('experiments.flag-off')}
              </p>
              <Form.Field
                control={form.control}
                name="featureId"
                render={({ field }) => (
                  <Form.Item>
                    <Form.Label required>{t('common:flag')}</Form.Label>
                    <div className="flex items-center gap-x-3">
                      <div className="flex-1 min-w-0">
                        <Form.Control>
                          <DropdownMenuWithSearch
                            hidden={isOpenCreateFlagModal}
                            isLoading={isLoadingFeature}
                            isLoadingMore={isLoadingMore}
                            isSearching={isSearchingFeature}
                            isHasMore={hasMore || isLoadingMore}
                            onSearchChange={onSearchChange}
                            onHasMoreOptions={loadMore}
                            placeholder={t('experiments.select-flag')}
                            label={
                              featureFlagOptions.find(
                                item => item.value === field.value
                              )?.label || ''
                            }
                            options={remainingFlagOptions.map(option => ({
                              ...option,
                              disabled:
                                featureFlagOptions.find(
                                  item => item.value === option.value
                                )?.disabled ?? option.disabled
                            }))}
                            selectedOptions={[field.value]}
                            additionalElement={item => (
                              <FeatureFlagStatus
                                status={t(
                                  item.enabled
                                    ? 'experiments.on'
                                    : 'experiments.off'
                                )}
                                enabled={item.enabled as boolean}
                              />
                            )}
                            createNewOption={
                              <CreateNewOptionButton
                                text={t('common:create-a-new-flag')}
                                onClick={onOpenCreateFlagModal}
                              />
                            }
                            onSelectOption={value => {
                              const id = String(value);
                              const chosen = allAvailableFlags.find(
                                item => item.id === id
                              );
                              if (!chosen?.enabled) return;
                              resetRule(id);
                            }}
                          />
                        </Form.Control>
                      </div>
                      {feature && <EditLink to={targetingPath} />}
                    </div>
                    <Form.Message />
                  </Form.Item>
                )}
              />

              {hasNotices && (
                <div className="flex flex-col gap-y-3">
                  {flagUpdate && (
                    <InfoMessage
                      isToggleable={false}
                      title={t('experiments.flag-updated')}
                      description={t(
                        flagUpdate.ruleRemoved
                          ? 'experiments.flag-updated-rule-removed'
                          : 'experiments.flag-updated-desc'
                      )}
                    />
                  )}
                  {flagOff && (
                    <Notice>{t('experiments.flag-turned-off')}</Notice>
                  )}
                  {feature && rolloutBlocks && (
                    <Notice
                      link={{
                        to: operationsPath,
                        label: t('experiments.view-operations')
                      }}
                    >
                      {t('experiments.progressive-rollout-block')}
                    </Notice>
                  )}
                  {feature && scheduleBlocks && (
                    <Notice
                      link={{
                        to: operationsPath,
                        label: t('experiments.view-operations')
                      }}
                    >
                      {t('experiments.schedule-block', {
                        time: formatTimestamp(String(scheduleAt))
                      })}
                    </Notice>
                  )}
                </div>
              )}

              {feature && (
                <>
                  <Form.Field
                    control={form.control}
                    name="ruleId"
                    render={() => (
                      <Form.Item>
                        <div className="flex items-center justify-between gap-x-3">
                          <Form.Label required>
                            {t('experiments.targeting-rule')}
                          </Form.Label>
                          <Link
                            to={targetingPath}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="flex items-center gap-x-1 shrink-0 typo-para-small text-primary-500 hover:underline"
                          >
                            {t('experiments.edit-rules')}
                            <Icon icon={IconLaunchOutlined} size="xs" />
                          </Link>
                        </div>
                        <p className="mb-2 typo-para-small text-gray-500">
                          {t('experiments.targeting-rule-hint')}
                        </p>
                        <TargetingRuleField
                          feature={feature}
                          choices={choices}
                          ruleId={ruleId}
                          targetingPath={targetingPath}
                          onSelect={selectRule}
                        />
                        <Form.Message />
                      </Form.Item>
                    )}
                  />
                </>
              )}
            </div>

            {feature && selected && rollout && (
              <div className={CARD}>
                <p className="typo-head-bold-small text-gray-800 mb-1">
                  {t('experiments.rollout-variation-split')}
                </p>
                <p className="mb-4 typo-para-small text-gray-500">
                  {t('experiments.serves-from-start', { rule: ruleTitle })}
                </p>
                <EnrollmentRolloutEditor
                  variations={feature.variations}
                  isDisabled={!editable}
                  baseline={{
                    value: baseVariationId,
                    onChange: id =>
                      form.setValue('baseVariationId', id, {
                        shouldDirty: true,
                        shouldValidate: true
                      })
                  }}
                />
                {form.formState.errors.baseVariationId?.message && (
                  <p className="mt-2 typo-para-small text-accent-red-500">
                    {form.formState.errors.baseVariationId.message}
                  </p>
                )}
              </div>
            )}

            <div className={CARD}>
              <p className="typo-head-bold-small text-gray-800">
                {t('common:goals')}
              </p>
              <Form.Field
                control={form.control}
                name="goalIds"
                render={({ field }) => (
                  <Form.Item>
                    <Form.Label required className="relative w-fit">
                      {t('common:goals')}
                      <Tooltip
                        align="start"
                        alignOffset={-52}
                        content={t('experiments.goals-tooltip')}
                        trigger={
                          <div className="flex-center absolute top-0 -right-6">
                            <Icon icon={IconInfo} size="xs" color="gray-500" />
                          </div>
                        }
                        className="max-w-[300px]"
                      />
                    </Form.Label>
                    <Form.Control>
                      <DropdownMenuWithSearch
                        isMultiselect
                        hidden={isOpenCreateGoalModal}
                        isLoading={isLoadingGoals}
                        placeholder={t('experiments.select-goal')}
                        label={
                          field.value?.length
                            ? t('experiments.goals-selected', {
                                count: field.value.length
                              })
                            : ''
                        }
                        options={goalOptions}
                        selectedOptions={field.value}
                        createNewOption={
                          <CreateNewOptionButton
                            text={t('common:create-a-new-goal')}
                            onClick={onOpenCreateGoalModal}
                          />
                        }
                        onSelectOption={value => {
                          const id = String(value);
                          const exists = field.value?.includes(id);
                          field.onChange(
                            exists
                              ? field.value.filter(item => item !== id)
                              : [...field.value, id]
                          );
                        }}
                      />
                    </Form.Control>
                    <SelectedGoalsList
                      goalIds={field.value}
                      getGoalName={getGoalName}
                      editable
                      onRemove={id =>
                        field.onChange(field.value.filter(item => item !== id))
                      }
                      onSetPrimary={id =>
                        field.onChange([
                          id,
                          ...field.value.filter(item => item !== id)
                        ])
                      }
                    />
                    <Form.Message />
                  </Form.Item>
                )}
              />
            </div>
          </div>

          <div className={cn('xl:sticky xl:top-6')}>
            {selected && rollout && feature ? (
              <EnrollmentPreview
                name={name}
                featureName={feature.name}
                audience={{
                  ruleTitle,
                  isDefault: selected.isDefault,
                  percentage: audiencePercentage,
                  outsideLabel,
                  leavesUsersOut
                }}
                splits={splits}
                baselineId={baseVariationId}
                goals={(goalIds ?? []).map(id => ({
                  id,
                  name: getGoalName(id)
                }))}
                period={formatPeriod(startAt, stopAt)}
              />
            ) : (
              <div className="rounded-lg bg-gray-100 p-4 typo-para-small text-gray-600">
                {t('experiments.preview-needs-rollout')}
              </div>
            )}
          </div>
        </div>

        <ButtonBar
          className="!border-0 p-0"
          primaryButton={
            <Button type="button" variant="secondary" onClick={onBack}>
              {t('common:cancel')}
            </Button>
          }
          secondaryButton={
            <DisabledButtonTooltip
              hidden={editable}
              trigger={
                <Button type="submit" disabled={blocked} loading={isSubmitting}>
                  {t('experiments.create-experiment')}
                </Button>
              }
            />
          }
        />
      </Form>
      {isOpenCreateGoalModal && (
        <CreateGoalModal
          isOpen={isOpenCreateGoalModal}
          onClose={onHiddenCreateGoalModal}
          onCompleted={goal => {
            form.setValue(
              'goalIds',
              [...(form.getValues('goalIds') || []), goal.id],
              {
                shouldDirty: true,
                shouldValidate: true
              }
            );
          }}
        />
      )}
      {isOpenCreateFlagModal && (
        <DialogModal
          className="max-h-[90vh] h-full w-full max-w-[850px] overflow-hidden"
          title={t('common:new-flag')}
          isOpen={isOpenCreateFlagModal}
          onClose={onHiddenCreateFlagModal}
        >
          <CreateFlagForm
            className="flex h-full max-h-[90vh] flex-1 flex-col overflow-auto pb-[170px] small-scroll"
            onClose={onHiddenCreateFlagModal}
            onCompleted={flag => {
              if (flag.enabled) resetRule(flag.id);
            }}
          />
        </DialogModal>
      )}
    </FormProvider>
  );
};

export default ExperimentForm;
