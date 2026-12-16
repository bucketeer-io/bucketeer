import {
  HOLDOUT_GROUP_NAME_MAX_LENGTH,
  HOLDOUT_GROUP_PERCENTAGE_DECIMALS,
  HOLDOUT_GROUP_PERCENTAGE_MAX,
  HOLDOUT_GROUP_PERCENTAGE_MIN
} from 'constants/holdout-group';
import { FormSchemaProps } from 'hooks/use-form-schema';
import * as yup from 'yup';
import { HoldoutGroupAssignmentType } from '@types';
import { HoldoutGroupEditableFields } from 'utils/holdout-group';

// BUCKETEER: the group has goals and Bucketeer measures it.
// EXTERNAL: the group has no goals and is analyzed outside Bucketeer.
export type HoldoutGroupMeasurement = 'BUCKETEER' | 'EXTERNAL';

// The measurements the create form offers. With a single entry the form shows
// no choice and every group is created with that measurement. 'EXTERNAL' is
// left out, so the console creates no group without goals; listing it shows
// the choice between the two.
export const HOLDOUT_GROUP_CREATE_MEASUREMENTS: HoldoutGroupMeasurement[] = [
  'BUCKETEER'
  // 'EXTERNAL'
];

export interface HoldoutGroupFormValues {
  name: string;
  description: string;
  assignmentType: HoldoutGroupAssignmentType;
  // HASH only. Kept as the text of the input.
  percentage: string;
  // SEGMENT only.
  segmentId: string;
  // Epoch seconds.
  startAt: string;
  stopAt: string;
  hasAnalysisPeriod: boolean;
  // Epoch seconds. Read only when hasAnalysisPeriod is set.
  startAnalysisAt: string;
  measurement: HoldoutGroupMeasurement;
  goalIds: string[];
}

export interface HoldoutGroupFormSchemaOptions {
  // The fields an update may change. Omitted for the create form, which
  // validates every field.
  editable?: HoldoutGroupEditableFields;
  // The current time in epoch seconds.
  now?: () => number;
}

const PERCENTAGE_FORMAT = new RegExp(
  `^\\d+(\\.\\d{1,${HOLDOUT_GROUP_PERCENTAGE_DECIMALS}})?$`
);

const toSeconds = (value?: string) => {
  const seconds = Number(value);
  return value && Number.isFinite(seconds) ? seconds : 0;
};

export const holdoutGroupFormSchema = (
  { requiredMessage, translation }: FormSchemaProps,
  {
    editable,
    now = () => Date.now() / 1000
  }: HoldoutGroupFormSchemaOptions = {}
): yup.ObjectSchema<HoldoutGroupFormValues> => {
  const isCreate = !editable;
  // The API checks the period of a waiting or serving group on every update,
  // and not at all once the group has stopped.
  const validatesPeriod =
    isCreate || editable.startAt || editable.stopAt || editable.startAnalysisAt;

  return yup.object().shape({
    name: yup
      .string()
      .trim()
      .required(requiredMessage)
      .test(
        'maxLength',
        translation('message:validation.max-length-string', {
          count: HOLDOUT_GROUP_NAME_MAX_LENGTH
        }),
        value => Array.from(value || '').length <= HOLDOUT_GROUP_NAME_MAX_LENGTH
      ),
    description: yup.string().defined(),
    assignmentType: yup
      .mixed<HoldoutGroupAssignmentType>()
      .oneOf(['HASH', 'SEGMENT'])
      .required(requiredMessage),
    percentage: yup
      .string()
      .defined()
      .test('percentage', (value, context) => {
        if (!isCreate || context.parent.assignmentType !== 'HASH') return true;
        const text = (value || '').trim();
        if (!text) return context.createError({ message: requiredMessage });
        const percentage = Number(text);
        if (
          !Number.isFinite(percentage) ||
          percentage < HOLDOUT_GROUP_PERCENTAGE_MIN ||
          percentage > HOLDOUT_GROUP_PERCENTAGE_MAX
        ) {
          return context.createError({
            message: translation('holdout:validation.percentage-range', {
              max: HOLDOUT_GROUP_PERCENTAGE_MAX
            })
          });
        }
        if (!PERCENTAGE_FORMAT.test(text)) {
          return context.createError({
            message: translation('holdout:validation.percentage-decimals', {
              count: HOLDOUT_GROUP_PERCENTAGE_DECIMALS
            })
          });
        }
        return true;
      }),
    segmentId: yup
      .string()
      .defined()
      .test('segment', requiredMessage, (value, context) => {
        if (!isCreate || context.parent.assignmentType !== 'SEGMENT')
          return true;
        return !!value;
      }),
    startAt: yup
      .string()
      .defined()
      .test('startAt', requiredMessage, value => {
        if (!validatesPeriod) return true;
        return toSeconds(value) > 0;
      }),
    stopAt: yup
      .string()
      .defined()
      .test('stopAt', (value, context) => {
        if (!validatesPeriod) return true;
        const stopAt = toSeconds(value);
        if (!stopAt) return context.createError({ message: requiredMessage });
        const startAt = toSeconds(context.parent.startAt);
        if (startAt && stopAt <= startAt) {
          return context.createError({
            message: translation('holdout:validation.stop-after-start')
          });
        }
        if (stopAt <= now()) {
          return context.createError({
            message: translation('holdout:validation.stop-in-future')
          });
        }
        return true;
      }),
    hasAnalysisPeriod: yup.boolean().defined(),
    startAnalysisAt: yup
      .string()
      .defined()
      .test('startAnalysisAt', (value, context) => {
        if (!validatesPeriod || !context.parent.hasAnalysisPeriod) return true;
        const startAnalysisAt = toSeconds(value);
        if (!startAnalysisAt)
          return context.createError({ message: requiredMessage });
        const startAt = toSeconds(context.parent.startAt);
        const stopAt = toSeconds(context.parent.stopAt);
        if (
          (startAt && startAnalysisAt <= startAt) ||
          (stopAt && startAnalysisAt >= stopAt)
        ) {
          return context.createError({
            message: translation('holdout:validation.analysis-between')
          });
        }
        return true;
      }),
    measurement: yup
      .mixed<HoldoutGroupMeasurement>()
      .oneOf(['BUCKETEER', 'EXTERNAL'])
      .required(requiredMessage),
    goalIds: yup
      .array()
      .of(yup.string().required())
      .defined()
      .test(
        'goals',
        translation('holdout:validation.goals-required'),
        (value, context) => {
          // Only the create form asks how the group is measured. An update
          // sends the goals as they are, and a waiting group may have none.
          if (!isCreate || context.parent.measurement !== 'BUCKETEER')
            return true;
          return !!value?.length;
        }
      )
  });
};
