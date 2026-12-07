import { useCallback, useMemo } from 'react';
import { Trans } from 'react-i18next';
import { featureUpdater } from '@api/features';
import { useQueryFeatures } from '@queries/features';
import { useMutation } from '@tanstack/react-query';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useToast, useToggleOpen } from 'hooks';
import { useHoldoutIndicatorGroups } from 'hooks/use-holdout-indicator-groups';
import { useTranslation } from 'i18n';
import { Feature, FeatureUpdaterParams } from '@types';
import { getDependentFlags } from 'utils/feature-dependencies';
import {
  findHoldoutFlagTarget,
  isFlagArchiveBlockedByHoldout
} from 'utils/holdout-group';
import { DependentFlagWarning } from 'pages/feature-flag-details/targeting/prerequisite-rule';
import { getFlagStatus } from 'pages/feature-flags/collection-layout/elements/utils';
import ArchiveModal from 'pages/feature-flags/flags-modal/archive-modal';
import { FeatureActivityStatus } from 'pages/feature-flags/types';
import Button from 'components/button';
import Card from 'elements/card';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';
import { HoldoutFlagArchiveNotice } from 'elements/holdout-indicator/flag-indicators';

const ArchiveFlag = ({
  feature,
  disabled
}: {
  feature: Feature;
  disabled: boolean;
}) => {
  const { t } = useTranslation(['common', 'form', 'table', 'message']);
  const { notify, errorNotify } = useToast();
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  const [
    isOpenArchiveFlagModal,
    onOpenArchiveFlagModal,
    onCloseArchiveFlagModal
  ] = useToggleOpen(false);

  const { data: collection } = useQueryFeatures({
    params: {
      cursor: String(0),
      environmentId: currentEnvironment.id,
      archived: false
    },
    enabled: !!currentEnvironment
  });

  const features = useMemo(() => collection?.features || [], [collection]);

  const activeFeatures = useMemo(
    () => features.filter(item => !item.archived),
    [features]
  );
  const dependentFlags = getDependentFlags([feature], activeFeatures);

  // The API rejects archiving a flag that is a current target of a waiting
  // or serving holdout group, so the action is not offered for one.
  const { groups: holdoutGroups } = useHoldoutIndicatorGroups('ACTIVE', {
    enabled: !feature.archived
  });
  const holdoutTarget = feature.archived
    ? undefined
    : findHoldoutFlagTarget(holdoutGroups, feature.id);
  const isBlockedByHoldout = isFlagArchiveBlockedByHoldout(holdoutTarget);

  const mutation = useMutation({
    mutationFn: async (params: Partial<FeatureUpdaterParams>) => {
      return featureUpdater(params);
    },
    onSuccess: () => {
      onCloseArchiveFlagModal();
      notify({
        message: t('message:collection-action-success', {
          collection: t('common:source-type.feature-flag'),
          action: t('updated')
        })
      });
      mutation.reset();
    },
    onError: error => errorNotify(error)
  });

  const onSubmit = useCallback(
    async ({ comment }: { comment?: string }) => {
      mutation.mutate({
        id: feature.id,
        environmentId: currentEnvironment.id,
        archived: !feature.archived,
        comment
      });
    },
    [currentEnvironment, feature]
  );

  return (
    <Card>
      <p className="typo-head-bold-small text-gray-800">
        {t(feature.archived ? 'unarchive-flag' : 'archive-flag')}
      </p>
      <p className="typo-para-small text-gray-500">
        {t(
          feature.archived
            ? 'form:unarchive-flag-desc'
            : 'form:archive-flag-desc'
        )}
      </p>
      {dependentFlags?.length > 0 && (
        <DependentFlagWarning dependentFlags={dependentFlags} />
      )}
      {holdoutTarget && <HoldoutFlagArchiveNotice target={holdoutTarget} />}
      <DisabledButtonTooltip
        align="start"
        hidden={!disabled}
        trigger={
          <Button
            disabled={
              disabled || !!dependentFlags?.length || isBlockedByHoldout
            }
            className="w-fit"
            variant="secondary"
            onClick={onOpenArchiveFlagModal}
          >
            {t(feature.archived ? 'unarchive-flag' : 'archive-flag')}
          </Button>
        }
      />
      {isOpenArchiveFlagModal && (
        <ArchiveModal
          isOpen={isOpenArchiveFlagModal}
          isArchiving={!feature.archived}
          feature={feature}
          isLoading={mutation.isPending}
          isShowWarning={
            !feature.archived &&
            getFlagStatus(feature) === FeatureActivityStatus.RECEIVING_TRAFFIC
          }
          title={
            !feature.archived
              ? t(`table:popover.archive-flag`)
              : t(`table:popover.unarchive-flag`)
          }
          description={
            <Trans
              i18nKey={
                !feature.archived
                  ? 'table:feature-flags.confirm-archive-desc'
                  : 'table:feature-flags.confirm-unarchive-desc'
              }
              values={{ name: feature.name }}
              components={{ text: <span /> }}
            />
          }
          onClose={onCloseArchiveFlagModal}
          onSubmit={onSubmit}
        />
      )}
    </Card>
  );
};

export default ArchiveFlag;
