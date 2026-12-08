import { useCallback, useMemo } from 'react';
import { useFormContext } from 'react-hook-form';
import { Trans } from 'react-i18next';
import { Link } from 'react-router';
import { useQueryGoals } from '@queries/goals';
import { getCurrentEnvironment, useAuth } from 'auth';
import { PAGE_PATH_GOALS } from 'constants/routing';
import { useTranslation } from 'i18n';
import { IconClose } from '@icons';
import Form from 'components/form';
import Icon from 'components/icon';
import DropdownMenuWithSearch from 'elements/dropdown-with-search';
import { HoldoutGroupFormValues } from '../form-schema';

const GoalsField = ({
  lockedGoalIds = [],
  disabled,
  required
}: {
  // The goals that cannot be removed.
  lockedGoalIds?: string[];
  disabled?: boolean;
  // Whether the form needs at least one goal.
  required?: boolean;
}) => {
  const { t } = useTranslation(['holdout']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { control } = useFormContext<HoldoutGroupFormValues>();

  const { data: goalCollection, isLoading } = useQueryGoals({
    params: {
      cursor: String(0),
      environmentId: currentEnvironment.id
    }
  });

  // The API accepts every goal that is neither archived nor deleted.
  const goalOptions = useMemo(
    () =>
      goalCollection?.goals
        ?.filter(goal => !goal.archived && !goal.deleted)
        .map(goal => ({ label: goal.name, value: goal.id })) || [],
    [goalCollection]
  );

  const getGoalName = useCallback(
    (id: string) =>
      goalCollection?.goals?.find(goal => goal.id === id)?.name || id,
    [goalCollection]
  );

  return (
    <Form.Field
      control={control}
      name="goalIds"
      render={({ field }) => (
        <Form.Item>
          <Form.Label required={required}>{t('form.goals')}</Form.Label>
          <Form.Control>
            <DropdownMenuWithSearch
              isMultiselect
              disabled={disabled}
              isLoading={isLoading}
              placeholder={t('form.select-goals')}
              label={
                field.value?.length
                  ? t('form.goals-selected', { count: field.value.length })
                  : ''
              }
              options={goalOptions.map(option => ({
                ...option,
                disabled: lockedGoalIds.includes(option.value)
              }))}
              selectedOptions={field.value}
              onSelectOption={value => {
                const id = String(value);
                if (lockedGoalIds.includes(id)) return;
                field.onChange(
                  field.value.includes(id)
                    ? field.value.filter(item => item !== id)
                    : [...field.value, id]
                );
              }}
            />
          </Form.Control>
          {!!field.value?.length && (
            <div className="flex flex-col w-full mt-2 rounded-lg border border-gray-200 overflow-hidden">
              {field.value.map(id => (
                <div
                  key={id}
                  className="flex items-center justify-between gap-x-2 px-4 py-3 border-b border-gray-200 last:border-b-0"
                >
                  <p className="typo-para-medium text-gray-700 truncate">
                    {getGoalName(id)}
                  </p>
                  {!disabled && !lockedGoalIds.includes(id) && (
                    <button
                      type="button"
                      onClick={() =>
                        field.onChange(field.value.filter(item => item !== id))
                      }
                      aria-label={t('form.remove-goal')}
                      className="flex-center rounded p-1 hover:bg-gray-100"
                    >
                      <Icon icon={IconClose} size="xxs" color="gray-500" />
                    </button>
                  )}
                </div>
              ))}
            </div>
          )}
          {!disabled && !!goalCollection && !goalOptions.length && (
            <p className="typo-para-small text-gray-600 mt-2">
              <Trans
                i18nKey="holdout:form.no-goals"
                components={{
                  goalsLink: (
                    <Link
                      to={`/${currentEnvironment.urlCode}${PAGE_PATH_GOALS}`}
                      className="text-primary-500 underline"
                    />
                  )
                }}
              />
            </p>
          )}
          <Form.Message />
        </Form.Item>
      )}
    />
  );
};

export default GoalsField;
