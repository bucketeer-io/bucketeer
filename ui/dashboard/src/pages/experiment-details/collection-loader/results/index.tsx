import { useCallback, useEffect, useMemo, useState } from 'react';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useTranslation } from 'i18n';
import cloneDeep from 'lodash/cloneDeep';
import { Experiment, ExperimentResult, Feature } from '@types';
import { hasEnrollment } from 'utils/experiment-enrollment';
import { getInitialGoalResultState } from 'utils/experiment-result';
import SrmBanner from 'pages/experiment-details/elements/srm-banner';
import PageLayout from 'elements/page-layout';
import GoalResultItem from './goal-results';
import { EmptyCollection } from './results-empty';

export type GoalResultTab = 'EVALUATION' | 'CONVERSION';
export type ChartDataType =
  | 'evaluation-user'
  | 'goal-total'
  | 'goal-user'
  | 'conversion-rate'
  | 'value-total'
  | 'value-user';

export interface GoalResultState {
  tab: GoalResultTab;
  chartType: ChartDataType;
  goalId: string;
}

const Results = ({
  isLoading,
  isErrorState,
  feature,
  experiment,
  experimentResult,
  isFinished,
  hasEnded,
  awaitingResult,
  endedWithoutResult
}: {
  isLoading: boolean;
  isErrorState: boolean;
  awaitingResult?: boolean;
  endedWithoutResult?: boolean;
  hasEnded?: boolean;
  isFinished?: boolean;
  feature?: Feature;
  experiment: Experiment;
  experimentResult?: ExperimentResult;
}) => {
  const { t } = useTranslation(['form', 'table']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const enrollment = experiment.enrollment;
  const ruleTitle = useMemo(() => {
    if (!hasEnrollment(enrollment)) return '';
    if (!enrollment.ruleId) return t('targeting.default-rule');
    const index =
      feature?.rules.findIndex(rule => rule.id === enrollment.ruleId) ?? -1;
    if (index < 0) return t('experiments.targeting-rule');
    return t('table:feature-flags.rule-index', { index: index + 1 });
  }, [enrollment, feature, t]);

  // The primary goal drives the experiment verdict (banner + rollout CTA). It
  // is the first goal attached to the experiment, which the calculator emits
  // as the first goalResult (it iterates experiment.goalIds in order).
  const primaryGoalId = experimentResult?.goalResults?.[0]?.goalId;

  const { kind } = experiment;
  const [goalResultState, setGoalResultState] = useState<GoalResultState[]>([]);
  const [goalsNarrow, setGoalsNarrow] = useState<string[]>([]);

  const handleChangeResultState = ({
    index,
    tab,
    chartType
  }: {
    index: number;
    tab?: GoalResultTab;
    chartType?: ChartDataType;
  }) => {
    const cloneGoalResultState = cloneDeep(goalResultState);
    cloneGoalResultState[index] = {
      ...cloneGoalResultState[index],
      ...(tab ? { tab } : {}),
      ...(chartType ? { chartType } : {})
    };
    setGoalResultState(cloneGoalResultState);
  };

  const handleNarrowGoalResult = useCallback(
    (goalId: string) => {
      const isExisted = goalsNarrow.includes(goalId);
      setGoalsNarrow(
        isExisted
          ? goalsNarrow.filter(item => item !== goalId)
          : [...goalsNarrow, goalId]
      );
    },
    [goalsNarrow]
  );

  useEffect(() => {
    if (experimentResult?.goalResults?.length) {
      const _goalResultState = experimentResult?.goalResults.map(item =>
        getInitialGoalResultState({ kind }, item)
      );
      setGoalResultState(_goalResultState);
    }
  }, [experimentResult, kind]);

  return isLoading ? (
    <PageLayout.LoadingState />
  ) : isErrorState ? (
    <EmptyCollection
      awaitingResult={awaitingResult}
      endedWithoutResult={endedWithoutResult}
    />
  ) : (
    <div className="flex flex-col w-full gap-y-6">
      {hasEnrollment(enrollment) && (
        <p className="typo-para-medium text-gray-700">
          {t('experiments.results-enrolled', {
            rule: ruleTitle,
            flag: feature?.name || experiment.featureId
          })}
        </p>
      )}
      <SrmBanner
        experiment={experiment}
        srmResult={experimentResult?.srmResult}
      />
      {experimentResult?.goalResults?.map((item, index) => (
        <GoalResultItem
          key={index}
          isNarrow={goalsNarrow.includes(item.goalId)}
          isPrimary={item.goalId === primaryGoalId}
          isFinished={isFinished}
          hasEnded={hasEnded}
          experiment={experiment}
          feature={feature}
          environmentId={currentEnvironment.id}
          isRequireComment={currentEnvironment.requireComment}
          goalResult={item}
          goalResultState={goalResultState[index]}
          onChangeResultState={(tab, chartType) =>
            handleChangeResultState({ index, tab, chartType })
          }
          handleNarrowGoalResult={handleNarrowGoalResult}
        />
      ))}
    </div>
  );
};

export default Results;
