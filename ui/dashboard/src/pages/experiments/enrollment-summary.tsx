import { Link } from 'react-router';
import { useTranslation } from 'i18n';
import PercentageBar from 'pages/feature-flag-details/targeting/segment-rule/percentage-bar';

export interface EnrollmentSplitItem {
  id: string;
  name: string;
  percent: number;
}

const EnrollmentSummary = ({
  percentage,
  outsideLabel,
  leavesUsersOut,
  splits,
  targetingPath,
  footnote
}: {
  percentage: number;
  outsideLabel: string;
  leavesUsersOut: boolean;
  splits: EnrollmentSplitItem[];
  targetingPath?: string;
  footnote: string;
}) => {
  const { t } = useTranslation(['form']);
  return (
    <div className="flex flex-col gap-y-3 p-4 rounded-lg bg-gray-100">
      <div className="flex items-center justify-between gap-x-3">
        <p className="typo-para-medium text-gray-800">
          {t('experiments.from-the-flag')}
        </p>
        {targetingPath && (
          <Link
            to={targetingPath}
            className="typo-para-small text-primary-500 underline"
          >
            {t('experiments.open-targeting')}
          </Link>
        )}
      </div>
      <div className="flex items-center justify-between gap-x-3">
        <p className="typo-para-small text-gray-600">
          {t('experiments.audience')}
        </p>
        <p className="typo-para-medium text-gray-800">{percentage}%</p>
      </div>
      <div className="flex items-center justify-between gap-x-3">
        <p className="typo-para-small text-gray-600">
          {t('experiments.served-outside')}
        </p>
        <p className="typo-para-medium text-gray-800">
          {leavesUsersOut ? outsideLabel : t('experiments.nobody-left-out')}
        </p>
      </div>
      <div className="flex flex-col gap-y-2">
        <p className="typo-para-small text-gray-600">
          {t('experiments.split')}
        </p>
        <div className="flex w-full h-2 overflow-hidden rounded-full bg-gray-200">
          {splits.map((split, index) => (
            <PercentageBar
              key={split.id}
              weight={split.percent}
              currentIndex={index}
              isRoundedFull={splits.length === 1}
            />
          ))}
        </div>
        <div className="flex flex-wrap gap-x-4 gap-y-1">
          {splits.map(split => (
            <p key={split.id} className="typo-para-small text-gray-700">
              {split.name} {split.percent}%
            </p>
          ))}
        </div>
      </div>
      <p className="typo-para-small text-gray-500">{footnote}</p>
    </div>
  );
};

export default EnrollmentSummary;
