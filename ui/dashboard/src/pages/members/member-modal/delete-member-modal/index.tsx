import { Trans } from 'react-i18next';
import { useTranslation } from 'i18n';
import { Account } from '@types';
import { cn } from 'utils/style';
import { IconDelete } from '@icons';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import DialogModal from 'components/modal/dialog';
import { APIKeyDisableTarget, MemberAccountChangeResult } from '../../utils';
import {
  MemberAPIKeysSection,
  useMemberAPIKeyChoices
} from '../member-api-keys';

export type DeleteMemberProps = {
  onSubmit: (targets: APIKeyDisableTarget[]) => void;
  isOpen: boolean;
  onClose: () => void;
  member: Account;
  loading: boolean;
  result?: MemberAccountChangeResult;
};

const DeleteMemberModal = ({
  onSubmit,
  isOpen,
  onClose,
  member,
  loading,
  result
}: DeleteMemberProps) => {
  const { t } = useTranslation(['common']);
  const choices = useMemberAPIKeyChoices(member, result, loading);

  return (
    <DialogModal
      className={cn(choices.hasAPIKeys ? 'w-[800px]' : 'w-[500px]')}
      title={t(`delete-member`)}
      isOpen={isOpen}
      onClose={onClose}
      closeOnPressEscape={!loading}
      closeOnClickOutside={!loading}
    >
      <div className="py-8 px-5 flex flex-col gap-6 items-center justify-center">
        <IconDelete />
        <div className="typo-para-big text-gray-700 text-center">
          <Trans
            i18nKey="table:members.delete-member-desc"
            values={{ email: member.email }}
            components={{ bold: <strong /> }}
          />
        </div>
        <MemberAPIKeysSection choices={choices} disabled={loading} />
      </div>

      <ButtonBar
        secondaryButton={
          <Button
            variant="negative"
            loading={loading}
            disabled={
              choices.isLoading || choices.isFetching || choices.isError
            }
            className="w-24"
            onClick={() => onSubmit(choices.getTargets())}
          >
            {t(`delete`)}
          </Button>
        }
        primaryButton={
          <Button onClick={onClose} variant="secondary" disabled={loading}>
            {t(`cancel`)}
          </Button>
        }
      />
    </DialogModal>
  );
};

export default DeleteMemberModal;
