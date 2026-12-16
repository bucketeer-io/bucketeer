import { useMemo, useState } from 'react';
import { useTranslation } from 'i18n';
import { Experiment, SrmResult, SrmStatus } from '@types';
import { getSrmSkipReason, isHoldoutExperiment } from 'utils/experiment-result';
import { cn } from 'utils/style';
import { IconAlert, IconChevronDown, IconInfoFilled } from '@icons';
import Icon from 'components/icon';
import SrmVariationsTable from './srm-variations-table';

const formatPValue = (p: number) => {
  if (!Number.isFinite(p) || p <= 0) return '0';
  if (p < 0.001) return '< 0.001';
  return p.toFixed(3);
};

const SrmBanner = ({
  experiment,
  srmResult
}: {
  experiment: Experiment;
  srmResult?: SrmResult;
}) => {
  const { t } = useTranslation(['table']);
  const [isDetailsOpen, setIsDetailsOpen] = useState(false);
  const [isAdvancedOpen, setIsAdvancedOpen] = useState(false);

  const localizedSkipReason = useMemo(() => {
    if (!srmResult?.skipReason) return '';
    const { key, suffix } = getSrmSkipReason(srmResult.skipReason);
    return key ? `${t(key)}${suffix}` : suffix;
  }, [srmResult?.skipReason, t]);

  // The expected split of the internal experiment of a holdout group is not
  // a rollout: its two variations are expected to have the same number of
  // users, so a mismatch is described in those terms.
  const isHoldout = isHoldoutExperiment(experiment);

  if (!srmResult || srmResult.status === SrmStatus.Unknown) {
    return null;
  }

  // Distinguish the two MISMATCH paths so we can show the right description:
  //   - chi-square fired: degreesOfFreedom > 0 AND pValue < threshold
  //     → show the chi-square-flavored copy with p-value/threshold inline.
  //   - leak-only:        chi-square either wasn't applicable (df = 0,
  //     fields are unpopulated zeros) OR passed (pValue >= threshold),
  //     so MISMATCH must have come from the zero-expected-cell leak
  //     detector → show the leak-flavored copy and let the per-variation
  //     table reveal which variations leaked.
  const chiSquareFired =
    Number(srmResult.degreesOfFreedom) > 0 &&
    srmResult.pValue < srmResult.threshold;

  if (srmResult.status === SrmStatus.Mismatch) {
    return (
      <div className="flex flex-col w-full overflow-hidden rounded-lg border border-accent-red-100 border-l-4 border-l-accent-red-500 bg-white shadow-card">
        <div className="flex flex-col w-full gap-y-2 bg-accent-red-50 px-4 py-3">
          <div className="flex items-center w-full gap-x-2">
            <Icon icon={IconAlert} size="xs" color="accent-red-500" />
            <p className="typo-head-bold-small text-accent-red-500">
              {t('table:results.srm.mismatch-title')}
            </p>
          </div>
          <p className="typo-para-small text-gray-700 pl-7">
            {chiSquareFired
              ? t(
                  isHoldout
                    ? 'table:results.holdout.srm.mismatch-desc'
                    : 'table:results.srm.mismatch-desc',
                  {
                    pValue: formatPValue(srmResult.pValue),
                    threshold: formatPValue(srmResult.threshold)
                  }
                )
              : t('table:results.srm.mismatch-desc-leak')}
          </p>
          {isHoldout && chiSquareFired && (
            <p className="typo-para-small text-gray-700 pl-7">
              {t('table:results.holdout.srm.mismatch-cause')}
            </p>
          )}
          <button
            type="button"
            onClick={() => setIsDetailsOpen(prev => !prev)}
            className="flex w-fit items-center gap-x-2 pl-7"
          >
            <p className="typo-para-small font-medium text-accent-red-600">
              {t(
                isDetailsOpen
                  ? 'table:results.srm.hide-details'
                  : 'table:results.srm.view-details'
              )}
            </p>
            <Icon
              icon={IconChevronDown}
              size="xxs"
              color="accent-red-600"
              className={cn(
                'transition-transform duration-200',
                isDetailsOpen && 'rotate-180'
              )}
            />
          </button>
        </div>
        {isDetailsOpen && (
          <div className="bg-white px-4 pt-3 border-t border-accent-red-100 overflow-x-auto overflow-y-hidden">
            <SrmVariationsTable
              variations={srmResult.variations}
              experimentVariations={experiment.variations}
              isHoldout={isHoldout}
            />
          </div>
        )}
      </div>
    );
  }

  if (srmResult.status === SrmStatus.Skipped) {
    return (
      <div className="flex items-center w-full gap-x-2 rounded border-l-4 border-accent-blue-500 bg-accent-blue-50 p-4">
        <Icon icon={IconInfoFilled} size="xxs" color="accent-blue-500" />
        <p className="typo-para-small text-accent-blue-500">
          {t('table:results.srm.skipped-prefix', {
            reason: localizedSkipReason
          })}
        </p>
      </div>
    );
  }

  // SrmStatus.Ok — collapsed-by-default advanced disclosure.
  return (
    <div className="flex flex-col w-full gap-y-2 rounded border border-gray-200 bg-white p-3">
      <button
        type="button"
        onClick={() => setIsAdvancedOpen(prev => !prev)}
        className="flex items-center w-full justify-between gap-x-2"
      >
        <p className="typo-para-small text-gray-700">
          {t('table:results.srm.advanced')}
        </p>
        <Icon
          icon={IconChevronDown}
          size="xxs"
          color="gray-600"
          className={cn(
            'transition-transform duration-200',
            isAdvancedOpen && 'rotate-180'
          )}
        />
      </button>
      {isAdvancedOpen && (
        <div className="flex flex-col gap-y-3">
          <p className="typo-para-small text-gray-700">
            {t('table:results.srm.ok-summary', {
              pValue: formatPValue(srmResult.pValue)
            })}
          </p>
          <div className="overflow-x-auto overflow-y-hidden">
            <SrmVariationsTable
              variations={srmResult.variations}
              experimentVariations={experiment.variations}
              isHoldout={isHoldout}
            />
          </div>
        </div>
      )}
    </div>
  );
};

export default SrmBanner;
