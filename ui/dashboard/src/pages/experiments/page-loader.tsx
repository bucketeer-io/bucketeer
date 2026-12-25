import { useCallback, useMemo, useState } from 'react';
import { Trans } from 'react-i18next';
import { Navigate, useNavigate } from 'react-router';
import { experimentUpdater, ExperimentUpdaterParams } from '@api/experiment';
import { useMutation } from '@tanstack/react-query';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_EXPERIMENTS } from 'constants/routing';
import { useToast, useToggleOpen } from 'hooks';
import useActionWithURL from 'hooks/use-action-with-url';
import { useTranslation } from 'i18n';
import { Experiment } from '@types';
import { isNotEmptyObject } from 'utils/data-type';
import { stringifyParams, useSearchParams } from 'utils/search-params';
import ConfirmModal from 'elements/confirm-modal';
import PageLayout from 'elements/page-layout';
import { useFetchExperiments } from './collection-loader/use-fetch-experiment';
import GoalsConnectionModal from './experiments-modal/goals-connection-modal';
import PageContent from './page-content';
import StopExperimentModal from './stop-experiment-modal';
import { ExperimentActionsType } from './types';

const PageLoader = () => {
  const { t } = useTranslation(['common', 'table', 'message']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const editable = can(consoleAccount!, 'experiment:write');
  const { notify, errorNotify } = useToast();
  const { searchOptions } = useSearchParams();

  const queryString = useMemo(
    () =>
      isNotEmptyObject(searchOptions)
        ? `?${decodeURIComponent(stringifyParams(searchOptions))}`
        : '',
    [searchOptions]
  );

  const [selectedExperiment, setSelectedExperiment] = useState<Experiment>();
  const [isArchiving, setIsArchiving] = useState<boolean>();
  const [isStop, setIsStop] = useState<boolean>();

  const [openConfirmModal, onOpenConfirmModal, onCloseConfirmModal] =
    useToggleOpen(false);
  const [openGoalsModal, onOpenGoalsModal, onCloseGoalsModal] =
    useToggleOpen(false);
  const [
    openToggleExperimentModal,
    onOpenToggleExperimentModal,
    onCloseToggleExperimentModal
  ] = useToggleOpen(false);

  const navigate = useNavigate();
  const { isEdit, onOpenAddModal, params } = useActionWithURL({
    closeModalPath: `/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}${queryString}`
  });

  const {
    data: collection,
    isLoading,
    refetch,
    isError
  } = useFetchExperiments({
    environmentId: currentEnvironment.id
  });

  const summary = useMemo(() => collection?.summary, [collection]);

  const mutation = useMutation({
    mutationFn: async (params: ExperimentUpdaterParams) => {
      return experimentUpdater(params);
    },
    onSuccess: () => {
      onCloseConfirmModal();
      onCloseToggleExperimentModal();
      mutation.reset();
      notify({
        message: t('message:collection-action-success', {
          collection: t('source-type.experiment'),
          action: t('updated')
        })
      });
    },
    onError: error => errorNotify(error)
  });

  const onHandleArchive = () => {
    if (selectedExperiment?.id) {
      mutation.mutate({
        id: selectedExperiment?.id,
        archived: isArchiving,
        environmentId: currentEnvironment.id
      });
    }
  };

  const onToggleExperiment = (ruleVariationId?: string) => {
    if (selectedExperiment?.id) {
      mutation.mutate({
        id: selectedExperiment?.id,
        environmentId: currentEnvironment.id,
        startAt: selectedExperiment.startAt,
        stopAt: selectedExperiment.stopAt,
        status: {
          status: isStop ? 'FORCE_STOPPED' : 'RUNNING'
        },
        ...(ruleVariationId ? { ruleVariationId } : {})
      });
    }
  };

  const onHandleActions = useCallback(
    (item: Experiment, type: ExperimentActionsType) => {
      if (type === 'EDIT') {
        navigate(
          `/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}/${item.id}/settings`
        );
        return;
      }
      setSelectedExperiment(item);
      if (type === 'GOALS-CONNECTION') {
        return onOpenGoalsModal();
      }
      if (['START', 'STOP'].includes(type)) {
        setIsStop(type === 'STOP');
        return onOpenToggleExperimentModal();
      }
      setIsArchiving(type === 'ARCHIVE');
      return onOpenConfirmModal();
    },
    [currentEnvironment, navigate, queryString]
  );

  if (isEdit && params.experimentId) {
    return (
      <Navigate
        to={`/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}/${params.experimentId}/settings`}
        replace
      />
    );
  }

  return (
    <>
      {isLoading ? (
        <PageLayout.LoadingState />
      ) : isError ? (
        <PageLayout.ErrorState onRetry={refetch} />
      ) : (
        <PageContent
          disabled={!editable}
          summary={summary}
          onAdd={onOpenAddModal}
          onHandleActions={onHandleActions}
        />
      )}
      {openConfirmModal && (
        <ConfirmModal
          isOpen={openConfirmModal}
          onClose={onCloseConfirmModal}
          onSubmit={onHandleArchive}
          title={
            isArchiving
              ? t(`table:popover.archive-experiment`)
              : t(`table:popover.unarchive-experiment`)
          }
          description={
            <Trans
              i18nKey={
                isArchiving
                  ? 'table:experiment.confirm-archive-desc'
                  : 'table:experiment.confirm-unarchive-desc'
              }
              values={{ name: selectedExperiment?.name }}
              components={{ bold: <strong /> }}
            />
          }
          loading={mutation.isPending}
        />
      )}
      {openToggleExperimentModal && isStop && selectedExperiment && (
        <StopExperimentModal
          experiment={selectedExperiment}
          isOpen={openToggleExperimentModal}
          onClose={onCloseToggleExperimentModal}
          onSubmit={onToggleExperiment}
          loading={mutation.isPending}
          disabled={!editable}
        />
      )}
      {openToggleExperimentModal && !isStop && (
        <ConfirmModal
          isOpen={openToggleExperimentModal}
          onClose={onCloseToggleExperimentModal}
          onSubmit={() => onToggleExperiment()}
          title={t(`table:popover.start-experiment`)}
          description={
            <Trans
              i18nKey="table:experiment.confirm-start-desc"
              values={{ name: selectedExperiment?.name }}
              components={{ bold: <strong /> }}
            />
          }
          loading={mutation.isPending}
          disabled={!editable}
        />
      )}
      {openGoalsModal && selectedExperiment && (
        <GoalsConnectionModal
          isOpen={openGoalsModal}
          experiment={selectedExperiment}
          onClose={onCloseGoalsModal}
        />
      )}
    </>
  );
};

export default PageLoader;
