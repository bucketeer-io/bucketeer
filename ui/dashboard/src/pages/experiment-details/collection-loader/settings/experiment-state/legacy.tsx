// The experiment state before iterations, shown while they are turned off.
import { useEffect, useMemo, useState } from 'react';
import { Trans } from 'react-i18next';
import { experimentUpdater, ExperimentUpdaterParams } from '@api/experiment';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import { useToast, useToggleOpen } from 'hooks';
import { useTranslation } from 'i18n';
import { Experiment, ExperimentResult, Feature } from '@types';
import { formatLongDateTime } from 'utils/date-time';
import {
  startsWhenFlagEnabled,
  statusChangeDelay
} from 'utils/experiment-enrollment';
import {
  IconExperiment,
  IconMember,
  IconNotStartedExperiment,
  IconStartExperiment,
  IconStopExperiment,
  IconStoppedExperiment,
  IconWaitingExperiment
} from '@icons';
import StopExperimentModal from 'pages/experiments/stop-experiment-modal';
import Button from 'components/button';
import Icon from 'components/icon';
import ConfirmModal from 'elements/confirm-modal';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';

const MAX_TIMEOUT_MS = 2 ** 31 - 1;

const LegacyExperimentState = ({
  experimentResult,
  experiment,
  feature
}: {
  experiment: Experiment;
  experimentResult?: ExperimentResult;
  feature?: Feature;
}) => {
  const { t } = useTranslation(['table', 'form', 'common', 'message']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const editable = can(consoleAccount!, 'experiment:write');

  const { notify, errorNotify } = useToast();
  const isRunning = experiment.status === 'RUNNING',
    isWaiting = experiment.status === 'WAITING',
    isStopped = ['STOPPED', 'FORCE_STOPPED'].includes(experiment.status);
  // The refetch at the start time can return the same experiment, which does
  // not render again, so the clock moves on its own at that time. A refetch
  // can also bring a time that has already passed, which the clock catches.
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const delay = statusChangeDelay(experiment, Date.now());
    if (delay === undefined) return;
    if (delay === 0) {
      if ((statusChangeDelay(experiment, now) ?? 0) > 0) setNow(Date.now());
      return;
    }
    const timer = setTimeout(
      () => setNow(Date.now()),
      Math.min(delay, MAX_TIMEOUT_MS)
    );
    return () => clearTimeout(timer);
  }, [experiment, now]);
  const waitsForFlag = startsWhenFlagEnabled(
    experiment,
    feature?.enabled,
    now / 1000
  );

  const totalUsers = useMemo(() => {
    const formatNumber = (num: number): string => {
      if (!num) return '';
      if (num >= 1e9) return (num / 1e9).toFixed(1) + 'B';
      if (num >= 1e6) return (num / 1e6).toFixed(1) + 'M';
      if (num >= 1e3) return (num / 1e3).toFixed(1) + 'K';
      return num.toString();
    };

    const total = formatNumber(
      experimentResult ? +experimentResult?.totalEvaluationUserCount : 0
    );
    return total || 0;
  }, [experimentResult]);

  const [
    openToggleExperimentModal,
    onOpenToggleExperimentModal,
    onCloseToggleExperimentModal
  ] = useToggleOpen(false);
  const [isStopping, setIsStopping] = useState(false);
  const openToggle = (stop: boolean) => {
    setIsStopping(stop);
    onOpenToggleExperimentModal();
  };

  const queryClient = useQueryClient();
  const mutation = useMutation({
    mutationFn: async (params: ExperimentUpdaterParams) => {
      return experimentUpdater(params);
    },
    onSuccess: (_data, params) => {
      onCloseToggleExperimentModal();

      mutation.reset();
      notify({
        message: t('message:collection-action-success', {
          collection: t('common:source-type.experiment'),
          action: t(
            params?.status?.status === 'FORCE_STOPPED'
              ? 'common:stopped'
              : 'common:started'
          )
        })
      });
    },
    onError: error => {
      errorNotify(error);
      onCloseToggleExperimentModal();
      // The experiment may have changed since the page loaded.
      queryClient.invalidateQueries({ queryKey: ['experiment-details'] });
    }
  });

  const onToggleExperiment = (ruleVariationId?: string) => {
    if (experiment?.id) {
      mutation.mutate({
        id: experiment?.id,
        environmentId: currentEnvironment.id,
        status: {
          status: isStopping ? 'FORCE_STOPPED' : 'RUNNING'
        },
        ...(ruleVariationId ? { ruleVariationId } : {})
      });
    }
  };

  return (
    <div className="flex items-center justify-between w-full min-w-fit px-4 py-2 gap-x-4 bg-gray-100 rounded-lg">
      <div className="flex items-center">
        <div className="flex items-center gap-x-2 pr-3 border-r border-gray-400">
          <Icon
            icon={
              isRunning
                ? IconExperiment
                : isWaiting
                  ? IconWaitingExperiment
                  : isStopped
                    ? IconStoppedExperiment
                    : IconNotStartedExperiment
            }
            size={'md'}
            className="[&>svg]:size-6"
          />
          <p className="typo-head-bold-small text-gray-700 whitespace-nowrap">
            {t(
              isRunning
                ? `experiment.running-experiment`
                : isWaiting
                  ? `experiment.scheduled-experiment`
                  : isStopped
                    ? `experiment.stopped-experiment`
                    : `experiment.not-started-experiment`
            )}
          </p>
        </div>
        <div className="px-3 typo-para-small text-gray-700 whitespace-nowrap">
          {waitsForFlag ? (
            t('form:experiments.starts-when-flag-enabled')
          ) : (
            <Trans
              i18nKey={
                isRunning
                  ? 'table:experiment.running-experiment-desc'
                  : isWaiting
                    ? 'table:experiment.scheduled-experiment-desc'
                    : isStopped
                      ? 'table:experiment.stopped-experiment-desc'
                      : 'table:experiment.not-started-experiment-desc'
              }
              values={{
                date: formatLongDateTime({
                  value: isWaiting ? experiment.startAt : experiment.stopAt,
                  overrideOptions: {
                    month: '2-digit',
                    day: '2-digit',
                    hour: '2-digit',
                    minute: '2-digit',
                    hour12: false
                  },
                  locale: 'ja-JP'
                })?.replace(' ', ' - ')
              }}
            />
          )}
        </div>
        <div className="flex items-center gap-x-3 pl-3 typo-para-small text-gray-700 whitespace-nowrap border-l border-gray-400">
          <Icon icon={IconMember} size="sm" />
          <p>
            <Trans
              i18nKey={`table:results.total-users-use`}
              components={{
                bold: <strong className="text-gray-700" />
              }}
              values={{
                value: totalUsers
              }}
            />
          </p>
        </div>
      </div>
      <div className="flex items-center gap-x-2">
        {!isRunning && (
          <DisabledButtonTooltip
            hidden={editable}
            trigger={
              <Button
                disabled={isStopped || !editable}
                variant={'text'}
                className="!typo-para-small h-10 whitespace-nowrap"
                onClick={() => openToggle(false)}
              >
                <Icon icon={IconStartExperiment} size={'sm'} />
                {t(`popover.start-experiment`)}
              </Button>
            }
          />
        )}
        {(isRunning || isWaiting) && experiment.kind !== 'HOLDOUT' && (
          <DisabledButtonTooltip
            hidden={editable}
            trigger={
              <Button
                disabled={!editable}
                variant={'text'}
                className="!typo-para-small h-10 whitespace-nowrap text-accent-red-500 hover:text-accent-red-600"
                onClick={() => openToggle(true)}
              >
                <Icon icon={IconStopExperiment} size={'sm'} />
                {t(`popover.stop-experiment`)}
              </Button>
            }
          />
        )}
      </div>
      {openToggleExperimentModal && isStopping && (
        <StopExperimentModal
          experiment={experiment}
          isOpen={openToggleExperimentModal}
          onClose={onCloseToggleExperimentModal}
          onSubmit={onToggleExperiment}
          loading={mutation.isPending}
        />
      )}
      {openToggleExperimentModal && !isStopping && (
        <ConfirmModal
          isOpen={openToggleExperimentModal}
          onClose={onCloseToggleExperimentModal}
          onSubmit={() => onToggleExperiment()}
          title={t(`table:popover.start-experiment`)}
          description={
            <Trans
              i18nKey="table:experiment.confirm-start-desc"
              values={{ name: experiment?.name }}
              components={{ bold: <strong /> }}
            />
          }
          loading={mutation.isPending}
        />
      )}
    </div>
  );
};

export default LegacyExperimentState;
