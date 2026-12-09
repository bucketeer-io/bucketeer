import {
  EXPERIMENT_DESCRIPTION_MAX_LENGTH,
  EXPERIMENT_GOAL_MAX_LENGTH,
  EXPERIMENT_GOAL_MIN_LENGTH,
  EXPERIMENT_NAME_MAX_LENGTH,
  EXPERIMENT_START_AT_OLDEST_DAYS
} from 'constants/experiment';
import { FormSchemaProps } from 'hooks/use-form-schema';
import * as yup from 'yup';
import { StrategyType } from '@types';
import {
  EnrollmentRolloutForm,
  EnrollmentRolloutIssue,
  enrollmentRolloutIssue
} from 'utils/experiment-enrollment';

export const createExperimentFormSchema = ({
  requiredMessage,
  translation
}: FormSchemaProps) =>
  yup.object().shape({
    id: yup.string().max(
      EXPERIMENT_NAME_MAX_LENGTH,
      translation('message:validation.max-length-string', {
        count: EXPERIMENT_NAME_MAX_LENGTH
      })
    ),
    name: yup.string().required(requiredMessage),
    baseVariationId: yup.string().required(requiredMessage),
    startType: yup
      .string()
      .oneOf(['manual', 'schedule'])
      .required(requiredMessage),
    startAt: yup
      .string()
      .required(requiredMessage)
      .test(
        'laterThanStartAt',
        translation('message:validation.later-or-equal-days', {
          count: EXPERIMENT_START_AT_OLDEST_DAYS
        }),
        function (value) {
          const startDate = new Date(+value * 1000);
          const d = new Date();
          d.setDate(d.getDate() - EXPERIMENT_START_AT_OLDEST_DAYS);
          return startDate >= d;
        }
      ),
    stopAt: yup
      .string()
      .required(requiredMessage)
      .test('laterThanStartAt', (value, context) => {
        const endDate = new Date(+value * 1000);
        const startAtValue = context?.from && context?.from[0]?.value?.startAt;
        const startDate = new Date(+startAtValue * 1000);
        const startTime = startDate.getTime();
        const endTime = endDate.getTime();
        if (startTime && endTime && endTime <= startTime) {
          return context.createError({
            message: translation('message:validation.stop-later-than-start'),
            path: context.path
          });
        }
        return true;
      })
      .test('lessThanOrEquals30Days', (value, context) => {
        const maxPeriodSeconds = 60 * 60 * 24 * 30;
        const startAtValue = context?.from && context?.from[0]?.value?.startAt;
        const startDate = new Date(+startAtValue * 1000);
        const endDate = new Date(+value * 1000);
        const startTime = startDate.getTime();
        const endTime = endDate.getTime();
        if (endTime / 1000 - startTime / 1000 >= maxPeriodSeconds) {
          return context.createError({
            message: translation('message:validation.less-or-equal-days', {
              count: EXPERIMENT_START_AT_OLDEST_DAYS
            }),
            path: context.path
          });
        }

        return true;
      }),
    description: yup.string().max(
      EXPERIMENT_DESCRIPTION_MAX_LENGTH,
      translation('message:validation.max-length-string', {
        count: EXPERIMENT_DESCRIPTION_MAX_LENGTH
      })
    ),
    featureId: yup.string().required(requiredMessage),
    goalIds: yup
      .array()
      .min(EXPERIMENT_GOAL_MIN_LENGTH)
      .max(EXPERIMENT_GOAL_MAX_LENGTH)
      .required(requiredMessage)
  });

// The value the rollout controls of the targeting page edit. `type` stays
// ROLLOUT: an experiment always serves a split.
export interface EnrollmentEditorValue {
  type: StrategyType;
  currentOption: string;
  rolloutStrategy: EnrollmentRolloutForm;
}

const ISSUE_PATHS: Record<
  Exclude<EnrollmentRolloutIssue, 'baseline-unserved'>,
  string
> = {
  'weight-range': 'rolloutStrategy.variations',
  'weights-sum': 'rolloutStrategy.variations',
  'one-variation': 'rolloutStrategy.variations',
  'audience-range': 'rolloutStrategy.audience.percentage',
  'outside-variation': 'rolloutStrategy.audience.defaultVariation'
};

const enrollmentEditorSchema = ({ translation }: FormSchemaProps) =>
  yup
    .mixed<EnrollmentEditorValue>()
    .optional()
    .test('rollout', function (value) {
      if (!value) return true;
      const issue = enrollmentRolloutIssue(value.rolloutStrategy, '');
      if (!issue || issue === 'baseline-unserved') return true;
      return this.createError({
        path: `${this.path}.${ISSUE_PATHS[issue]}`,
        message: translation(`form:experiments.rollout-issue.${issue}`)
      });
    });

const servedBaselineSchema = ({
  requiredMessage,
  translation
}: FormSchemaProps) =>
  yup
    .string()
    .required(requiredMessage)
    .test(
      'served',
      translation('form:experiments.rollout-issue.baseline-unserved'),
      function (value) {
        const enrollment = this.parent?.enrollment as
          EnrollmentEditorValue | undefined;
        if (!enrollment || !value) return true;
        return (
          enrollmentRolloutIssue(enrollment.rolloutStrategy, value) !==
          'baseline-unserved'
        );
      }
    );

// An empty ruleId is the default strategy, so "not chosen yet" is null.
export const createExperimentPageSchema = (props: FormSchemaProps) =>
  createExperimentFormSchema(props).shape({
    ruleId: yup
      .string()
      .defined()
      .nullable()
      .test('selected', props.requiredMessage, value => value !== null),
    baseVariationId: servedBaselineSchema(props),
    enrollment: enrollmentEditorSchema(props)
  });

// The rollout is edited only while the experiment is waiting.
export const experimentSettingsSchema = (props: FormSchemaProps) =>
  createExperimentFormSchema(props).shape({
    baseVariationId: servedBaselineSchema(props),
    enrollment: enrollmentEditorSchema(props)
  });
