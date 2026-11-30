import { HOLDOUT_GROUP_STATUSES } from 'constants/holdout-group';
import { FilterTypes } from 'hooks/use-options';
import { i18n } from 'i18n';
import { HoldoutGroupStatus } from '@types';
import { FilterModalConfig } from 'elements/filter-modal/types';
import { HOLDOUT_GROUP_STATUS_LABEL_KEYS } from 'elements/holdout-group-status';
import { HoldoutGroupFilters } from '../types';

const statusOptions = () =>
  HOLDOUT_GROUP_STATUSES.map(status => ({
    value: status,
    label: i18n.t(HOLDOUT_GROUP_STATUS_LABEL_KEYS[status])
  }));

export const holdoutGroupFilterConfig: FilterModalConfig<HoldoutGroupFilters> =
  {
    mode: 'single',
    fields: [
      {
        type: FilterTypes.STATUSES,
        labelKey: 'status',
        valueKind: 'multiselect',
        emptyValue: [],
        useData: () => {
          const options = statusOptions();
          return {
            options,
            getLabel: value =>
              (Array.isArray(value) &&
                value
                  .map(v => options.find(item => item.value === v)?.label)
                  .join(', ')) ||
              ''
          };
        },
        toFilter: filterValue => ({
          statuses: filterValue as HoldoutGroupStatus[]
        }),
        fromFilter: filters => filters.statuses
      }
    ]
  };
