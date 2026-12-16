import { useMemo, useState } from 'react';
import { Link } from 'react-router';
import { featureFetcher } from '@api/features';
import { FEATURE_QUERY_KEY } from '@queries/feature-details';
import { useQueries } from '@tanstack/react-query';
import { getCurrentEnvironment, useAuth } from 'auth';
import { HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE } from 'constants/holdout-group';
import {
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES
} from 'constants/routing';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import {
  isHoldoutGroupFeatureAddedLate,
  sortHoldoutGroupFeatures
} from 'utils/holdout-group';
import { formatHoldoutGroupDateTime } from 'pages/holdout-groups/format';
import Pagination from 'components/pagination';
import Card from 'elements/card';
import DateTooltip from 'elements/date-tooltip';

// The target flags of the group with the time each was added. A flag counts
// toward the results from that time, so a flag added after the start of the
// group is marked.
const TargetFlags = ({ holdoutGroup }: { holdoutGroup: HoldoutGroup }) => {
  const { t } = useTranslation(['holdout', 'common']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const [page, setPage] = useState(1);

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

  // The group carries only the IDs of its flags. The names come from the
  // flags, read for the rows that are shown.
  const flagQueries = useQueries({
    queries: visibleFeatures.map(({ featureId }) => {
      const params = { id: featureId, environmentId: currentEnvironment.id };
      return {
        queryKey: [FEATURE_QUERY_KEY, params],
        queryFn: () => featureFetcher(params)
      };
    })
  });

  return (
    <Card>
      <div className="flex flex-col gap-y-2">
        <p className="typo-head-bold-small text-gray-800">
          {t('results.flags.title', { count: features.length })}
        </p>
        <p className="typo-para-small text-gray-600">
          {t('results.flags.desc')}
        </p>
      </div>
      {features.length ? (
        <div className="w-full overflow-x-auto">
          <table className="w-full text-left">
            <thead>
              <tr className="typo-para-small text-gray-600 bg-gray-100">
                <th className="px-4 py-3 font-normal rounded-l-lg">
                  {t('common:flag')}
                </th>
                <th className="px-4 py-3 font-normal rounded-r-lg">
                  {t('flags.added-at')}
                </th>
              </tr>
            </thead>
            <tbody>
              {visibleFeatures.map((feature, index) => (
                <tr
                  key={feature.id}
                  className="border-b border-gray-200 last:border-b-0 align-top"
                >
                  <td className="px-4 py-3">
                    <Link
                      to={`/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${feature.featureId}${PAGE_PATH_FEATURE_TARGETING}`}
                      className="typo-para-medium text-primary-500 underline break-all"
                    >
                      {flagQueries[index]?.data?.feature?.name ||
                        feature.featureId}
                    </Link>
                    <p className="typo-para-small text-gray-500 break-all">
                      {feature.featureId}
                    </p>
                  </td>
                  <td className="px-4 py-3 typo-para-medium text-gray-700 whitespace-nowrap">
                    <div className="flex items-center gap-x-3">
                      <DateTooltip
                        trigger={
                          <span>
                            {formatHoldoutGroupDateTime(feature.addedAt)}
                          </span>
                        }
                        date={feature.addedAt}
                      />
                      {isHoldoutGroupFeatureAddedLate(
                        feature,
                        holdoutGroup
                      ) && (
                        <span className="px-2 py-0.5 rounded bg-accent-yellow-50 typo-para-small text-accent-yellow-500">
                          {t('results.flags.added-late')}
                        </span>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : (
        <p className="typo-para-medium text-gray-600">
          {t('results.flags.empty')}
        </p>
      )}
      <Pagination
        page={currentPage}
        pageSize={HOLDOUT_GROUP_TARGET_FLAGS_PAGE_SIZE}
        totalCount={features.length}
        onChange={setPage}
      />
    </Card>
  );
};

export default TargetFlags;
