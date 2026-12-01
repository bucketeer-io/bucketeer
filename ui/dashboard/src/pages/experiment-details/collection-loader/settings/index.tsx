import { useEffect, useMemo } from 'react';
import {
  FormProvider,
  SubmitHandler,
  useForm,
  useFormContext,
  useWatch
} from 'react-hook-form';
import { IconLaunchOutlined } from 'react-icons-material-design';
import { Link } from 'react-router';
import { experimentUpdater, ExperimentUpdaterParams } from '@api/experiment';
import { yupResolver } from '@hookform/resolvers/yup';
import { useQueryGoals } from '@queries/goals';
import { useMutation } from '@tanstack/react-query';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import { EXPERIMENT_ITERATION_ENABLED } from 'configs';
import {
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES,
  PAGE_PATH_GOALS
} from 'constants/routing';
import { useToast } from 'hooks';
import useFormSchema from 'hooks/use-form-schema';
import { useUnsavedLeavePage } from 'hooks/use-unsaved-leave-page';
import { useTranslation } from 'i18n';
import { Experiment, Feature } from '@types';
import {
  hasEnrollment,
  reconcileEnrollmentRollout,
  toRolloutStrategy,
  variationIndex,
  variationLabel
} from 'utils/experiment-enrollment';
import { experimentEditorValue } from 'pages/experiments/enrollment-rollout-editor';
import {
  EnrollmentEditorValue,
  experimentSettingsSchema
} from 'pages/experiments/form-schema';
import Button from 'components/button';
import { ReactDatePicker } from 'components/date-time-picker';
import Form from 'components/form';
import Icon from 'components/icon';
import Input from 'components/input';
import TextArea from 'components/textarea';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';
import SelectedGoalsList from 'elements/selected-goals-list';
import VariationLabel from 'elements/variation-label';
import EnrollmentPanel from './enrollment-panel';
import ExperimentPreview from './experiment-preview';
import StopExperimentCard from './stop-experiment-card';

export interface ExperimentSettingsForm {
  id?: string;
  baseVariationId: string;
  name: string;
  description?: string;
  startAt: string;
  stopAt: string;
  startType: 'manual' | 'schedule';
  featureId: string;
  goalIds: string[];
  enrollment?: EnrollmentEditorValue;
}

const CARD = 'flex flex-col w-full gap-y-4 p-5 shadow-card rounded-lg bg-white';

const ReadOnlyFlag = ({
  experiment,
  feature,
  targetingPath,
  baselineError
}: {
  experiment: Experiment;
  feature?: Feature;
  targetingPath: string;
  baselineError?: string;
}) => {
  const { t } = useTranslation(['form', 'common']);
  const variations = feature?.variations ?? experiment.variations ?? [];

  return (
    <div className={CARD}>
      <p className="text-gray-800 typo-head-bold-small">{t('common:flag')}</p>
      <div className="flex flex-col gap-y-1">
        <p className="typo-para-small text-gray-600">{t('common:flag')}</p>
        <Link
          to={targetingPath}
          target="_blank"
          rel="noopener noreferrer"
          className="flex items-center gap-x-1 w-fit typo-para-medium text-primary-500 hover:underline"
        >
          <span className="break-all">
            {feature?.name || experiment.featureId}
          </span>
          <Icon icon={IconLaunchOutlined} size="xs" />
        </Link>
      </div>
      <div className="flex flex-col gap-y-1">
        <p className="typo-para-small text-gray-600">
          {t('experiments.base-variation')}
        </p>
        <VariationLabel
          label={variationLabel(variations, experiment.baseVariationId)}
          index={variationIndex(variations, experiment.baseVariationId)}
        />
        {baselineError && (
          <p className="typo-para-small text-accent-red-500 mt-0.5">
            {baselineError}
          </p>
        )}
      </div>
    </div>
  );
};

const PeriodField = ({
  name,
  label,
  isDisabled
}: {
  name: 'startAt' | 'stopAt';
  label: string;
  isDisabled?: boolean;
}) => {
  const { t } = useTranslation(['form']);
  const editable = can(useAuth().consoleAccount!, 'experiment:write');
  const { trigger } = useFormContext<ExperimentSettingsForm>();
  return (
    <div className="flex items-center w-full gap-x-4">
      {[
        { label, dateFormat: 'yyyy/MM/dd', timeOnly: false },
        { label: t('experiments.time'), dateFormat: 'HH:mm', timeOnly: true }
      ].map(item => (
        <Form.Field
          key={item.dateFormat}
          name={name}
          render={({ field }) => (
            <Form.Item className="flex flex-col flex-1 h-full self-stretch py-0">
              <Form.Label required>{item.label}</Form.Label>
              <Form.Control>
                <ReactDatePicker
                  disabled={!editable || isDisabled}
                  dateFormat={item.dateFormat}
                  showTimeSelect={item.timeOnly}
                  showTimeSelectOnly={item.timeOnly}
                  selected={field.value ? new Date(+field.value * 1000) : null}
                  onChange={date => {
                    if (!date) return;
                    field.onChange(new Date(date).getTime() / 1000);
                    trigger(name);
                  }}
                />
              </Form.Control>
              <Form.Message />
            </Form.Item>
          )}
        />
      ))}
    </div>
  );
};

const WaitingSettings = ({
  experiment,
  feature,
  featureError,
  getGoalName
}: {
  experiment: Experiment;
  feature?: Feature;
  featureError?: boolean;
  getGoalName: (id: string) => string;
}) => {
  const { t } = useTranslation(['form', 'common', 'message']);
  const { notify, errorNotify } = useToast();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const editable = can(consoleAccount!, 'experiment:write');
  const enrollment = experiment.enrollment;
  const isEditingRollout =
    editable && hasEnrollment(enrollment) && Boolean(feature);
  const targetingPath = `/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${experiment.featureId}${PAGE_PATH_FEATURE_TARGETING}`;

  const form = useForm<ExperimentSettingsForm>({
    resolver: yupResolver(useFormSchema(experimentSettingsSchema)),
    defaultValues: {
      id: experiment.id,
      name: experiment.name,
      baseVariationId: experiment.baseVariationId,
      description: experiment.description,
      startAt: experiment.startAt,
      stopAt: experiment.stopAt,
      startType: 'manual',
      featureId: experiment.featureId,
      goalIds: experiment.goalIds
    },
    mode: 'onChange'
  });

  const {
    formState: { isDirty, isValid, isSubmitting, dirtyFields }
  } = form;
  useUnsavedLeavePage({
    isShow: isDirty && !isSubmitting
  });

  // Fields the user has not touched follow the experiment after a refetch, so
  // a save does not send back values changed elsewhere.
  useEffect(() => {
    (['name', 'description', 'startAt', 'stopAt'] as const).forEach(key => {
      if (form.getFieldState(key).isDirty) return;
      form.resetField(key, { defaultValue: experiment[key] });
    });
  }, [experiment, form]);

  // An edited rollout keeps its weights, since mixing them with fetched ones
  // would break the split, and only follows the variations of the flag.
  useEffect(() => {
    if (!isEditingRollout || !feature || !hasEnrollment(enrollment)) return;
    if (form.getFieldState('enrollment').isDirty) {
      const current = form.getValues('enrollment');
      if (!current) return;
      const next = reconcileEnrollmentRollout(
        current.rolloutStrategy,
        feature.variations.map(variation => variation.id)
      );
      if (next !== current.rolloutStrategy) {
        form.setValue(
          'enrollment',
          { ...current, rolloutStrategy: next },
          { shouldDirty: true, shouldValidate: true }
        );
      }
      return;
    }
    form.reset(
      {
        ...form.formState.defaultValues,
        enrollment: experimentEditorValue(
          feature.variations,
          enrollment.rolloutStrategy
        )
      },
      { keepDirtyValues: true }
    );
  }, [isEditingRollout, feature, enrollment, form]);

  const [name, description, startAt, stopAt, editedRollout] = useWatch({
    control: form.control,
    name: [
      'name',
      'description',
      'startAt',
      'stopAt',
      'enrollment.rolloutStrategy'
    ]
  });
  useEffect(() => {
    if (editedRollout) form.trigger('baseVariationId');
  }, [editedRollout, form]);
  const mutationState = useMutation({
    mutationFn: async (params: ExperimentUpdaterParams) => {
      return experimentUpdater(params);
    },
    onSuccess: () => {
      notify({
        message: t('message:collection-action-success', {
          collection: t('common:source-type.experiment'),
          action: t('common:updated')
        })
      });
      mutationState.reset();
      form.reset(form.getValues());
    },
    onError: error => errorNotify(error)
  });

  const onSubmit: SubmitHandler<ExperimentSettingsForm> = async values => {
    const rolloutChanged =
      isEditingRollout &&
      hasEnrollment(enrollment) &&
      values.enrollment &&
      dirtyFields.enrollment;
    mutationState.mutate({
      id: values.id,
      name: values.name,
      description: values.description,
      startAt: values.startAt,
      stopAt: values.stopAt,
      environmentId: currentEnvironment.id,
      ...(rolloutChanged
        ? {
            enrollmentTarget: {
              ruleId: enrollment.ruleId,
              rolloutStrategy: toRolloutStrategy(
                values.enrollment!.rolloutStrategy
              )
            }
          }
        : {})
    });
  };

  return (
    <FormProvider {...form}>
      <Form onSubmit={form.handleSubmit(onSubmit)}>
        <div className="flex flex-col w-full gap-y-6">
          <div className="flex items-center w-full justify-between">
            <p className="text-gray-800 typo-head-bold-small">
              {t('common:settings')}
            </p>
            <DisabledButtonTooltip
              hidden={editable}
              trigger={
                <Button
                  type="submit"
                  disabled={!isDirty || !isValid || !editable}
                  loading={mutationState.isPending}
                >
                  {t('common:save')}
                </Button>
              }
            />
          </div>
          <div className="grid grid-cols-1 items-start gap-6 xl:grid-cols-[minmax(0,1fr)_380px]">
            {/* Saving marks the current values as saved, so they hold still
                until the request ends. */}
            <fieldset
              disabled={mutationState.isPending}
              className="flex flex-col w-full min-w-0 gap-y-6"
            >
              <div className={CARD}>
                <p className="text-gray-800 typo-head-bold-small">
                  {t('general-info')}
                </p>
                <Form.Field
                  control={form.control}
                  name="name"
                  render={({ field }) => (
                    <Form.Item className="py-0">
                      <Form.Label required>{t('common:name')}</Form.Label>
                      <Form.Control>
                        <Input
                          placeholder={`${t('placeholder-name')}`}
                          disabled={!editable}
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
                    <Form.Item className="py-0">
                      <Form.Label optional>{t('description')}</Form.Label>
                      <Form.Control>
                        <TextArea
                          placeholder={t('placeholder-desc')}
                          rows={4}
                          disabled={!editable}
                          {...field}
                        />
                      </Form.Control>
                      <Form.Message />
                    </Form.Item>
                  )}
                />
                <PeriodField
                  name="startAt"
                  label={t('start-at')}
                  isDisabled={mutationState.isPending}
                />
                <PeriodField
                  name="stopAt"
                  label={t('end-at')}
                  isDisabled={mutationState.isPending}
                />
              </div>
              <ReadOnlyFlag
                experiment={experiment}
                feature={feature}
                targetingPath={targetingPath}
                baselineError={form.formState.errors.baseVariationId?.message}
              />
              <EnrollmentPanel
                experiment={experiment}
                feature={feature}
                isError={featureError}
                isEditing={isEditingRollout}
                isDisabled={mutationState.isPending}
              />
              <div className={CARD}>
                <p className="text-gray-800 typo-head-bold-small">
                  {t('common:goals')}
                </p>
                <SelectedGoalsList
                  goalIds={experiment.goalIds}
                  getGoalName={getGoalName}
                  getGoalPath={id =>
                    `/${currentEnvironment.urlCode}${PAGE_PATH_GOALS}/${id}`
                  }
                />
              </div>
              {EXPERIMENT_ITERATION_ENABLED && (
                <StopExperimentCard experiment={experiment} />
              )}
            </fieldset>
            <div className="xl:sticky xl:top-6">
              <ExperimentPreview
                experiment={experiment}
                feature={feature}
                getGoalName={getGoalName}
                overrides={{
                  name,
                  description,
                  startAt,
                  stopAt,
                  rollout: editedRollout
                }}
              />
            </div>
          </div>
        </div>
      </Form>
    </FormProvider>
  );
};

const ExperimentSettings = ({
  experiment,
  feature,
  featureError
}: {
  experiment: Experiment;
  feature?: Feature;
  featureError?: boolean;
}) => {
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  const { data: goalCollection } = useQueryGoals({
    params: {
      cursor: String(0),
      environmentId: currentEnvironment.id
    }
  });

  // Goals outside the first page of goals fall back to the experiment's own
  // goals, then to the ID.
  const getGoalName = useMemo(
    () => (id: string) =>
      goalCollection?.goals?.find(goal => goal.id === id)?.name ||
      experiment.goals?.find(goal => goal.id === id)?.name ||
      id,
    [goalCollection, experiment]
  );

  if (['WAITING', 'NOT_STARTED'].includes(experiment.status)) {
    // Each experiment gets its own form, so Save never sends one
    // experiment's values to another.
    return (
      <WaitingSettings
        key={`${currentEnvironment.id}:${experiment.id}`}
        experiment={experiment}
        feature={feature}
        featureError={featureError}
        getGoalName={getGoalName}
      />
    );
  }

  return (
    <div className="flex flex-col w-full max-w-[640px] mx-auto gap-y-6">
      <div className="p-5 shadow-card rounded-lg bg-white">
        <ExperimentPreview
          experiment={experiment}
          feature={feature}
          getGoalName={getGoalName}
        />
      </div>
      {EXPERIMENT_ITERATION_ENABLED && (
        <StopExperimentCard experiment={experiment} />
      )}
    </div>
  );
};

export default ExperimentSettings;
