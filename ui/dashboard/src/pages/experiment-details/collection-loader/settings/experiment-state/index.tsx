import { useEffect, useMemo, useState } from 'react';
import { Trans } from 'react-i18next';
import {
  experimentIterationStarter,
  experimentIterationStopper,
  experimentUpdater,
  ExperimentUpdaterParams
} from '@api/experiment';
import { EXPERIMENT_ITERATIONS_QUERY_KEY } from '@queries/experiment-iterations';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import { useToast, useToggleOpen } from 'hooks';
import { useTranslation } from 'i18n';
import {
  Experiment,
  ExperimentIteration,
  ExperimentResult,
  Feature
} from '@types';
import { formatLongDateTime } from 'utils/date-time';
import {
  startsWhenFlagEnabled,
  statusChangeDelay
} from 'utils/experiment-enrollment';
import { isIterationActive, latestIteration } from 'utils/experiment-iteration';
import {
  IconExperiment,
  IconMember,
  IconNotStartedExperiment,
  IconStartExperiment,
  IconStopExperiment,
  IconStoppedExperiment,
  IconWaitingExperiment
} from '@icons';
import Button from 'components/button';
import Icon from 'components/icon';
import ConfirmModal from 'elements/confirm-modal';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';

const MAX_TIMEOUT_MS = 2 ** 31 - 1;

export const shortDate = (value?: string) =>
  value && value !== '0'
    ? new Date(Number(value) * 1000).toLocaleDateString('ja-JP', {
        year: 'numeric',
        month: '2-digit',
        day: '2-digit'
      })
    : '—';

const ExperimentState = ({
  experimentResult,
  experiment,
  feature,
  iterations
}: {
  experiment: Experiment;
  experimentResult?: ExperimentResult;
  feature?: Feature;
  iterations?: ExperimentIteration[];
}) => {
  const { t } = useTranslation(['table', 'form', 'common', 'message']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const editable = can(consoleAccount!, 'experiment:write');

  const { notify, errorNotify } = useToast();
  const isRunning = experiment.status === 'RUNNING',
    isWaiting = experiment.status === 'WAITING',
    isStopped = ['STOPPED', 'FORCE_STOPPED'].includes(experiment.status);
  const latest =
    experiment.kind === 'HOLDOUT' ? undefined : latestIteration(iterations);
  const isPaused = isRunning && !!latest && !isIterationActive(latest);
  const iterationRunning = isRunning && latest?.status === 'RUNNING';
  // The sequence is fixed when the dialog opens, so a refetch cannot rename it.
  const [iterationModal, setIterationModal] = useState<{
    start: boolean;
    sequence: number;
  } | null>(null);
  const queryClient = useQueryClient();
  const iterationMutation = useMutation({
    mutationFn: async (start: boolean) => {
      const base = { id: experiment.id, environmentId: currentEnvironment.id };
      if (!start)
        return experimentIterationStopper({ ...base, id: latest!.id });
      // Same audience as the previous iteration, sampling seed kept.
      return experimentIterationStarter({
        ...base,
        resetSamplingSeed: false,
        ...(latest?.enrollment
          ? { enrollmentTarget: { ruleId: latest.enrollment.ruleId } }
          : {})
      });
    },
    onSuccess: data => {
      setIterationModal(null);
      notify({
        message: t('message:collection-action-success', {
          collection: t('experiment-iteration.iteration', {
            sequence: data.iteration.sequence
          }),
          action: t(
            data.iteration.status === 'RUNNING'
              ? 'common:started'
              : 'common:stopped'
          )
        })
      });
    },
    onError: error => {
      errorNotify(error);
      setIterationModal(null);
      // Another tab may have changed the iteration; show the current state.
      queryClient.invalidateQueries({
        queryKey: [EXPERIMENT_ITERATIONS_QUERY_KEY]
      });
      queryClient.invalidateQueries({ queryKey: ['experiment-details'] });
    }
  });
  useEffect(() => {
    if (!iterationModal || iterationMutation.isPending) return;
    const target = latest && latest.sequence + (iterationModal.start ? 1 : 0);
    if (
      (iterationModal.start ? !isPaused : !iterationRunning) ||
      target !== iterationModal.sequence
    )
      setIterationModal(null);
  }, [
    iterationModal,
    isPaused,
    iterationRunning,
    latest?.sequence,
    iterationMutation.isPending
  ]);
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

  const mutation = useMutation({
    mutationFn: async (params: ExperimentUpdaterParams) => {
      return experimentUpdater(params);
    },
    onSuccess: () => {
      onCloseToggleExperimentModal();

      mutation.reset();
      notify({
        message: t('message:collection-action-success', {
          collection: t('common:source-type.experiment'),
          action: t('common:started')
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

  const onStartExperiment = () => {
    if (experiment?.id) {
      mutation.mutate({
        id: experiment?.id,
        environmentId: currentEnvironment.id,
        status: { status: 'RUNNING' }
      });
    }
  };

  return (
    <div className="flex items-center justify-between w-full min-w-fit px-4 py-2 gap-x-4 bg-gray-100 rounded-lg">
      <div className="flex items-center">
        <div className="flex items-center gap-x-2 pr-3 border-r border-gray-400">
          <Icon
            icon={
              isPaused
                ? IconStoppedExperiment
                : isRunning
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
            {isPaused && latest
              ? t('experiment-iteration.stopped-title', {
                  sequence: latest.sequence
                })
              : t(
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
        {iterationRunning && latest && (
          <div className="px-3 typo-para-small text-gray-700 whitespace-nowrap border-r border-gray-400">
            <Trans
              i18nKey="table:experiment-iteration.running-desc"
              values={{
                sequence: latest.sequence,
                date: shortDate(latest.startAt),
                version: latest.featureVersion
              }}
              components={{ bold: <strong /> }}
            />
          </div>
        )}
        {!iterationRunning && (
          <div className="px-3 typo-para-small text-gray-700 whitespace-nowrap">
            {isPaused && latest ? (
              t('experiment-iteration.paused-desc', {
                sequence: latest.sequence + 1
              })
            ) : waitsForFlag ? (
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
        )}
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
        {iterationRunning && (
          <Button
            disabled={!editable}
            variant={'text'}
            className="!typo-para-small h-10 whitespace-nowrap text-accent-red-500 hover:text-accent-red-600"
            onClick={() =>
              latest &&
              setIterationModal({ start: false, sequence: latest.sequence })
            }
          >
            <Icon icon={IconStopExperiment} size={'sm'} />
            {t('experiment-iteration.stop')}
          </Button>
        )}
        {isPaused && latest && (
          <Button
            disabled={!editable}
            variant={'text'}
            className="!typo-para-small h-10 whitespace-nowrap"
            onClick={() =>
              setIterationModal({ start: true, sequence: latest.sequence + 1 })
            }
          >
            <Icon icon={IconStartExperiment} size={'sm'} />
            {t('experiment-iteration.start-iteration', {
              sequence: latest.sequence + 1
            })}
          </Button>
        )}
        {isWaiting && (
          <DisabledButtonTooltip
            hidden={editable}
            trigger={
              <Button
                disabled={!editable}
                variant={'text'}
                className="!typo-para-small h-10 whitespace-nowrap"
                onClick={onOpenToggleExperimentModal}
              >
                <Icon icon={IconStartExperiment} size={'sm'} />
                {t(`popover.start-experiment`)}
              </Button>
            }
          />
        )}
      </div>
      {iterationModal && (
        <ConfirmModal
          isOpen
          onClose={() => setIterationModal(null)}
          onSubmit={() => iterationMutation.mutate(iterationModal.start)}
          title={t(
            iterationModal.start
              ? 'experiment-iteration.start-iteration'
              : 'experiment-iteration.stop-iteration',
            {
              sequence: iterationModal.sequence
            }
          )}
          description={
            <Trans
              i18nKey={
                iterationModal.start
                  ? 'table:experiment-iteration.confirm-start-desc'
                  : 'table:experiment-iteration.confirm-stop-desc'
              }
              values={{
                sequence: iterationModal.sequence,
                name: experiment.name
              }}
              components={{ bold: <strong /> }}
            />
          }
          loading={iterationMutation.isPending}
        />
      )}
      {openToggleExperimentModal && (
        <ConfirmModal
          isOpen={openToggleExperimentModal}
          onClose={onCloseToggleExperimentModal}
          onSubmit={onStartExperiment}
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

export default ExperimentState;
