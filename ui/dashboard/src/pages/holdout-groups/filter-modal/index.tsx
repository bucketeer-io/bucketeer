import FilterModal from 'elements/filter-modal';
import { HoldoutGroupFilters } from '../types';
import { holdoutGroupFilterConfig } from './config';

export type FilterProps = {
  onSubmit: (v: Partial<HoldoutGroupFilters>) => void;
  isOpen: boolean;
  onClose: () => void;
  onClearFilters: () => void;
  filters?: Partial<HoldoutGroupFilters>;
};

const FilterHoldoutGroupModal = (props: FilterProps) => (
  <FilterModal config={holdoutGroupFilterConfig} {...props} />
);

export default FilterHoldoutGroupModal;
