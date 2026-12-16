import { Trans } from 'react-i18next';
import { useHoldoutIndicatorGroups } from 'hooks/use-holdout-indicator-groups';
import { useTranslation } from 'i18n';
import { Feature } from '@types';
import { findHoldoutFlagTarget, HoldoutFlagTarget } from 'utils/holdout-group';
import { cn } from 'utils/style';
import { IconInfoFilled } from '@icons';
import { formatHoldoutGroupDateTime } from 'pages/holdout-groups/format';
import Icon from 'components/icon';
import { Tooltip } from 'components/tooltip';
import { HoldoutGroupLink, HoldoutNotice } from './index';

// The variation the held-out users get, by its name, or by its value when it
// has no name. The ID when the flag no longer has the variation.
const getHoldoutVariationLabel = (
  feature: Pick<Feature, 'variations'>,
  variationId: string
) => {
  const variation = feature.variations?.find(item => item.id === variationId);
  return variation ? variation.name || variation.value : variationId;
};

// Says on the page of a flag that a holdout applies to it, with a link to
// the group. It changes nothing: the holdout is changed on the page of the
// group.
export const HoldoutFlagBadge = ({
  feature,
  className
}: {
  feature: Feature;
  className?: string;
}) => {
  const { t } = useTranslation(['holdout']);
  const { groups } = useHoldoutIndicatorGroups('ACTIVE');
  const target = findHoldoutFlagTarget(groups, feature.id);
  if (!target) return null;

  const isServing = target.phase === 'SERVING';
  const startAt = formatHoldoutGroupDateTime(target.group.startAt);

  return (
    <div
      className={cn(
        'flex items-center w-fit max-w-full gap-x-2 px-2 py-1.5 rounded typo-para-small',
        'bg-accent-blue-50 text-accent-blue-500',
        className
      )}
    >
      <p>
        <Trans
          i18nKey={
            isServing
              ? 'holdout:indicators.flag.badge-serving'
              : 'holdout:indicators.flag.badge-waiting'
          }
          values={{ startAt }}
          components={{ group: <HoldoutGroupLink group={target.group} /> }}
        />
      </p>
      <Tooltip
        asChild={false}
        align="start"
        className="max-w-[400px]"
        content={t(
          isServing
            ? 'indicators.flag.badge-serving-tooltip'
            : 'indicators.flag.badge-waiting-tooltip',
          {
            variation: getHoldoutVariationLabel(
              feature,
              target.holdoutVariationId
            )
          }
        )}
        trigger={
          <div className="flex-center">
            <Icon icon={IconInfoFilled} size="xxs" color="accent-blue-500" />
          </div>
        }
      />
    </div>
  );
};

// What the confirmation of turning a flag off says about the users a holdout
// group holds out: the switch does not reach them. It names the group and
// the accounts that created and last changed it, because releasing those
// users takes an organization admin.
export const HoldoutFlagDisableWarning = ({
  feature,
  target,
  className
}: {
  feature: Pick<Feature, 'variations'>;
  target: HoldoutFlagTarget;
  className?: string;
}) => {
  const { t } = useTranslation(['holdout']);
  const { group } = target;
  const isServing = target.phase === 'SERVING';

  return (
    <HoldoutNotice
      type="warning"
      className={className}
      title={t('indicators.flag.disable-title')}
    >
      <Trans
        i18nKey={
          isServing
            ? 'holdout:indicators.flag.disable-serving'
            : 'holdout:indicators.flag.disable-waiting'
        }
        values={{
          variation: getHoldoutVariationLabel(
            feature,
            target.holdoutVariationId
          ),
          startAt: formatHoldoutGroupDateTime(group.startAt)
        }}
        components={{ group: <HoldoutGroupLink group={group} /> }}
      />{' '}
      {group.updatedBy && group.updatedBy !== group.createdBy
        ? t('indicators.flag.disable-owners', {
            createdBy: group.createdBy,
            updatedBy: group.updatedBy
          })
        : t('indicators.flag.disable-owner', { createdBy: group.createdBy })}
    </HoldoutNotice>
  );
};

// What the confirmation of turning a flag off says when it could not read
// the groups: it does not know whether a group holds users out of the flag.
export const HoldoutFlagDisableUnknown = ({
  className
}: {
  className?: string;
}) => {
  const { t } = useTranslation(['holdout']);
  return (
    <HoldoutNotice
      type="warning"
      className={className}
      title={t('indicators.flag.disable-unknown-title')}
    >
      {t('indicators.flag.disable-unknown')}
    </HoldoutNotice>
  );
};

// Why the archive action of a flag is disabled: the flag is a current target
// of a waiting or serving holdout group.
export const HoldoutFlagArchiveNotice = ({
  target,
  className
}: {
  target: HoldoutFlagTarget;
  className?: string;
}) => {
  const { t } = useTranslation(['holdout']);
  return (
    <HoldoutNotice
      type="warning"
      className={className}
      title={t('indicators.flag.archive-blocked-title')}
    >
      <Trans
        i18nKey="holdout:indicators.flag.archive-blocked"
        components={{ group: <HoldoutGroupLink group={target.group} /> }}
      />
    </HoldoutNotice>
  );
};
