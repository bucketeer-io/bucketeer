import { KeyboardEvent } from 'react';
import { Trans } from 'react-i18next';
import {
  IconAddOutlined,
  IconLaunchOutlined
} from 'react-icons-material-design';
import { Link } from 'react-router';
import { useTranslation } from 'i18n';
import { Feature } from '@types';
import { EnrollmentRuleChoice } from 'utils/experiment-enrollment';
import { cn } from 'utils/style';
import { StrategySummary } from 'pages/experiments/strategy-summary';
import Icon from 'components/icon';
import RuleConditions from './rule-conditions';

const TargetingRuleField = ({
  feature,
  choices,
  ruleId,
  targetingPath,
  onSelect
}: {
  feature: Feature;
  choices: EnrollmentRuleChoice[];
  ruleId: string | null;
  targetingPath: string;
  onSelect: (ruleId: string) => void;
}) => {
  const { t } = useTranslation(['form', 'table']);
  const hasSelection = choices.some(choice => choice.ruleId === ruleId);

  // Arrow keys move the choice as in a native radio group.
  const onKeyDown = (
    event: KeyboardEvent<HTMLButtonElement>,
    index: number
  ) => {
    const step =
      event.key === 'ArrowDown' || event.key === 'ArrowRight'
        ? 1
        : event.key === 'ArrowUp' || event.key === 'ArrowLeft'
          ? -1
          : 0;
    if (step === 0 || choices.length === 0) return;
    event.preventDefault();
    const next = (index + step + choices.length) % choices.length;
    onSelect(choices[next].ruleId);
    const radios =
      event.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>(
        '[role="radio"]'
      );
    radios?.[next]?.focus();
  };

  return (
    <div className="flex flex-col gap-y-2">
      <div
        role="radiogroup"
        aria-label={t('experiments.targeting-rule')}
        className="flex flex-col gap-y-2"
      >
        {choices.map((choice, index) => {
          const rule = feature.rules.find(item => item.id === choice.ruleId);
          const title = choice.isDefault
            ? t('targeting.default-rule')
            : t('table:feature-flags.rule-index', { index: choice.ruleIndex });
          const selected = ruleId === choice.ruleId;
          return (
            <button
              key={choice.isDefault ? 'default' : choice.ruleId}
              type="button"
              role="radio"
              aria-checked={selected}
              tabIndex={selected || (!hasSelection && index === 0) ? 0 : -1}
              onClick={() => onSelect(choice.ruleId)}
              onKeyDown={event => onKeyDown(event, index)}
              className={cn(
                'flex flex-col items-start gap-y-1 w-full rounded-lg border p-3 text-left',
                selected
                  ? 'border-primary-500 bg-primary-50'
                  : 'border-gray-300 bg-white hover:bg-gray-50'
              )}
            >
              <span className="flex items-center gap-x-2">
                <span
                  aria-hidden="true"
                  className={cn(
                    'size-4 shrink-0 rounded-full bg-white',
                    selected
                      ? 'border-[5px] border-primary-500'
                      : 'border border-gray-400'
                  )}
                />
                <span className="typo-para-medium text-gray-800">{title}</span>
              </span>
              <span className="flex flex-col items-start gap-y-1 pl-6">
                {choice.isDefault ? (
                  <span className="typo-para-small text-gray-500">
                    {t('targeting.default-rule-desc')}
                  </span>
                ) : (
                  rule && <RuleConditions rule={rule} />
                )}
              </span>
              <span className="pl-6 typo-para-small text-gray-600">
                <Trans
                  i18nKey="form:experiments.serves-now"
                  components={{
                    value: (
                      <StrategySummary
                        variations={feature.variations}
                        strategy={choice.strategy}
                      />
                    )
                  }}
                />
              </span>
            </button>
          );
        })}
      </div>
      <Link
        to={targetingPath}
        target="_blank"
        rel="noopener noreferrer"
        className="flex items-center justify-center gap-x-1.5 rounded-lg border border-dashed border-gray-400 px-3 py-2.5 typo-para-small text-primary-500 hover:bg-primary-50"
      >
        <Icon icon={IconAddOutlined} size="xs" />
        {t('experiments.create-custom-rule')}
        <Icon icon={IconLaunchOutlined} size="xs" />
      </Link>
    </div>
  );
};

export default TargetingRuleField;
