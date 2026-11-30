import { useEffect, useMemo, useRef } from 'react';
import { useQueryExperimentDetails } from '@queries/experiment-details';
import { useQueryExperimentResultDetails } from '@queries/experiment-result';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import { getEvaluationUserCount } from 'utils/experiment-result';
import {
  getHoldoutGroupResultView,
  getHoldoutGroupResultWindow,
  HoldoutGroupResult,
  HoldoutVariationLabel,
  isHoldoutGroupActionAllowedByStatus,
  isNotFoundError,
  withHoldoutVariationLabels
} from 'utils/holdout-group';
import ExperimentResults from 'pages/experiment-details/collection-loader/results';
import { formatHoldoutGroupDateTime } from 'pages/holdout-groups/format';
import InfoMessage from 'components/info-message';
import Card from 'elements/card';
import EmptyState from 'elements/empty-state';
import { ErrorState } from 'elements/empty-state/error';
import PageLayout from 'elements/page-layout';
import DetailRow from '../elements/detail-row';
import ObservationalBadge from './observational-badge';

// How often a request of the result is tried again when it fails for another
// reason than a result that is not stored yet.
const RESULT_RETRIES = 3;

const VARIATION_LABEL_KEYS: Record<HoldoutVariationLabel, string> = {
  IN_HOLDOUT: 'results.variation.in-holdout',
  MATCHED_RANGE: 'results.variation.matched-range',
  ALL_OTHER_USERS: 'results.variation.all-other-users'
};

// One result of a holdout group: the window it covers and the result of its
// internal experiment, or what is known when the result has no data.
const ResultPanel = ({
  holdoutGroup,
  result
}: {
  holdoutGroup: HoldoutGroup;
  result: HoldoutGroupResult;
}) => {
  const { t } = useTranslation(['holdout']);
  const { period, experimentId } = result;
  const { environmentId, assignmentType } = holdoutGroup;
  const isWholePeriod = period === 'WHOLE_PERIOD';

  // The window of the result is read from the experiment, and the group can
  // have changed it while the panel was not shown: a cached experiment is
  // read again when the panel is shown.
  const experimentQuery = useQueryExperimentDetails({
    params: { id: experimentId, environmentId },
    refetchOnMount: 'always'
  });
  const resultQuery = useQueryExperimentResultDetails({
    params: { experimentId, environmentId },
    retry: (failureCount, error) =>
      !isNotFoundError(error) && failureCount < RESULT_RETRIES
  });

  // Every change of the group is written to its internal experiments, so the
  // experiment is read again when the group changes while the panel is shown.
  const { refetch: refetchExperiment } = experimentQuery;
  const groupUpdatedAt = useRef(holdoutGroup.updatedAt);
  useEffect(() => {
    if (groupUpdatedAt.current === holdoutGroup.updatedAt) return;
    groupUpdatedAt.current = holdoutGroup.updatedAt;
    refetchExperiment();
  }, [holdoutGroup.updatedAt, refetchExperiment]);

  // The variations of the internal experiment carry their IDs as names. The
  // result components show the names, so they are given the names the group
  // has for its two sets of users.
  const experiment = useMemo(
    () =>
      experimentQuery.data?.experiment &&
      withHoldoutVariationLabels(
        experimentQuery.data.experiment,
        assignmentType,
        label => t(VARIATION_LABEL_KEYS[label])
      ),
    [experimentQuery.data, assignmentType, t]
  );
  const experimentResult = resultQuery.data?.experimentResult;

  const view = getHoldoutGroupResultView({
    experiment: {
      isLoading: experimentQuery.isLoading,
      isError:
        experimentQuery.isError || (!experimentQuery.isLoading && !experiment)
    },
    result: { isLoading: resultQuery.isLoading, isError: resultQuery.isError },
    isResultNotFound: isNotFoundError(resultQuery.error),
    experimentResult
  });

  const resultWindow =
    experiment && getHoldoutGroupResultWindow(period, holdoutGroup, experiment);

  const hasNoTargetFlags = !holdoutGroup.features?.length;
  // The target flags are frozen from the analysis period on.
  const canAddTargetFlags = isHoldoutGroupActionAllowedByStatus(
    'ADD_FEATURES',
    holdoutGroup
  );

  return (
    <div className="flex flex-col min-w-0 gap-y-4">
      <Card className="gap-y-3">
        <div className="flex items-center gap-x-3">
          <p className="typo-head-bold-small text-gray-800">
            {t(
              isWholePeriod ? 'results.period.whole' : 'results.period.analysis'
            )}
          </p>
          {assignmentType === 'SEGMENT' && <ObservationalBadge />}
        </div>
        <p className="typo-para-small text-gray-600">
          {t(
            isWholePeriod
              ? 'results.period.whole-desc'
              : 'results.period.analysis-desc'
          )}
        </p>
        {resultWindow && (
          <DetailRow label={t('results.window.covers')}>
            {t(
              resultWindow.isOpen
                ? 'results.window.range-open'
                : 'results.window.range',
              {
                from: formatHoldoutGroupDateTime(resultWindow.startAt),
                to: formatHoldoutGroupDateTime(resultWindow.stopAt)
              }
            )}
          </DetailRow>
        )}
        {resultWindow?.startedLate && (
          <p className="typo-para-small text-accent-yellow-500">
            {t(
              isWholePeriod
                ? 'results.window.late-whole'
                : 'results.window.late-analysis',
              {
                periodStart: formatHoldoutGroupDateTime(
                  resultWindow.periodStartAt
                )
              }
            )}
          </p>
        )}
        {experimentResult && view !== 'ERROR' && (
          <>
            <DetailRow label={t('results.window.users')}>
              {getEvaluationUserCount(experimentResult).toLocaleString()}
            </DetailRow>
            <DetailRow label={t('results.window.calculated-at')}>
              {formatHoldoutGroupDateTime(experimentResult.updatedAt)}
            </DetailRow>
          </>
        )}
      </Card>

      {view === 'LOADING' && <PageLayout.LoadingState />}
      {view === 'ERROR' && (
        <Card>
          <ErrorState
            size="sm"
            description={t('results.load-error')}
            onRetry={() => {
              experimentQuery.refetch();
              resultQuery.refetch();
            }}
          />
        </Card>
      )}
      {(view === 'NOT_CALCULATED' || view === 'NO_USERS') && (
        <Card>
          <EmptyState.Root variant="no-data" size="sm" className="py-6">
            <EmptyState.Illustration />
            <EmptyState.Body>
              <EmptyState.Title>{t('results.no-data.title')}</EmptyState.Title>
              <EmptyState.Description>
                {t(
                  view === 'NOT_CALCULATED'
                    ? 'results.no-data.not-calculated'
                    : 'results.no-data.no-users'
                )}
              </EmptyState.Description>
              {hasNoTargetFlags && (
                <EmptyState.Description>
                  {t('results.no-data.no-target-flags')}
                </EmptyState.Description>
              )}
              {hasNoTargetFlags && canAddTargetFlags && (
                <EmptyState.Description>
                  {t('results.no-data.add-target-flags')}
                </EmptyState.Description>
              )}
            </EmptyState.Body>
          </EmptyState.Root>
        </Card>
      )}
      {view === 'NO_GOAL_EVENTS' && (
        <InfoMessage
          title={t('results.no-data.no-goal-events-title')}
          description={t('results.no-data.no-goal-events')}
          isToggleable={false}
        />
      )}
      {(view === 'NO_GOAL_EVENTS' || view === 'HAS_GOAL_EVENTS') &&
        experiment && (
          // The tables of a result have a minimum width. A panel that is
          // narrower scrolls them on its own.
          <div className="overflow-x-auto overflow-y-hidden p-1 -m-1">
            <ExperimentResults
              isLoading={false}
              isErrorState={false}
              experiment={experiment}
              experimentResult={experimentResult}
            />
          </div>
        )}
    </div>
  );
};

export default ResultPanel;
