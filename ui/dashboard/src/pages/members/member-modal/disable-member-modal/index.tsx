import { Trans } from 'react-i18next';
import { useTranslation } from 'i18n';
import { Account } from '@types';
import { cn } from 'utils/style';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import DialogModal from 'components/modal/dialog';
import { APIKeyDisableTarget, MemberAccountChangeResult } from '../../utils';
import {
  MemberAPIKeysSection,
  useMemberAPIKeyChoices
} from '../member-api-keys';

export type DisableMemberModalProps = {
  isOpen: boolean;
  member: Account;
  loading: boolean;
  result?: MemberAccountChangeResult;
  onClose: () => void;
  onSubmit: (targets: APIKeyDisableTarget[]) => void;
};

// DisableMemberModal confirms disabling a member. When the member maintains
// API keys, it lists them so the admin can choose to keep or disable each one.
const DisableMemberModal = ({
  isOpen,
  member,
  loading,
  result,
  onClose,
  onSubmit
}: DisableMemberModalProps) => {
  const { t } = useTranslation(['common', 'table']);
  const choices = useMemberAPIKeyChoices(member, result, loading);

  return (
    <DialogModal
      className={cn(choices.hasAPIKeys ? 'w-[700px]' : 'w-[500px]')}
      title={t('table:popover.disable-member')}
      isOpen={isOpen}
      onClose={onClose}
      closeOnPressEscape={!loading}
      closeOnClickOutside={!loading}
    >
      <div className="flex flex-col w-full items-start gap-y-6 px-5 py-8">
        <div className="typo-para-medium text-gray-700 w-full">
          <Trans
            i18nKey="table:members.confirm-disable-desc"
            values={{ email: member.email }}
            components={{ bold: <strong /> }}
          />
        </div>
        <MemberAPIKeysSection choices={choices} disabled={loading} />
      </div>

      <ButtonBar
        secondaryButton={
          <Button
            loading={loading}
            disabled={
              choices.isLoading || choices.isFetching || choices.isError
            }
            onClick={() => onSubmit(choices.getTargets())}
          >
            {t('submit')}
          </Button>
        }
        primaryButton={
          <Button onClick={onClose} variant="secondary" disabled={loading}>
            {t('cancel')}
          </Button>
        }
      />
    </DialogModal>
  );
};

export default DisableMemberModal;
