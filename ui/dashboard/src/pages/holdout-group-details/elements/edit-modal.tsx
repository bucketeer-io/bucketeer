import { useCallback, useEffect, useMemo, useState } from 'react';
import { FormProvider, SubmitHandler, useForm } from 'react-hook-form';
import { holdoutGroupUpdater } from '@api/holdout-group';
import { yupResolver } from '@hookform/resolvers/yup';
import { useToast } from 'hooks';
import useFormSchema, { FormSchemaProps } from 'hooks/use-form-schema';
import { useHoldoutErrorNotify } from 'hooks/use-holdout-error-notify';
import { useTranslation } from 'i18n';
import isEqual from 'lodash/isEqual';
import { HoldoutGroup } from '@types';
import {
  canToggleHoldoutGroupAnalysisPeriod,
  getHoldoutGroupEditableFields
} from 'utils/holdout-group';
import {
  holdoutGroupFormSchema,
  HoldoutGroupFormValues
} from 'pages/holdout-groups/form-schema';
import {
  rebaseHoldoutGroupFormValues,
  toHoldoutGroupFormValues,
  toHoldoutGroupUpdaterParams
} from 'pages/holdout-groups/form-values';
import GoalsField from 'pages/holdout-groups/form/goals-field';
import ScheduleFields from 'pages/holdout-groups/form/schedule-fields';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import Divider from 'components/divider';
import Form from 'components/form';
import InfoMessage from 'components/info-message';
import Input from 'components/input';
import SlideModal from 'components/modal/slide';
import TextArea from 'components/textarea';
import AssignmentSummary from './assignment-summary';

// The form that updates a holdout group. A field is enabled only when the
// status of the group lets an update change it.
const EditModal = ({
  isOpen,
  holdoutGroup,
  onClose
}: {
  isOpen: boolean;
  holdoutGroup: HoldoutGroup;
  onClose: () => void;
}) => {
  const { t } = useTranslation(['holdout', 'common', 'form', 'message']);
  const { notify } = useToast();
  const holdoutErrorNotify = useHoldoutErrorNotify();

  // The group the values of the form are based on. The group is read again
  // while the form is open, so it can differ from this one: a transition
  // that happens meanwhile disables the fields its new status no longer
  // accepts, and a value changed elsewhere replaces the one in the form
  // unless the form changed that field too.
  const [baseGroup, setBaseGroup] = useState(holdoutGroup);
  const { status, archived, deleted, goalIds, startAnalysisAt } = holdoutGroup;
  const editable = useMemo(
    () => getHoldoutGroupEditableFields({ status, archived, deleted }),
    [status, archived, deleted]
  );
  const canToggleAnalysisPeriod = useMemo(
    () =>
      canToggleHoldoutGroupAnalysisPeriod({
        status,
        archived,
        deleted,
        startAnalysisAt
      }),
    [status, archived, deleted, startAnalysisAt]
  );
  const lockedGoalIds = useMemo(
    () => (editable.goals === 'ADD_ONLY' ? goalIds || [] : []),
    [editable.goals, goalIds]
  );
  const createSchema = useCallback(
    (props: FormSchemaProps) => holdoutGroupFormSchema(props, { editable }),
    [editable]
  );
  const formSchema = useFormSchema(createSchema);

  const form = useForm<HoldoutGroupFormValues>({
    resolver: yupResolver(formSchema),
    defaultValues: toHoldoutGroupFormValues(baseGroup),
    mode: 'onChange'
  });
  const {
    control,
    watch,
    getValues,
    setValue,
    formState: { isSubmitting }
  } = form;

  useEffect(() => {
    if (holdoutGroup === baseGroup) return;
    const current = getValues();
    const next = rebaseHoldoutGroupFormValues(
      current,
      baseGroup,
      holdoutGroup,
      editable
    );
    (Object.keys(next) as (keyof HoldoutGroupFormValues)[]).forEach(key => {
      if (!isEqual(next[key], current[key])) {
        setValue(key, next[key], { shouldValidate: true });
      }
    });
    setBaseGroup(holdoutGroup);
  }, [holdoutGroup, baseGroup, editable, getValues, setValue]);

  const values = watch();
  const hasChanges = !!toHoldoutGroupUpdaterParams(
    holdoutGroup,
    values,
    editable,
    baseGroup
  );
  const isPeriodEditable =
    editable.startAt || editable.stopAt || editable.startAnalysisAt;

  const onSubmit: SubmitHandler<HoldoutGroupFormValues> = useCallback(
    async formValues => {
      const params = toHoldoutGroupUpdaterParams(
        holdoutGroup,
        formValues,
        editable,
        baseGroup
      );
      if (!params) return;
      try {
        await holdoutGroupUpdater(params);
        notify({
          message: t('message:collection-action-success', {
            collection: t('holdout-group'),
            action: t('common:updated')
          })
        });
        onClose();
      } catch (error) {
        holdoutErrorNotify(error);
      }
    },
    [editable, holdoutErrorNotify, holdoutGroup, notify, onClose, baseGroup, t]
  );

  return (
    <SlideModal title={t('edit.title')} isOpen={isOpen} onClose={onClose}>
      <div className="p-5 pb-28">
        <FormProvider {...form}>
          <Form onSubmit={form.handleSubmit(onSubmit)}>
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
                      disabled={!editable.name}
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
                      disabled={!editable.description}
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
            <div className="py-3">
              <AssignmentSummary holdoutGroup={holdoutGroup} />
            </div>
            <InfoMessage
              isToggleable={false}
              title={t('edit.assignment-read-only')}
            />
            <Divider className="mt-5 mb-4" />
            <p className="text-gray-800 typo-head-bold-small">
              {t('form.schedule')}
            </p>
            <ScheduleFields
              disabled={{
                startAt: !editable.startAt,
                stopAt: !editable.stopAt,
                startAnalysisAt: !editable.startAnalysisAt,
                analysisPeriod: !canToggleAnalysisPeriod
              }}
            />
            {!isPeriodEditable && (
              <p className="typo-para-small text-gray-600 mt-2">
                {t('edit.schedule-locked')}
              </p>
            )}
            {isPeriodEditable && !editable.startAt && (
              <p className="typo-para-small text-gray-600 mt-2">
                {t('edit.start-locked')}
              </p>
            )}
            <Divider className="mt-5 mb-4" />
            <p className="text-gray-800 typo-head-bold-small">
              {t('form.measurement')}
            </p>
            <GoalsField
              disabled={editable.goals === 'LOCKED'}
              lockedGoalIds={lockedGoalIds}
            />
            <p className="typo-para-small text-gray-600">
              {t(
                editable.goals === 'REPLACE'
                  ? 'edit.goals-replace'
                  : editable.goals === 'ADD_ONLY'
                    ? 'edit.goals-add-only'
                    : 'edit.goals-locked'
              )}
            </p>
            <div className="absolute left-0 bottom-0 bg-gray-50 w-full rounded-b-lg">
              <ButtonBar
                primaryButton={
                  <Button type="button" variant="secondary" onClick={onClose}>
                    {t('common:cancel')}
                  </Button>
                }
                secondaryButton={
                  <Button
                    type="submit"
                    disabled={!hasChanges}
                    loading={isSubmitting}
                  >
                    {t('common:save')}
                  </Button>
                }
              />
            </div>
          </Form>
        </FormProvider>
      </div>
    </SlideModal>
  );
};

export default EditModal;
