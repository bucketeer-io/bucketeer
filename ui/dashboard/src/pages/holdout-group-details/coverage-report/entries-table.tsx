import { Trans } from 'react-i18next';
import { Link } from 'react-router';
import { getCurrentEnvironment, useAuth } from 'auth';
import {
  PAGE_PATH_FEATURE_TARGETING,
  PAGE_PATH_FEATURES,
  PAGE_PATH_HOLDOUTS
} from 'constants/routing';
import { useTranslation } from 'i18n';
import { HoldoutGroup, HoldoutGroupCoverageEntry } from '@types';
import { getHoldoutCoverageEntryActions } from 'utils/holdout-group';
import {
  formatHoldoutGroupDateTime,
  hasHoldoutGroupTimestamp
} from 'pages/holdout-groups/format';
import DateTooltip from 'elements/date-tooltip';
import FeatureFlagStatus from 'elements/feature-flag-status';
import ActionButton from '../elements/action-button';

// The entries of one page of the coverage report. An entry shows what the
// API tells about its flag and offers what the API accepts for it.
const EntriesTable = ({
  holdoutGroup,
  isOrganizationAdmin,
  entries,
  onAdd,
  onDismiss,
  onRestore
}: {
  holdoutGroup: HoldoutGroup;
  isOrganizationAdmin: boolean;
  entries: HoldoutGroupCoverageEntry[];
  onAdd: (entry: HoldoutGroupCoverageEntry) => void;
  // Also called to replace the note of an entry that is dismissed already.
  onDismiss: (entry: HoldoutGroupCoverageEntry) => void;
  onRestore: (entry: HoldoutGroupCoverageEntry) => void;
}) => {
  const { t } = useTranslation(['holdout', 'common']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);

  return (
    <div className="w-full overflow-x-auto">
      <table className="w-full text-left">
        <thead>
          <tr className="typo-para-small text-gray-600 bg-gray-100">
            <th className="px-4 py-3 font-normal rounded-l-lg">
              {t('common:flag')}
            </th>
            <th className="px-4 py-3 font-normal">
              {t('coverage.created-at')}
            </th>
            <th className="px-4 py-3 font-normal">{t('coverage.details')}</th>
            <th className="px-4 py-3 font-normal rounded-r-lg" />
          </tr>
        </thead>
        <tbody>
          {entries.map(entry => {
            const actions = getHoldoutCoverageEntryActions(
              entry,
              holdoutGroup,
              isOrganizationAdmin
            );
            const { dismissal } = entry;
            return (
              <tr
                key={entry.featureId}
                className="border-b border-gray-200 last:border-b-0 align-top"
              >
                <td className="px-4 py-3 min-w-[220px]">
                  <Link
                    to={`/${currentEnvironment.urlCode}${PAGE_PATH_FEATURES}/${entry.featureId}${PAGE_PATH_FEATURE_TARGETING}`}
                    className="typo-para-medium text-primary-500 underline break-all"
                  >
                    {entry.featureName || entry.featureId}
                  </Link>
                  <p className="typo-para-small text-gray-500 break-all">
                    {entry.featureId}
                  </p>
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1 mt-1.5">
                    <FeatureFlagStatus
                      enabled={entry.featureEnabled}
                      status={t(
                        entry.featureEnabled
                          ? 'coverage.enabled-now'
                          : 'coverage.disabled-now'
                      )}
                    />
                    {dismissal && (
                      <div className="flex-center w-fit py-0.5 px-2 rounded-lg typo-para-small bg-gray-200 text-gray-700 whitespace-nowrap">
                        {t('coverage.dismissed')}
                      </div>
                    )}
                  </div>
                </td>
                <td className="px-4 py-3 typo-para-medium text-gray-700 whitespace-nowrap">
                  <DateTooltip
                    trigger={
                      <span>
                        {formatHoldoutGroupDateTime(entry.featureCreatedAt)}
                      </span>
                    }
                    date={entry.featureCreatedAt}
                  />
                </td>
                <td className="px-4 py-3 min-w-[260px]">
                  <div className="flex flex-col gap-y-2 typo-para-small text-gray-700">
                    {dismissal && (
                      <div className="flex flex-col gap-y-1">
                        <p className="typo-para-medium text-gray-700 whitespace-pre-wrap break-words">
                          {dismissal.note}
                        </p>
                        <p className="text-gray-500 break-all">
                          {t('coverage.dismissed-by', {
                            account: dismissal.dismissedBy,
                            time: formatHoldoutGroupDateTime(
                              dismissal.dismissedAt
                            )
                          })}
                        </p>
                      </div>
                    )}
                    {hasHoldoutGroupTimestamp(entry.removedAt) && (
                      <p>
                        {t('coverage.removed-at', {
                          time: formatHoldoutGroupDateTime(entry.removedAt)
                        })}
                      </p>
                    )}
                    {entry.otherHoldoutGroupId && (
                      <p className="break-words">
                        <Trans
                          i18nKey="holdout:coverage.other-group"
                          values={{
                            name:
                              entry.otherHoldoutGroupName ||
                              entry.otherHoldoutGroupId
                          }}
                          components={{
                            groupLink: (
                              <Link
                                to={`/${currentEnvironment.urlCode}${PAGE_PATH_HOLDOUTS}/${entry.otherHoldoutGroupId}`}
                                className="text-primary-500 underline"
                              />
                            )
                          }}
                        />
                      </p>
                    )}
                    {entry.featureMaintainer && (
                      <p className="text-gray-500 break-all">
                        {t('coverage.maintainer', {
                          account: entry.featureMaintainer
                        })}
                      </p>
                    )}
                  </div>
                </td>
                <td className="px-4 py-3">
                  <div className="flex flex-wrap items-center justify-end gap-x-1">
                    <ActionButton
                      availability={actions.add}
                      size="sm"
                      variant="text"
                      onClick={() => onAdd(entry)}
                    >
                      {t('coverage.add')}
                    </ActionButton>
                    <ActionButton
                      availability={actions.dismiss}
                      size="sm"
                      variant="text"
                      onClick={() => onDismiss(entry)}
                    >
                      {t('coverage.dismiss')}
                    </ActionButton>
                    <ActionButton
                      availability={actions.editNote}
                      size="sm"
                      variant="text"
                      onClick={() => onDismiss(entry)}
                    >
                      {t('coverage.edit-note')}
                    </ActionButton>
                    <ActionButton
                      availability={actions.restore}
                      size="sm"
                      variant="text"
                      onClick={() => onRestore(entry)}
                    >
                      {t('coverage.restore')}
                    </ActionButton>
                  </div>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
};

export default EntriesTable;
