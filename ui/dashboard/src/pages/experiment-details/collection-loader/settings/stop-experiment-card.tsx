import { experimentUpdater } from '@api/experiment';
import { useMutation } from '@tanstack/react-query';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import { useToast, useToggleOpen } from 'hooks';
import { useTranslation } from 'i18n';
import { Experiment } from '@types';
import { IconStopExperiment } from '@icons';
import StopExperimentModal from 'pages/experiments/stop-experiment-modal';
import Button from 'components/button';
import Icon from 'components/icon';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';

// Stops the whole experiment, and with it the running iteration.
const StopExperimentCard = ({ experiment }: { experiment: Experiment }) => {
  const { t } = useTranslation(['table', 'common', 'message']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const editable = can(consoleAccount!, 'experiment:write');
  const { notify, errorNotify } = useToast();
  const [isOpen, onOpen, onClose] = useToggleOpen(false);

  const mutation = useMutation({
    mutationFn: (ruleVariationId?: string) =>
      experimentUpdater({
        id: experiment.id,
        environmentId: currentEnvironment.id,
        status: { status: 'FORCE_STOPPED' },
        ...(ruleVariationId ? { ruleVariationId } : {})
      }),
    onSuccess: () => {
      onClose();
      notify({
        message: t('message:collection-action-success', {
          collection: t('common:source-type.experiment'),
          action: t('common:stopped')
        })
      });
    },
    onError: error => errorNotify(error)
  });

  if (!['RUNNING', 'WAITING'].includes(experiment.status)) return null;

  // A holdout experiment is stopped through its holdout group.
  if (experiment.kind === 'HOLDOUT') return null;

  return (
    <div className="flex items-center justify-between w-full gap-x-4 p-5 shadow-card rounded-lg bg-white">
      <div className="flex flex-col gap-y-1">
        <p className="text-gray-800 typo-head-bold-small">
          {t('popover.stop-experiment')}
        </p>
        <p className="typo-para-small text-gray-600">
          {t('experiment-iteration.stop-experiment-desc')}
        </p>
      </div>
      <DisabledButtonTooltip
        hidden={editable}
        trigger={
          <Button
            type="button"
            variant="secondary"
            disabled={!editable}
            className="whitespace-nowrap text-accent-red-500"
            onClick={onOpen}
          >
            <Icon icon={IconStopExperiment} size="sm" />
            {t('popover.stop-experiment')}
          </Button>
        }
      />
      {isOpen && (
        <StopExperimentModal
          experiment={experiment}
          isOpen={isOpen}
          onClose={onClose}
          onSubmit={ruleVariationId => mutation.mutate(ruleVariationId)}
          loading={mutation.isPending}
        />
      )}
    </div>
  );
};

export default StopExperimentCard;
