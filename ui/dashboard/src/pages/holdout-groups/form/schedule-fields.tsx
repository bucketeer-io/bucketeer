import { useFormContext } from 'react-hook-form';
import { useTranslation } from 'i18n';
import Checkbox from 'components/checkbox';
import Form from 'components/form';
import { HoldoutGroupFormValues } from '../form-schema';
import DateTimeField from './date-time-field';

export interface ScheduleFieldsDisabled {
  startAt?: boolean;
  stopAt?: boolean;
  startAnalysisAt?: boolean;
  // Whether the analysis period can be switched on and off.
  analysisPeriod?: boolean;
}

const ScheduleFields = ({
  disabled = {}
}: {
  disabled?: ScheduleFieldsDisabled;
}) => {
  const { t } = useTranslation(['holdout']);
  const { control, watch, trigger } = useFormContext<HoldoutGroupFormValues>();
  const hasAnalysisPeriod = watch('hasAnalysisPeriod');

  return (
    <>
      <div className="flex items-start w-full gap-x-4">
        <DateTimeField
          name="startAt"
          label={t('form.start-at')}
          required
          disabled={disabled.startAt}
        />
        <DateTimeField
          name="stopAt"
          label={t('form.stop-at')}
          required
          disabled={disabled.stopAt}
        />
      </div>
      <p className="typo-para-small text-gray-600">{t('form.schedule-hint')}</p>
      <Form.Field
        control={control}
        name="hasAnalysisPeriod"
        render={({ field }) => (
          <Form.Item className="pb-0">
            <Form.Control>
              <Checkbox
                checked={field.value}
                disabled={disabled.analysisPeriod}
                title={t('form.analysis-period')}
                description={t('form.analysis-period-desc')}
                onCheckedChange={checked => {
                  field.onChange(checked === true);
                  trigger('startAnalysisAt');
                }}
              />
            </Form.Control>
          </Form.Item>
        )}
      />
      {hasAnalysisPeriod && (
        <div className="flex w-full pl-7">
          <DateTimeField
            name="startAnalysisAt"
            label={t('form.start-analysis-at')}
            required
            disabled={disabled.startAnalysisAt}
          />
        </div>
      )}
    </>
  );
};

export default ScheduleFields;
