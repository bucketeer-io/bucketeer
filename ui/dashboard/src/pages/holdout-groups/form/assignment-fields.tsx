import { useMemo, useState } from 'react';
import { useFormContext } from 'react-hook-form';
import { getCurrentEnvironment, useAuth } from 'auth';
import {
  HOLDOUT_GROUP_PERCENTAGE_MAX,
  HOLDOUT_GROUP_SEGMENT_MAX_USERS
} from 'constants/holdout-group';
import { useTranslation } from 'i18n';
import { HoldoutGroupAssignmentType } from '@types';
import Form from 'components/form';
import InfoMessage from 'components/info-message';
import Input from 'components/input';
import { RadioGroup, RadioGroupItem } from 'components/radio';
import DropdownMenuWithSearch from 'elements/dropdown-with-search';
import { HoldoutGroupFormValues } from '../form-schema';
import { useSegmentPicker } from './use-segment-picker';

const ASSIGNMENT_TYPES: HoldoutGroupAssignmentType[] = ['HASH', 'SEGMENT'];

// The fields that decide who is held out. They exist only in the create form:
// no update changes the assignment of a group.
const AssignmentFields = () => {
  const { t } = useTranslation(['holdout']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { control, watch, setValue, trigger, clearErrors } =
    useFormContext<HoldoutGroupFormValues>();
  const assignmentType = watch('assignmentType');
  const segmentId = watch('segmentId');

  const {
    segments,
    isInitialLoading,
    isSearching,
    hasMore,
    isLoadingMore,
    loadMore,
    onSearchChange
  } = useSegmentPicker({
    environmentId: currentEnvironment.id,
    enabled: assignmentType === 'SEGMENT'
  });

  // The size is part of the choice: the API rejects a segment over the limit.
  const segmentOptions = useMemo(
    () =>
      segments.map(segment => {
        const count = Number(segment.includedUserCount || 0);
        return {
          label: t('form.segment-option', {
            name: segment.name,
            count,
            users: count.toLocaleString()
          }),
          value: segment.id
        };
      }),
    [segments, t]
  );

  // The option that was chosen. The options follow the search, so they can
  // leave it out, and the picker still has to name it.
  const [chosenOption, setChosenOption] = useState<{
    label: string;
    value: string;
  }>();
  const chosenLabel =
    chosenOption?.value === segmentId ? chosenOption.label : '';

  const maxUsers = HOLDOUT_GROUP_SEGMENT_MAX_USERS.toLocaleString();

  return (
    <>
      <Form.Field
        control={control}
        name="assignmentType"
        render={({ field }) => (
          <Form.Item>
            <Form.Label required>{t('form.assignment-type')}</Form.Label>
            <Form.Control>
              <RadioGroup
                value={field.value}
                onValueChange={value => {
                  setValue(
                    'assignmentType',
                    value as HoldoutGroupAssignmentType,
                    { shouldDirty: true }
                  );
                  // The field of the other type is not asked for any more,
                  // and the one just shown has not been filled in yet.
                  clearErrors(['percentage', 'segmentId']);
                }}
                className="flex flex-col gap-y-3 mt-1"
              >
                {ASSIGNMENT_TYPES.map(type => (
                  <div key={type} className="flex items-start gap-x-2">
                    <RadioGroupItem
                      value={type}
                      id={`holdout-assignment-${type}`}
                      className="mt-0.5"
                    />
                    <label
                      htmlFor={`holdout-assignment-${type}`}
                      className="flex flex-col gap-y-1 cursor-pointer"
                    >
                      <span className="typo-para-medium text-gray-700">
                        {t(
                          type === 'HASH'
                            ? 'assignment.hash'
                            : 'assignment.segment'
                        )}
                      </span>
                      <span className="typo-para-small text-gray-600">
                        {t(
                          type === 'HASH'
                            ? 'assignment.hash-desc'
                            : 'assignment.segment-desc'
                        )}
                      </span>
                    </label>
                  </div>
                ))}
              </RadioGroup>
            </Form.Control>
          </Form.Item>
        )}
      />
      {assignmentType === 'HASH' ? (
        <Form.Field
          control={control}
          name="percentage"
          render={({ field }) => (
            <Form.Item>
              <Form.Label required>{t('form.percentage')}</Form.Label>
              <Form.Control>
                <Input
                  {...field}
                  type="number"
                  min={0}
                  max={HOLDOUT_GROUP_PERCENTAGE_MAX}
                  step="any"
                  name="holdout-percentage"
                  className="max-w-[200px]"
                  onWheel={e => e.currentTarget.blur()}
                />
              </Form.Control>
              <Form.Message />
              <p className="typo-para-small text-gray-600 mt-2">
                {t('form.percentage-hint', {
                  max: HOLDOUT_GROUP_PERCENTAGE_MAX
                })}
              </p>
              <p className="typo-para-small text-gray-600 mt-2">
                {t('form.hash-ring-hint')}
              </p>
            </Form.Item>
          )}
        />
      ) : (
        <>
          <InfoMessage
            typeOfIcon="warning"
            isToggleable={false}
            title={t('form.segment-warning-title')}
            description={
              <span className="flex flex-col gap-y-1">
                <span>{t('form.segment-warning-lock')}</span>
                <span>{t('form.segment-warning-observational')}</span>
                <span>
                  {t('form.segment-warning-limit', { max: maxUsers })}
                </span>
              </span>
            }
          />
          <Form.Field
            control={control}
            name="segmentId"
            render={({ field }) => (
              <Form.Item>
                <Form.Label required>{t('form.segment')}</Form.Label>
                <Form.Control>
                  <DropdownMenuWithSearch
                    isLoading={isInitialLoading}
                    isSearching={isSearching}
                    isHasMore={hasMore || isLoadingMore}
                    isLoadingMore={isLoadingMore}
                    onHasMoreOptions={loadMore}
                    onSearchChange={onSearchChange}
                    placeholder={t('form.select-segment')}
                    label={field.value ? chosenLabel : ''}
                    options={segmentOptions}
                    selectedOptions={field.value ? [field.value] : []}
                    onSelectOption={value => {
                      field.onChange(String(value));
                      setChosenOption(
                        segmentOptions.find(item => item.value === value)
                      );
                      trigger('segmentId');
                    }}
                  />
                </Form.Control>
                <Form.Message />
              </Form.Item>
            )}
          />
        </>
      )}
    </>
  );
};

export default AssignmentFields;
