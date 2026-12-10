import { ReactNode } from 'react';
import {
  IconCallSplitOutlined,
  IconLaunchOutlined
} from 'react-icons-material-design';
import { Link } from 'react-router';
import { format } from 'date-fns';
import { useTranslation } from 'i18n';
import { IconCalendar, IconMember, IconNote } from '@icons';
import { EnrollmentSplitItem } from 'pages/experiments/enrollment-summary';
import {
  EvaluationFlow,
  FlowStep
} from 'pages/feature-flag-details/targeting/evaluation-flow';
import Icon from 'components/icon';
import VariationLabel from 'elements/variation-label';

export type PreviewGoal = { id: string; name: string; path?: string };

export type PreviewAudience = {
  ruleTitle: string;
  isDefault: boolean;
  percentage: number;
  outsideLabel: string;
  leavesUsersOut: boolean;
};

export const formatTimestamp = (value: string) => {
  const ms = Number(value) * 1000;
  if (!ms) return '';
  return format(new Date(ms), 'yyyy/MM/dd HH:mm');
};

export const formatPeriod = (startAt: string, stopAt: string) =>
  [formatTimestamp(startAt), formatTimestamp(stopAt)]
    .filter(Boolean)
    .join(' – ');

const EnrollmentPreview = ({
  name,
  description,
  featureName,
  featurePath,
  audience,
  splits,
  baselineId,
  goals,
  period
}: {
  name: string;
  description?: string;
  featureName: string;
  featurePath?: string;
  audience?: PreviewAudience;
  splits: (Omit<EnrollmentSplitItem, 'percent'> & { percent?: number })[];
  baselineId: string;
  goals: PreviewGoal[];
  period: string;
}) => {
  const { t } = useTranslation(['form', 'common']);

  return (
    <div className="flex flex-col gap-y-4">
      <div>
        <p className="typo-para-small text-gray-500">
          {t('experiments.preview')}
        </p>
        <p className="typo-head-bold-medium text-gray-900 break-words">
          {name || t('common:new-experiment')}
        </p>
        {description && (
          <p className="typo-para-small text-gray-600 whitespace-pre-line break-words">
            {description}
          </p>
        )}
      </div>
      <EvaluationFlow className="gap-y-6">
        <FlowStep kind="gate" align="center">
          <PreviewCard
            label={t('common:flag')}
            value={featureName}
            path={featurePath}
          />
        </FlowStep>
        {audience && (
          <FlowStep kind="rule" align="center">
            <PreviewCard
              label={t('experiments.targeting-rule')}
              value={audience.ruleTitle}
            >
              <p className="typo-para-small text-gray-500">
                {t(
                  audience.isDefault
                    ? 'experiments.preview-miss-default'
                    : 'experiments.preview-miss-rule'
                )}
              </p>
            </PreviewCard>
          </FlowStep>
        )}
        {audience && (
          <FlowStep kind="rule" align="center" icon={IconMember}>
            <AudienceCard audience={audience} />
          </FlowStep>
        )}
        <FlowStep kind="rule" align="center" icon={IconCallSplitOutlined}>
          <div className="flex flex-col gap-y-2 rounded-lg border border-gray-300 bg-white p-3">
            <p className="typo-para-small text-gray-500">
              {t('experiments.split')}
            </p>
            <div className="grid grid-cols-2 gap-2">
              {splits.map(split => (
                <div
                  key={split.id}
                  className="flex flex-col gap-y-1 rounded-md border border-gray-300 p-2"
                >
                  <VariationLabel label={split.name} index={split.colorIndex} />
                  <p className="typo-para-small text-gray-600">
                    {[
                      split.percent === undefined ? '' : `${split.percent}%`,
                      split.id === baselineId ? t('experiments.baseline') : ''
                    ]
                      .filter(Boolean)
                      .join(' · ')}
                  </p>
                </div>
              ))}
            </div>
            {audience && (
              <p className="typo-para-small text-gray-500">
                {t('experiments.preview-of-audience')}
              </p>
            )}
          </div>
        </FlowStep>
        <FlowStep kind="rule" align="center" icon={IconNote}>
          <div className="flex flex-col gap-y-1 rounded-lg border border-gray-300 bg-white p-3">
            <p className="typo-para-small text-gray-500">{t('common:goals')}</p>
            {goals.length ? (
              goals.map((goal, index) => (
                <div
                  key={goal.id}
                  className="flex items-center justify-between gap-x-2"
                >
                  <PreviewValue value={goal.name} path={goal.path} />
                  {index === 0 && (
                    <span className="shrink-0 typo-para-small text-primary-500">
                      {t('experiments.primary-goal')}
                    </span>
                  )}
                </div>
              ))
            ) : (
              <p className="typo-para-medium text-gray-800">—</p>
            )}
          </div>
        </FlowStep>
        <FlowStep kind="rule" align="center" icon={IconCalendar}>
          <PreviewCard label={t('experiments.period')} value={period || '—'} />
        </FlowStep>
      </EvaluationFlow>
      {audience && (
        <p className="typo-para-small text-gray-600">
          {t('experiments.preview-counted')}
        </p>
      )}
    </div>
  );
};

const AudienceCard = ({ audience }: { audience: PreviewAudience }) => {
  const { t } = useTranslation(['form']);
  const percentage = audience.leavesUsersOut ? audience.percentage : 100;
  return (
    <PreviewCard label={t('experiments.audience')} value={`${percentage}%`}>
      <div className="w-full h-2 overflow-hidden rounded-full bg-gray-200">
        <div
          className="h-full bg-primary-500"
          style={{ width: `${percentage}%` }}
        />
      </div>
      <p className="typo-para-small text-gray-500">
        {audience.leavesUsersOut
          ? t('experiments.preview-outside', {
              percent: Math.max(0, 100 - audience.percentage),
              variation: audience.outsideLabel
            })
          : t('experiments.preview-everyone')}
      </p>
    </PreviewCard>
  );
};

const PreviewValue = ({ value, path }: { value: string; path?: string }) =>
  path ? (
    <Link
      to={path}
      target="_blank"
      rel="noopener noreferrer"
      className="flex items-center gap-x-1 w-fit typo-para-medium text-primary-500 hover:underline"
    >
      <span className="break-all">{value}</span>
      <Icon icon={IconLaunchOutlined} size="xs" />
    </Link>
  ) : (
    <p className="typo-para-medium text-gray-800 whitespace-pre-line break-words">
      {value}
    </p>
  );

const PreviewCard = ({
  label,
  value,
  path,
  children
}: {
  label: string;
  value: string;
  path?: string;
  children?: ReactNode;
}) => (
  <div className="flex flex-col gap-y-1 rounded-lg border border-gray-300 bg-white p-3">
    <p className="typo-para-small text-gray-500">{label}</p>
    <PreviewValue value={value} path={path} />
    {children}
  </div>
);

export default EnrollmentPreview;
