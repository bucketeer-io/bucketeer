import { Link } from 'react-router';
import { useQueryGoals } from '@queries/goals';
import { getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_GOALS } from 'constants/routing';
import { useTranslation } from 'i18n';
import { HoldoutGroup } from '@types';
import Card from 'elements/card';

const GoalsCard = ({ holdoutGroup }: { holdoutGroup: HoldoutGroup }) => {
  const { t } = useTranslation(['holdout', 'common']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const goalIds = holdoutGroup.goalIds || [];

  const { data: goalCollection } = useQueryGoals({
    params: {
      cursor: String(0),
      environmentId: currentEnvironment.id
    },
    enabled: goalIds.length > 0
  });

  const getGoalName = (id: string) =>
    goalCollection?.goals?.find(goal => goal.id === id)?.name || id;

  return (
    <Card>
      <p className="typo-head-bold-small text-gray-800">
        {t('form.measurement')}
      </p>
      {goalIds.length ? (
        <>
          <p className="typo-para-small text-gray-600">
            {t('overview.measured')}
          </p>
          <ul className="flex flex-col rounded-lg border border-gray-200 overflow-hidden">
            {goalIds.map(id => (
              <li
                key={id}
                className="px-4 py-3 border-b border-gray-200 last:border-b-0"
              >
                <Link
                  to={`/${currentEnvironment.urlCode}${PAGE_PATH_GOALS}/${id}`}
                  className="typo-para-medium text-primary-500 underline break-all"
                >
                  {getGoalName(id)}
                </Link>
              </li>
            ))}
          </ul>
        </>
      ) : (
        <p className="typo-para-medium text-gray-700">
          {t('overview.not-measured')}
        </p>
      )}
    </Card>
  );
};

export default GoalsCard;
