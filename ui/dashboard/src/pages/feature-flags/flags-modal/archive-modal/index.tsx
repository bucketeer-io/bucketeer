import { FormProvider, useForm } from 'react-hook-form';
import { yupResolver } from '@hookform/resolvers/yup';
import { can, getCurrentEnvironment, useAuth } from 'auth';
import { useHoldoutConfirmationGroups } from 'hooks/use-holdout-indicator-groups';
import { useTranslation } from 'i18n';
import * as yup from 'yup';
import { Feature } from '@types';
import {
  findHoldoutFlagTarget,
  isFlagArchiveBlockedByHoldout
} from 'utils/holdout-group';
import { cn } from 'utils/style';
import { DependentFlagWarning } from 'pages/feature-flag-details/targeting/prerequisite-rule';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import Form from 'components/form';
import DialogModal from 'components/modal/dialog';
import TextArea from 'components/textarea';
import { HoldoutFlagArchiveNotice } from 'elements/holdout-indicator/flag-indicators';
import ArchiveWarning from './archive-warning';

export type ArchiveModalProps = {
  isArchiving: boolean;
  isShowWarning: boolean;
  isOpen: boolean;
  title: string;
  description: React.ReactElement | string;
  className?: string;
  isLoading?: boolean;
  dependentFlags?: Feature[];
  // The flag the dialog archives or unarchives.
  feature?: Pick<Feature, 'id'>;
  onClose: () => void;
  onSubmit: ({ comment }: { comment?: string }) => Promise<void>;
};

const ArchiveModal = ({
  isArchiving,
  isShowWarning,
  isOpen,
  title,
  description,
  className,
  isLoading,
  dependentFlags,
  feature,
  onClose,
  onSubmit
}: ArchiveModalProps) => {
  const { t } = useTranslation(['common', 'form']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const editable = can(consoleAccount!, 'feature:write');

  // The API rejects archiving a flag that is a current target of a waiting
  // or serving holdout group. The dialog reads the groups when it opens and
  // does not offer the archive until that read has ended. A read that fails
  // leaves it without groups: the archive is offered and the API decides.
  const hasHoldoutCheck = isArchiving && !!feature;
  const { groups: holdoutGroups, isChecking: isCheckingHoldout } =
    useHoldoutConfirmationGroups({ enabled: hasHoldoutCheck });
  const holdoutTarget = hasHoldoutCheck
    ? findHoldoutFlagTarget(holdoutGroups, feature?.id)
    : undefined;
  const isWaitingForHoldout = hasHoldoutCheck && isCheckingHoldout;
  const isBlockedByHoldout = isFlagArchiveBlockedByHoldout(
    holdoutTarget,
    isWaitingForHoldout
  );

  const formSchema = yup.object().shape({
    comment: currentEnvironment?.requireComment
      ? yup.string().required()
      : yup.string()
  });

  const form = useForm({
    resolver: yupResolver(formSchema),
    defaultValues: {
      comment: ''
    }
  });

  const {
    formState: { isValid, isSubmitting }
  } = form;

  return (
    <DialogModal
      className="w-[500px]"
      title={title}
      isOpen={isOpen}
      onClose={onClose}
    >
      <div
        className={cn(
          'flex flex-col w-full gap-y-5 items-start p-5',
          className
        )}
      >
        <div className="typo-para-small text-gray-600 w-full">
          {description}
        </div>
        {dependentFlags && !!dependentFlags?.length && (
          <DependentFlagWarning dependentFlags={dependentFlags} />
        )}
        {holdoutTarget && <HoldoutFlagArchiveNotice target={holdoutTarget} />}
        {isShowWarning && <ArchiveWarning />}
        <FormProvider {...form}>
          <Form className="w-full" onSubmit={form.handleSubmit(onSubmit)}>
            <Form.Field
              control={form.control}
              name="comment"
              render={({ field }) => (
                <Form.Item className="py-0">
                  <Form.Label required={currentEnvironment?.requireComment}>
                    {t('form:comment-for-update')}
                  </Form.Label>
                  <Form.Control>
                    <TextArea
                      placeholder={`${t('form:placeholder-comment')}`}
                      rows={3}
                      disabled={!editable}
                      {...field}
                    />
                  </Form.Control>
                  <Form.Message />
                </Form.Item>
              )}
            />
          </Form>
        </FormProvider>
      </div>

      <ButtonBar
        secondaryButton={
          <Button
            loading={isSubmitting || isLoading || isWaitingForHoldout}
            disabled={
              !isValid ||
              !editable ||
              !!dependentFlags?.length ||
              isBlockedByHoldout
            }
            onClick={form.handleSubmit(onSubmit)}
          >
            {t(isArchiving ? `archive-flag` : 'unarchive-flag')}
          </Button>
        }
        primaryButton={
          <Button onClick={onClose} variant="secondary">
            {t(`cancel`)}
          </Button>
        }
      />
    </DialogModal>
  );
};

export default ArchiveModal;
