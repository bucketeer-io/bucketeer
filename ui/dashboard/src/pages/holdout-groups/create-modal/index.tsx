import { BaseSyntheticEvent, useCallback, useMemo, useState } from 'react';
import { FormProvider, SubmitHandler, useForm } from 'react-hook-form';
import { holdoutGroupCreator } from '@api/holdout-group';
import { yupResolver } from '@hookform/resolvers/yup';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useToast } from 'hooks';
import useFormSchema, { FormSchemaProps } from 'hooks/use-form-schema';
import { useHoldoutErrorNotify } from 'hooks/use-holdout-error-notify';
import { useUnsavedLeavePage } from 'hooks/use-unsaved-leave-page';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import { getHoldoutGroupComparison } from 'utils/holdout-group';
import { cn } from 'utils/style';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import Divider from 'components/divider';
import Form from 'components/form';
import InfoMessage from 'components/info-message';
import Input from 'components/input';
import SlideModal from 'components/modal/slide';
import { RadioGroup, RadioGroupItem } from 'components/radio';
import TextArea from 'components/textarea';
import {
  HOLDOUT_GROUP_CREATE_MEASUREMENTS,
  holdoutGroupFormSchema,
  HoldoutGroupFormValues,
  HoldoutGroupMeasurement
} from '../form-schema';
import {
  getHoldoutGroupCreateDefaultValues,
  toHoldoutGroupCreatorParams
} from '../form-values';
import AssignmentFields from '../form/assignment-fields';
import GoalsField from '../form/goals-field';
import ScheduleFields from '../form/schedule-fields';

// The form is filled in two steps: who is held out and when, then how the
// group is measured.
type Step = 'GROUP' | 'MEASUREMENT';

const GROUP_STEP_FIELDS: (keyof HoldoutGroupFormValues)[] = [
  'name',
  'description',
  'assignmentType',
  'percentage',
  'segmentId',
  'startAt',
  'stopAt',
  'hasAnalysisPeriod',
  'startAnalysisAt'
];

const createSchema = (props: FormSchemaProps) => holdoutGroupFormSchema(props);

const HoldoutGroupCreateModal = ({
  isOpen,
  onClose,
  onCreated
}: {
  isOpen: boolean;
  onClose: () => void;
  onCreated: (group: HoldoutGroup) => void;
}) => {
  const { t } = useTranslation(['holdout', 'common', 'form', 'message']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { notify } = useToast();
  const holdoutErrorNotify = useHoldoutErrorNotify();
  const formSchema = useFormSchema(createSchema);
  const [step, setStep] = useState<Step>('GROUP');

  const defaultValues = useMemo(() => getHoldoutGroupCreateDefaultValues(), []);

  const form = useForm<HoldoutGroupFormValues>({
    resolver: yupResolver(formSchema),
    defaultValues,
    mode: 'onChange'
  });

  const {
    control,
    watch,
    trigger,
    setValue,
    clearErrors,
    formState: { isDirty, isSubmitting }
  } = form;

  useUnsavedLeavePage({ isShow: isDirty && !isSubmitting });

  const measurement = watch('measurement');
  const comparison = getHoldoutGroupComparison(watch('assignmentType'));
  const bucketeerDescription =
    comparison === 'MATCHED_RANGE'
      ? 'measurement.bucketeer-desc'
      : 'measurement.bucketeer-desc-segment';
  // With a single measurement there is nothing to choose: the step shows what
  // that measurement compares and its goals.
  const hasMeasurementChoice = HOLDOUT_GROUP_CREATE_MEASUREMENTS.length > 1;

  const onNext = useCallback(async () => {
    if (await trigger(GROUP_STEP_FIELDS)) setStep('MEASUREMENT');
  }, [trigger]);

  const onSubmit: SubmitHandler<HoldoutGroupFormValues> = useCallback(
    async values => {
      try {
        const resp = await holdoutGroupCreator(
          toHoldoutGroupCreatorParams(values, currentEnvironment.id)
        );
        notify({
          message: t('message:collection-action-success', {
            collection: t('holdout-group'),
            action: t('common:created')
          })
        });
        onCreated(resp.holdoutGroup);
      } catch (error) {
        holdoutErrorNotify(error);
      }
    },
    [currentEnvironment.id, holdoutErrorNotify, notify, onCreated, t]
  );

  // Enter in a field of the first step moves on instead of submitting a form
  // whose second step was never shown.
  const onFormSubmit = useCallback(
    async (event?: BaseSyntheticEvent) => {
      if (step === 'GROUP') {
        event?.preventDefault();
        return onNext();
      }
      return form.handleSubmit(onSubmit)(event);
    },
    [form, onNext, onSubmit, step]
  );

  return (
    <SlideModal
      title={t('new-holdout-group')}
      isOpen={isOpen}
      onClose={onClose}
    >
      <div className="p-5 pb-28">
        <div className="flex items-center gap-x-2 mb-4 typo-para-small">
          {(['GROUP', 'MEASUREMENT'] as Step[]).map((item, index) => (
            <div key={item} className="flex items-center gap-x-2">
              {index > 0 && <span className="text-gray-400">›</span>}
              <span
                className={cn(
                  'px-2 py-1 rounded',
                  step === item
                    ? 'bg-primary-50 text-primary-500'
                    : 'text-gray-600'
                )}
              >
                {t(
                  item === 'GROUP'
                    ? 'create.step-group'
                    : 'create.step-measurement',
                  { step: index + 1 }
                )}
              </span>
            </div>
          ))}
        </div>
        <FormProvider {...form}>
          <Form onSubmit={onFormSubmit}>
            <div className={cn({ hidden: step !== 'GROUP' })}>
              <p className="text-gray-800 typo-head-bold-small">
                {t('form:general-info')}
              </p>
              <Form.Field
                control={control}
                name="name"
                render={({ field }) => (
                  <Form.Item>
                    <Form.Label required>{t('common:name')}</Form.Label>
                    <Form.Control>
                      <Input
                        placeholder={`${t('form:placeholder-name')}`}
                        {...field}
                        name="holdout-group-name"
                      />
                    </Form.Control>
                    <Form.Message />
                  </Form.Item>
                )}
              />
              <Form.Field
                control={control}
                name="description"
                render={({ field }) => (
                  <Form.Item>
                    <Form.Label optional>{t('form:description')}</Form.Label>
                    <Form.Control>
                      <TextArea
                        placeholder={t('form:placeholder-desc')}
                        rows={3}
                        {...field}
                      />
                    </Form.Control>
                    <Form.Message />
                  </Form.Item>
                )}
              />
              <Divider className="mt-3 mb-4" />
              <p className="text-gray-800 typo-head-bold-small">
                {t('form.assignment')}
              </p>
              <AssignmentFields />
              <InfoMessage
                isToggleable={false}
                title={t('form.assignment-fixed')}
              />
              <Divider className="mt-5 mb-4" />
              <p className="text-gray-800 typo-head-bold-small">
                {t('form.schedule')}
              </p>
              <ScheduleFields />
            </div>
            <div className={cn({ hidden: step !== 'MEASUREMENT' })}>
              <p className="text-gray-800 typo-head-bold-small">
                {t('form.measurement')}
              </p>
              {hasMeasurementChoice ? (
                <p className="typo-para-small text-gray-600 mt-1">
                  {t('form.measurement-desc')}
                </p>
              ) : (
                <p className="typo-para-small text-gray-600 mt-1 mb-3">
                  {t(bucketeerDescription)}
                </p>
              )}
              {hasMeasurementChoice && (
                <Form.Field
                  control={control}
                  name="measurement"
                  render={({ field }) => (
                    <Form.Item>
                      <Form.Control>
                        <RadioGroup
                          value={field.value}
                          onValueChange={value => {
                            setValue(
                              'measurement',
                              value as HoldoutGroupMeasurement,
                              { shouldDirty: true }
                            );
                            clearErrors('goalIds');
                          }}
                          className="flex flex-col gap-y-3"
                        >
                          {HOLDOUT_GROUP_CREATE_MEASUREMENTS.map(item => (
                            <div
                              key={item}
                              className="flex items-start gap-x-2"
                            >
                              <RadioGroupItem
                                value={item}
                                id={`holdout-measurement-${item}`}
                                className="mt-0.5"
                              />
                              <label
                                htmlFor={`holdout-measurement-${item}`}
                                className="flex flex-col gap-y-1 cursor-pointer"
                              >
                                <span className="typo-para-medium text-gray-700">
                                  {t(
                                    item === 'BUCKETEER'
                                      ? 'measurement.bucketeer'
                                      : 'measurement.external'
                                  )}
                                </span>
                                <span className="typo-para-small text-gray-600">
                                  {t(
                                    item === 'EXTERNAL'
                                      ? 'measurement.external-desc'
                                      : bucketeerDescription
                                  )}
                                </span>
                              </label>
                            </div>
                          ))}
                        </RadioGroup>
                      </Form.Control>
                    </Form.Item>
                  )}
                />
              )}
              {measurement === 'BUCKETEER' ? (
                <GoalsField required />
              ) : (
                <InfoMessage
                  isToggleable={false}
                  title={t('measurement.external-title')}
                  description={t('measurement.external-how')}
                />
              )}
            </div>
            <div className="absolute left-0 bottom-0 bg-gray-50 w-full rounded-b-lg">
              <ButtonBar
                primaryButton={
                  step === 'GROUP' ? (
                    <Button type="button" variant="secondary" onClick={onClose}>
                      {t('common:cancel')}
                    </Button>
                  ) : (
                    <Button
                      type="button"
                      variant="secondary"
                      onClick={() => setStep('GROUP')}
                    >
                      {t('create.back')}
                    </Button>
                  )
                }
                secondaryButton={
                  step === 'GROUP' ? (
                    <Button type="button" onClick={onNext}>
                      {t('create.next')}
                    </Button>
                  ) : (
                    <Button type="submit" loading={isSubmitting}>
                      {t('create.submit')}
                    </Button>
                  )
                }
              />
            </div>
          </Form>
        </FormProvider>
      </div>
    </SlideModal>
  );
};

export default HoldoutGroupCreateModal;
