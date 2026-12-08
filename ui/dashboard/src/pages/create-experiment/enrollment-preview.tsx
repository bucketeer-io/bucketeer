import { ReactNode } from 'react';
import { useTranslation } from 'i18n';
import { EnrollmentSplitItem } from 'pages/experiments/enrollment-summary';
import {
  EvaluationFlow,
  FlowStep
} from 'pages/feature-flag-details/targeting/evaluation-flow';
import VariationLabel from 'elements/variation-label';

const EnrollmentPreview = ({
  name,
  featureName,
  ruleTitle,
  isDefault,
  percentage,
  outsideLabel,
  leavesUsersOut,
  splits,
  baselineId,
  goalNames,
  period
}: {
  name: string;
  featureName: string;
  ruleTitle: string;
  isDefault: boolean;
  percentage: number;
  outsideLabel: string;
  leavesUsersOut: boolean;
  splits: EnrollmentSplitItem[];
  baselineId: string;
  goalNames: string[];
  period: string;
}) => {
  const { t } = useTranslation(['form', 'common']);
  const leftOut = Math.max(0, 100 - percentage);

  return (
    <div className="flex flex-col gap-y-4">
      <div>
        <p className="typo-para-small text-gray-500">
          {t('experiments.preview')}
        </p>
        <p className="typo-head-bold-medium text-gray-900">
          {name || t('common:new-experiment')}
        </p>
      </div>
      <EvaluationFlow className="gap-y-6">
        <FlowStep kind="gate" align="center">
          <PreviewCard label={t('common:flag')} value={featureName} />
        </FlowStep>
        <FlowStep kind="rule" align="center">
          <PreviewCard
            label={t('experiments.targeting-rule')}
            value={ruleTitle}
          >
            <p className="typo-para-small text-gray-500">
              {t(
                isDefault
                  ? 'experiments.preview-miss-default'
                  : 'experiments.preview-miss-rule'
              )}
            </p>
          </PreviewCard>
        </FlowStep>
        <FlowStep kind="rule" align="center">
          <PreviewCard
            label={t('experiments.audience')}
            value={
              leavesUsersOut
                ? `${percentage}%`
                : t('experiments.preview-everyone')
            }
          >
            <div className="w-full h-2 overflow-hidden rounded-full bg-gray-200">
              <div
                className="h-full bg-primary-500"
                style={{ width: `${leavesUsersOut ? percentage : 100}%` }}
              />
            </div>
            {leavesUsersOut && (
              <p className="typo-para-small text-gray-500">
                {t('experiments.preview-outside', {
                  percent: leftOut,
                  variation: outsideLabel
                })}
              </p>
            )}
          </PreviewCard>
        </FlowStep>
        <FlowStep kind="rule" align="center">
          <div className="flex flex-col gap-y-2 rounded-lg border border-gray-300 bg-white p-3">
            <p className="typo-para-small text-gray-500">
              {t('experiments.split')}
            </p>
            <div className="grid grid-cols-2 gap-2">
              {splits.map((split, index) => (
                <div
                  key={split.id}
                  className="flex flex-col gap-y-1 rounded-md border border-gray-300 p-2"
                >
                  <VariationLabel label={split.name} index={index} />
                  <p className="typo-para-small text-gray-600">
                    {split.percent}%
                    {split.id === baselineId
                      ? ` · ${t('experiments.baseline')}`
                      : ''}
                  </p>
                </div>
              ))}
            </div>
            <p className="typo-para-small text-gray-500">
              {t('experiments.preview-of-audience')}
            </p>
          </div>
        </FlowStep>
        <FlowStep kind="individual" align="center">
          <PreviewCard label={t('common:goals')} value={goalNames[0] || '—'} />
        </FlowStep>
        <FlowStep kind="default" align="center">
          <PreviewCard label={t('experiments.period')} value={period || '—'} />
        </FlowStep>
      </EvaluationFlow>
      <p className="typo-para-small text-gray-600">
        {t('experiments.preview-counted')}
      </p>
    </div>
  );
};

const PreviewCard = ({
  label,
  value,
  children
}: {
  label: string;
  value: string;
  children?: ReactNode;
}) => (
  <div className="flex flex-col gap-y-1 rounded-lg border border-gray-300 bg-white p-3">
    <p className="typo-para-small text-gray-500">{label}</p>
    <p className="typo-para-medium text-gray-800">{value}</p>
    {children}
  </div>
);

export default EnrollmentPreview;
