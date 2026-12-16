import { useMemo, useState } from 'react';
import { Trans } from 'react-i18next';
import {
  holdoutGroupAnalysisStarter,
  holdoutGroupArchiver,
  holdoutGroupDeleter,
  holdoutGroupStarter,
  holdoutGroupStopper
} from '@api/holdout-group';
import { useMutation } from '@tanstack/react-query';
import { useToast, useToggleOpen } from 'hooks';
import { useHoldoutErrorNotify } from 'hooks/use-holdout-error-notify';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import {
  getHoldoutGroupActionAvailability,
  HoldoutGroupAction
} from 'utils/holdout-group';
import ConfirmModal from 'elements/confirm-modal';
import ActionButton from './action-button';
import EditModal from './edit-modal';

type LifecycleAction = Extract<
  HoldoutGroupAction,
  'START' | 'START_ANALYSIS' | 'STOP' | 'ARCHIVE' | 'DELETE'
>;

// The translation keys of the confirmation of each action, by whether the
// group is measured. A confirmation says what the action does to the users
// that are held out and to the measurement.
const CONFIRMATIONS: Record<
  LifecycleAction,
  { title: string; description: string; measured?: string; segment?: string }
> = {
  START: {
    title: 'actions.start',
    description: 'confirm.start',
    measured: 'confirm.start-measured',
    segment: 'confirm.start-segment'
  },
  START_ANALYSIS: {
    title: 'actions.start-analysis',
    description: 'confirm.start-analysis',
    measured: 'confirm.start-analysis-measured'
  },
  STOP: {
    title: 'actions.stop',
    description: 'confirm.stop',
    measured: 'confirm.stop-measured'
  },
  ARCHIVE: { title: 'actions.archive', description: 'confirm.archive' },
  DELETE: { title: 'actions.delete', description: 'confirm.delete' }
};

const DONE_MESSAGES: Record<LifecycleAction, string> = {
  START: 'done.started',
  START_ANALYSIS: 'done.analysis-started',
  STOP: 'done.stopped',
  ARCHIVE: 'done.archived',
  DELETE: 'done.deleted'
};

const HeaderActions = ({
  holdoutGroup,
  isOrganizationAdmin,
  onDeleted
}: {
  holdoutGroup: HoldoutGroup;
  isOrganizationAdmin: boolean;
  onDeleted: () => void;
}) => {
  const { t } = useTranslation(['holdout', 'common']);
  const { notify } = useToast();
  const holdoutErrorNotify = useHoldoutErrorNotify();
  const [confirming, setConfirming] = useState<LifecycleAction>();
  const [isOpenEdit, onOpenEdit, onCloseEdit] = useToggleOpen(false);

  const availability = useMemo(() => {
    const of = (action: HoldoutGroupAction) =>
      getHoldoutGroupActionAvailability(
        action,
        holdoutGroup,
        isOrganizationAdmin
      );
    return {
      UPDATE: of('UPDATE'),
      START: of('START'),
      START_ANALYSIS: of('START_ANALYSIS'),
      STOP: of('STOP'),
      ARCHIVE: of('ARCHIVE'),
      DELETE: of('DELETE')
    };
  }, [holdoutGroup, isOrganizationAdmin]);

  const mutation = useMutation({
    mutationFn: async (action: LifecycleAction) => {
      const params = {
        id: holdoutGroup.id,
        environmentId: holdoutGroup.environmentId
      };
      switch (action) {
        case 'START':
          return holdoutGroupStarter(params);
        case 'START_ANALYSIS':
          return holdoutGroupAnalysisStarter(params);
        case 'STOP':
          return holdoutGroupStopper(params);
        case 'ARCHIVE':
          return holdoutGroupArchiver(params);
        case 'DELETE':
          return holdoutGroupDeleter(params);
      }
    },
    onSuccess: (_, action) => {
      setConfirming(undefined);
      notify({ message: t(DONE_MESSAGES[action]) });
      if (action === 'DELETE') onDeleted();
    },
    onError: error => holdoutErrorNotify(error)
  });

  const confirmation = confirming ? CONFIRMATIONS[confirming] : undefined;
  const isMeasured = !!holdoutGroup.goalIds?.length;

  return (
    <div className="flex flex-wrap items-center gap-3 mt-4">
      <ActionButton
        availability={availability.START}
        size="sm"
        onClick={() => setConfirming('START')}
      >
        {t('actions.start')}
      </ActionButton>
      <ActionButton
        availability={availability.START_ANALYSIS}
        size="sm"
        onClick={() => setConfirming('START_ANALYSIS')}
      >
        {t('actions.start-analysis')}
      </ActionButton>
      <ActionButton
        availability={availability.STOP}
        size="sm"
        variant="negative"
        onClick={() => setConfirming('STOP')}
      >
        {t('actions.stop')}
      </ActionButton>
      <ActionButton
        availability={availability.UPDATE}
        size="sm"
        variant="secondary"
        onClick={onOpenEdit}
      >
        {t('actions.edit')}
      </ActionButton>
      <ActionButton
        availability={availability.ARCHIVE}
        size="sm"
        variant="secondary"
        onClick={() => setConfirming('ARCHIVE')}
      >
        {t('actions.archive')}
      </ActionButton>
      <ActionButton
        availability={availability.DELETE}
        size="sm"
        variant="secondary"
        onClick={() => setConfirming('DELETE')}
      >
        {t('actions.delete')}
      </ActionButton>

      {confirming && confirmation && (
        <ConfirmModal
          isOpen
          title={t(confirmation.title)}
          submitText={t(confirmation.title)}
          loading={mutation.isPending}
          onClose={() => setConfirming(undefined)}
          onSubmit={() => mutation.mutate(confirming)}
          description={
            <div className="flex flex-col gap-y-3">
              <p>
                <Trans
                  i18nKey={`holdout:${confirmation.description}`}
                  values={{ name: holdoutGroup.name }}
                  components={{ bold: <strong /> }}
                />
              </p>
              {confirmation.segment &&
                holdoutGroup.assignmentType === 'SEGMENT' && (
                  <p>{t(confirmation.segment)}</p>
                )}
              {confirmation.measured && isMeasured && (
                <p>{t(confirmation.measured)}</p>
              )}
            </div>
          }
        />
      )}
      {isOpenEdit && (
        <EditModal
          isOpen={isOpenEdit}
          holdoutGroup={holdoutGroup}
          onClose={onCloseEdit}
        />
      )}
    </div>
  );
};

export default HeaderActions;
