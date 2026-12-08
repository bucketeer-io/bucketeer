import { useTranslation } from 'i18n';
import { Feature, FeatureRule } from '@types';
import { EnrollmentRuleChoice } from 'utils/experiment-enrollment';
import { cn } from 'utils/style';

const clauseSummary = (rule: FeatureRule | undefined) =>
  (rule?.clauses ?? [])
    .map(clause => {
      const values = (clause.values ?? []).filter(Boolean).join(', ');
      return [clause.attribute, values].filter(Boolean).join(' ');
    })
    .filter(Boolean)
    .join(' · ');

const TargetingRuleField = ({
  feature,
  choices,
  ruleId,
  onSelect
}: {
  feature: Feature;
  choices: EnrollmentRuleChoice[];
  ruleId: string | null;
  onSelect: (ruleId: string) => void;
}) => {
  const { t } = useTranslation(['form', 'table']);

  return (
    <div className="flex flex-col gap-y-2">
      {choices.map(choice => {
        const rule = feature.rules.find(item => item.id === choice.ruleId);
        const title = choice.isDefault
          ? t('targeting.default-rule')
          : t('table:feature-flags.rule-index', { index: choice.ruleIndex });
        const summary = choice.isDefault
          ? t('targeting.default-rule-desc')
          : clauseSummary(rule);
        const selected = ruleId === choice.ruleId;
        const disabled = choice.rejectReason !== null;
        return (
          <button
            key={choice.isDefault ? 'default' : choice.ruleId}
            type="button"
            disabled={disabled}
            onClick={() => onSelect(choice.ruleId)}
            className={cn(
              'flex flex-col items-start gap-y-1 w-full rounded-lg border p-3 text-left',
              selected && !disabled
                ? 'border-primary-500 bg-primary-50'
                : 'border-gray-300 bg-white',
              disabled && 'cursor-not-allowed bg-gray-100'
            )}
          >
            <span className="flex w-full items-center justify-between gap-x-3">
              <span
                className={cn(
                  'typo-para-medium',
                  disabled ? 'text-gray-500' : 'text-gray-800'
                )}
              >
                {title}
              </span>
              {!disabled && (
                <span className="typo-para-small text-gray-500">
                  {choice.audiencePercentage}%
                </span>
              )}
            </span>
            {summary && (
              <span className="typo-para-small text-gray-500">{summary}</span>
            )}
            {choice.rejectReason && (
              <span className="typo-para-small text-gray-600">
                {t(
                  choice.rejectReason === 'not-rollout'
                    ? 'experiments.rule-not-rollout'
                    : 'experiments.rule-one-variation'
                )}
              </span>
            )}
          </button>
        );
      })}
    </div>
  );
};

export default TargetingRuleField;
