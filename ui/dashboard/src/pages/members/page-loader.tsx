import { useCallback, useRef, useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { accountDisable, accountEnable } from '@api/account';
import { accountDeleter } from '@api/account/account-deleter';
import { apiKeyUpdater } from '@api/api-key';
import { useMutation } from '@tanstack/react-query';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useToast } from 'hooks';
import { useToggleOpen } from 'hooks/use-toggle-open';
import { Account } from '@types';
import ConfirmModal from 'elements/confirm-modal';
import AddMemberModal from './member-modal/add-member-modal';
import DeleteMemberModal from './member-modal/delete-member-modal';
import DisableMemberModal from './member-modal/disable-member-modal';
import EditMemberModal from './member-modal/edit-member-modal';
import MemberDetailsModal from './member-modal/member-details-modal';
import PageContent from './page-content';
import { MemberActionsType } from './types';
import { APIKeyDisableTarget, changeMemberAccount } from './utils';

const PageLoader = () => {
  const { notify } = useToast();
  const { t } = useTranslation(['table', 'message', 'common']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  const [selectedMember, setSelectedMember] = useState<Account>();
  const [isDisabling, setIsDisabling] = useState<boolean>(false);

  const [isOpenAddModal, onOpenAddModal, onCloseAddModal] =
    useToggleOpen(false);

  const [isOpenDetailsModal, onOpenDetailsModal, onCloseDetailsModal] =
    useToggleOpen(false);

  const [isOpenDeleteModal, onOpenDeleteModal, onCloseDeleteModal] =
    useToggleOpen(false);

  const [isOpenEditModal, onOpenEditModal, onCloseEditModal] =
    useToggleOpen(false);

  const [openConfirmModal, onOpenConfirmModal, onCloseConfirmModal] =
    useToggleOpen(false);

  // These refs are set as soon as a change is submitted and cleared when it
  // settles. The modals cannot be closed in between: closing would reset the
  // mutation while the key updates and the account change keep running.
  // Refs are used because the dialog keeps the first onClose it receives.
  const isDeletingRef = useRef(false);
  const isChangingStateRef = useRef(false);

  const mutation = useMutation({
    mutationFn: async ({
      member,
      targets
    }: {
      member: Account;
      targets: APIKeyDisableTarget[];
    }) =>
      changeMemberAccount({
        targets,
        updater: apiKeyUpdater,
        onAccountChange: () =>
          accountDeleter({
            email: member.email,
            organizationId: member.organizationId
          })
      }),
    onSuccess: result => {
      // When a key could not be disabled, the member is left unchanged and
      // the modal stays open with the report so the admin can retry.
      if (!result.accountChanged) return;
      onCloseDeleteModal();
      notify({
        message: t('message:collection-action-success', {
          collection: t('common:member'),
          action: t('common:deleted')
        })
      });
      mutation.reset();
    },
    onSettled: () => {
      isDeletingRef.current = false;
    }
  });

  const onDeleteMember = (targets: APIKeyDisableTarget[]) => {
    if (selectedMember && !isDeletingRef.current) {
      isDeletingRef.current = true;
      mutation.mutate({ member: selectedMember, targets });
    }
  };

  const onCloseDeleteMemberModal = () => {
    if (isDeletingRef.current) return;
    onCloseDeleteModal();
    mutation.reset();
  };

  const mutationState = useMutation({
    mutationFn: async ({
      email,
      targets
    }: {
      email: string;
      targets: APIKeyDisableTarget[];
    }) => {
      const archiveMutation = isDisabling ? accountDisable : accountEnable;

      return changeMemberAccount({
        targets,
        updater: apiKeyUpdater,
        onAccountChange: () =>
          archiveMutation({
            email,
            organizationId: currentEnvironment.organizationId
          })
      });
    },
    onSuccess: result => {
      // When a key could not be disabled, the member is left unchanged and
      // the modal stays open with the report so the admin can retry.
      if (!result.accountChanged) return;
      onCloseConfirmModal();
      mutationState.reset();
    },
    onSettled: () => {
      isChangingStateRef.current = false;
    }
  });

  const onHandleDisable = (targets: APIKeyDisableTarget[] = []) => {
    if (selectedMember?.email && !isChangingStateRef.current) {
      isChangingStateRef.current = true;
      mutationState.mutate({ email: selectedMember.email, targets });
    }
  };

  const onCloseStateModal = () => {
    if (isChangingStateRef.current) return;
    onCloseConfirmModal();
    mutationState.reset();
  };

  const onHandleActions = useCallback(
    (member: Account, type: MemberActionsType) => {
      setSelectedMember(member);
      switch (type) {
        case 'EDIT':
          return onOpenEditModal();
        case 'DELETE':
          return onOpenDeleteModal();
        case 'DETAILS':
          return onOpenDetailsModal();
        case 'DISABLE':
        case 'ENABLE':
          setIsDisabling(type === 'DISABLE');
          return onOpenConfirmModal();
        default:
          return;
      }
    },
    []
  );

  return (
    <>
      <PageContent onAdd={onOpenAddModal} onHandleActions={onHandleActions} />
      {isOpenAddModal && (
        <AddMemberModal isOpen={isOpenAddModal} onClose={onCloseAddModal} />
      )}
      {isOpenEditModal && (
        <EditMemberModal
          isOpen={isOpenEditModal}
          onClose={onCloseEditModal}
          member={selectedMember!}
        />
      )}
      {isOpenDeleteModal && (
        <DeleteMemberModal
          isOpen={isOpenDeleteModal}
          onClose={onCloseDeleteMemberModal}
          member={selectedMember!}
          loading={mutation.isPending}
          result={mutation.data}
          onSubmit={onDeleteMember}
        />
      )}
      {isOpenDetailsModal && (
        <MemberDetailsModal
          isOpen={isOpenDetailsModal}
          onClose={onCloseDetailsModal}
          member={selectedMember!}
        />
      )}
      {openConfirmModal && isDisabling && (
        <DisableMemberModal
          isOpen={openConfirmModal}
          member={selectedMember!}
          loading={mutationState.isPending}
          result={mutationState.data}
          onClose={onCloseStateModal}
          onSubmit={onHandleDisable}
        />
      )}
      {openConfirmModal && !isDisabling && (
        <ConfirmModal
          isOpen={openConfirmModal}
          onClose={onCloseStateModal}
          onSubmit={() => onHandleDisable()}
          title={t(`table:popover.enable-member`)}
          description={
            <Trans
              i18nKey="table:members.confirm-enable-desc"
              values={{ email: selectedMember?.email }}
              components={{ bold: <strong /> }}
            />
          }
          loading={mutationState.isPending}
        />
      )}
    </>
  );
};

export default PageLoader;
