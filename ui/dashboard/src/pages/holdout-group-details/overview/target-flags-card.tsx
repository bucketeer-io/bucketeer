import { useMemo, useState } from 'react';
import { Link } from 'react-router';
import { featureFetcher } from '@api/features';
import { holdoutGroupFeaturesRemover } from '@api/holdout-group';
import { FEATURE_QUERY_KEY } from '@queries/feature-details';
import { useMutation, useQueries } from '@tanstack/react-query';
import { getCurrentEnvironment, useAuth } from 'auth';
import { HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE } from 'constants/holdout-group';
import {
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES
} from 'constants/routing';
import { useToast, useToggleOpen } from 'hooks';
import { useHoldoutErrorNotify } from 'hooks/use-holdout-error-notify';
import { useTranslation } from 'i18n';
import { Feature, HoldoutGroup, HoldoutGroupFeature } from '@types';
import {
  getHoldoutGroupActionAvailability,
  getHoldoutGroupTargetFlagFreeze,
  isHoldoutGroupServing,
  isHoldoutGroupStopped,
  sortHoldoutGroupFeatures
} from 'utils/holdout-group';
import { formatHoldoutGroupDateTime } from 'pages/holdout-groups/format';
import Pagination from 'components/pagination';
import Card from 'elements/card';
import ConfirmModal from 'elements/confirm-modal';
import DateTooltip from 'elements/date-tooltip';
import ActionButton from '../elements/action-button';
import AddFlagsModal from './add-flags-modal';

const TargetFlagsCard = ({
  holdoutGroup,
  isOrganizationAdmin
}: {
  holdoutGroup: HoldoutGroup;
  isOrganizationAdmin: boolean;
}) => {
  const { t } = useTranslation(['holdout', 'common']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { notify } = useToast();
  const holdoutErrorNotify = useHoldoutErrorNotify();
  const [page, setPage] = useState(1);
  const [removing, setRemoving] = useState<HoldoutGroupFeature>();
  const [isOpenAdd, onOpenAdd, onCloseAdd] = useToggleOpen(false);

  const addAvailability = getHoldoutGroupActionAvailability(
    'ADD_FEATURES',
    holdoutGroup,
    isOrganizationAdmin
  );
  const removeAvailability = getHoldoutGroupActionAvailability(
    'REMOVE_FEATURES',
    holdoutGroup,
    isOrganizationAdmin
  );

  const features = useMemo(
    () => sortHoldoutGroupFeatures(holdoutGroup.features),
    [holdoutGroup.features]
  );
  const pageCount = Math.max(
    1,
    Math.ceil(features.length / HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE)
  );
  // The last page can disappear when a flag is removed.
  const currentPage = Math.min(page, pageCount);
  const visibleFeatures = features.slice(
    (currentPage - 1) * HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE,
    currentPage * HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE
  );

  // The group carries only the IDs of its flags and variations. The names
  // come from the flags, read for the rows that are shown.
  const flagQueries = useQueries({
    queries: visibleFeatures.map(({ featureId }) => {
      const params = { id: featureId, environmentId: currentEnvironment.id };
      return {
        queryKey: [FEATURE_QUERY_KEY, params],
        queryFn: () => featureFetcher(params)
      };
    })
  });
  const flags: Record<string, Feature | undefined> = {};
  visibleFeatures.forEach(({ featureId }, index) => {
    flags[featureId] = flagQueries[index]?.data?.feature;
  });

  const mutation = useMutation({
    mutationFn: (feature: HoldoutGroupFeature) =>
      holdoutGroupFeaturesRemover({
        id: holdoutGroup.id,
        environmentId: holdoutGroup.environmentId,
        featureIds: [feature.featureId]
      }),
    onSuccess: () => {
      setRemoving(undefined);
      notify({ message: t('done.flag-removed') });
    },
    onError: error => holdoutErrorNotify(error)
  });

  const isServing = isHoldoutGroupServing(holdoutGroup);
  const freeze = getHoldoutGroupTargetFlagFreeze(holdoutGroup);
  const isMeasured = !!holdoutGroup.goalIds?.length;
  const removingName = removing
    ? flags[removing.featureId]?.name || removing.featureId
    : '';

  return (
    <Card>
      <div className="flex items-center justify-between gap-x-4">
        <p className="typo-head-bold-small text-gray-800">
          {t('flags.title', { count: features.length })}
        </p>
        <ActionButton
          availability={addAvailability}
          size="sm"
          onClick={onOpenAdd}
        >
          {t('flags.add')}
        </ActionButton>
      </div>
      {freeze === 'SCHEDULED' && (
        <p className="typo-para-small text-gray-600">
          {t('flags.freeze-scheduled', {
            time: formatHoldoutGroupDateTime(holdoutGroup.startAnalysisAt)
          })}
        </p>
      )}
      {freeze === 'ON_ANALYSIS' && (
        <p className="typo-para-small text-gray-600">
          {t('flags.freeze-on-analysis')}
        </p>
      )}
      {freeze === 'FROZEN' && (
        <p className="typo-para-small text-gray-600">{t('flags.frozen')}</p>
      )}
      {(isHoldoutGroupStopped(holdoutGroup) || holdoutGroup.archived) && (
        <p className="typo-para-small text-gray-600">{t('flags.stopped')}</p>
      )}
      {features.length ? (
        <div className="w-full overflow-x-auto">
          <table className="w-full text-left">
            <thead>
              <tr className="typo-para-small text-gray-600 bg-gray-100">
                <th className="px-4 py-3 font-normal rounded-l-lg">
                  {t('common:flag')}
                </th>
                <th className="px-4 py-3 font-normal">
                  {t('flags.holdout-variation')}
                </th>
                <th className="px-4 py-3 font-normal">{t('flags.added-at')}</th>
                <th className="px-4 py-3 font-normal rounded-r-lg" />
              </tr>
            </thead>
            <tbody>
              {visibleFeatures.map(feature => {
                const flag = flags[feature.featureId];
                const variation = flag?.variations.find(
                  item => item.id === feature.holdoutVariationId
                );
                return (
                  <tr
                    key={feature.id}
                    className="border-b border-gray-200 last:border-b-0 align-top"
                  >
                    <td className="px-4 py-3">
                      <Link
                        to={`/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${feature.featureId}${PAGE_PATH_FEATURE_TARGETING}`}
                        className="typo-para-medium text-primary-500 underline break-all"
                      >
                        {flag?.name || feature.featureId}
                      </Link>
                      <p className="typo-para-small text-gray-500 break-all">
                        {feature.featureId}
                      </p>
                    </td>
                    <td className="px-4 py-3">
                      <p className="typo-para-medium text-gray-700 break-all">
                        {variation
                          ? variation.name || variation.value
                          : feature.holdoutVariationId}
                      </p>
                      {variation && (
                        <p className="typo-para-small text-gray-500 break-all">
                          {feature.holdoutVariationId}
                        </p>
                      )}
                    </td>
                    <td className="px-4 py-3 typo-para-medium text-gray-700 whitespace-nowrap">
                      <DateTooltip
                        trigger={
                          <span>
                            {formatHoldoutGroupDateTime(feature.addedAt)}
                          </span>
                        }
                        date={feature.addedAt}
                      />
                    </td>
                    <td className="px-4 py-3 text-right">
                      <ActionButton
                        availability={removeAvailability}
                        size="sm"
                        variant="text"
                        onClick={() => setRemoving(feature)}
                      >
                        {t('flags.remove')}
                      </ActionButton>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="typo-para-medium text-gray-600">{t('flags.empty')}</p>
      )}
      <Pagination
        page={currentPage}
        pageSize={HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE}
        totalCount={features.length}
        onChange={setPage}
      />

      {isOpenAdd && (
        <AddFlagsModal
          isOpen={isOpenAdd}
          holdoutGroup={holdoutGroup}
          onClose={onCloseAdd}
        />
      )}
      {removing && (
        <ConfirmModal
          isOpen
          title={t('flags.remove-title')}
          submitText={t('flags.remove')}
          loading={mutation.isPending}
          onClose={() => setRemoving(undefined)}
          onSubmit={() => mutation.mutate(removing)}
          description={
            <div className="flex flex-col gap-y-3">
              <p className="break-words">
                {t('flags.remove-desc', {
                  flag: removingName,
                  group: holdoutGroup.name
                })}
              </p>
              <p>
                {t(isServing ? 'flags.remove-serving' : 'flags.remove-waiting')}
              </p>
              {isServing && (
                <p>
                  {t(
                    isMeasured
                      ? 'flags.remove-measured'
                      : 'flags.remove-not-measured'
                  )}
                </p>
              )}
            </div>
          }
        />
      )}
    </Card>
  );
};

export default TargetFlagsCard;
