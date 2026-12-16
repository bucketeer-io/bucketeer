import { Trans } from 'react-i18next';
import { useHoldoutIndicatorGroups } from 'hooks/use-holdout-indicator-groups';
import { useTranslation } from 'i18n';
import { Experiment } from '@types';
import { findExperimentHoldoutTarget } from 'utils/holdout-group';
import { formatHoldoutGroupDateTime } from 'pages/holdout-groups/format';
import { HoldoutBadge, HoldoutGroupLink, HoldoutNotice } from './index';

// Says on the page of an experiment that it counts only the users outside
// the holdout: its flag is a target of a waiting or serving holdout group.
export const HoldoutExperimentNotice = ({
  experiment,
  className
}: {
  experiment: Experiment;
  className?: string;
}) => {
  const { t } = useTranslation(['holdout']);
  const { groups } = useHoldoutIndicatorGroups('ACTIVE');
  const target = findExperimentHoldoutTarget(experiment, groups);
  if (!target) return null;

  const isServing = target.phase === 'SERVING';
  return (
    <HoldoutNotice
      className={className}
      title={t(
        isServing
          ? 'indicators.experiment.serving-title'
          : 'indicators.experiment.waiting-title'
      )}
    >
      <Trans
        i18nKey={
          isServing
            ? 'holdout:indicators.experiment.serving'
            : 'holdout:indicators.experiment.waiting'
        }
        values={{ startAt: formatHoldoutGroupDateTime(target.group.startAt) }}
        components={{ group: <HoldoutGroupLink group={target.group} /> }}
      />
    </HoldoutNotice>
  );
};

// The same in a row of the list of experiments.
export const HoldoutExperimentBadge = ({
  experiment
}: {
  experiment: Experiment;
}) => {
  const { t } = useTranslation(['holdout']);
  const { groups } = useHoldoutIndicatorGroups('ACTIVE');
  const target = findExperimentHoldoutTarget(experiment, groups);
  if (!target) return null;

  return (
    <HoldoutBadge
      tooltip={t(
        target.phase === 'SERVING'
          ? 'indicators.experiment.serving-tooltip'
          : 'indicators.experiment.waiting-tooltip',
        {
          name: target.group.name,
          startAt: formatHoldoutGroupDateTime(target.group.startAt)
        }
      )}
    />
  );
};
