import { useEffect, useMemo } from 'react';
import { IconAddOutlined } from 'react-icons-material-design';
import { useLocation, useNavigate } from 'react-router';
import { usePartialState, useToggleOpen } from 'hooks';
import { useTranslation } from 'i18n';
import pickBy from 'lodash/pickBy';
import { CollectionStatusType } from '@types';
import { isEmptyObject, isNotEmpty } from 'utils/data-type';
import { useSearchParams } from 'utils/search-params';
import Button from 'components/button';
import Icon from 'components/icon';
import { Tabs, TabsContent, TabsList, TabsTrigger } from 'components/tabs';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';
import Filter from 'elements/filter';
import PageLayout from 'elements/page-layout';
import TableListContainer from 'elements/table-list-container';
import CollectionLoader from './collection-loader';
import FilterHoldoutGroupModal from './filter-modal';
import {
  HOLDOUT_GROUP_DEFAULT_FILTERS,
  toHoldoutGroupListQueryString,
  toHoldoutGroupSearchQuery,
  toHoldoutGroupStatuses
} from './list-params';
import ReadOnlyNotice from './read-only-notice';
import { HoldoutGroupFilters } from './types';

const PageContent = ({
  isOrganizationAdmin,
  onAdd
}: {
  isOrganizationAdmin: boolean;
  onAdd: () => void;
}) => {
  const { t } = useTranslation(['holdout', 'common', 'form']);

  const navigate = useNavigate();
  const { pathname } = useLocation();
  const { searchOptions } = useSearchParams();
  const searchFilters: Partial<HoldoutGroupFilters> = searchOptions;

  const defaultFilters = {
    ...HOLDOUT_GROUP_DEFAULT_FILTERS,
    ...searchFilters,
    searchQuery: toHoldoutGroupSearchQuery(searchOptions.searchQuery)
  } as HoldoutGroupFilters;

  const [filters, setFilters] =
    usePartialState<HoldoutGroupFilters>(defaultFilters);

  const [openFilterModal, onOpenFilterModal, onCloseFilterModal] =
    useToggleOpen(false);

  const statuses = useMemo(
    () => toHoldoutGroupStatuses(filters.statuses),
    [filters.statuses]
  );

  const onChangeFilters = (values: Partial<HoldoutGroupFilters>) => {
    values.page = values?.page || 1;
    const options = pickBy({ ...filters, ...values }, v => isNotEmpty(v));
    navigate(`${pathname}${toHoldoutGroupListQueryString(options)}`, {
      replace: true
    });
    setFilters({ ...values });
  };

  const onClearFilters = () => {
    onChangeFilters({ statuses: undefined });
    onCloseFilterModal();
  };

  useEffect(() => {
    if (isEmptyObject(searchOptions)) {
      setFilters({ ...HOLDOUT_GROUP_DEFAULT_FILTERS, statuses: undefined });
    }
  }, [searchOptions]);

  return (
    <PageLayout.Content>
      {!isOrganizationAdmin && <ReadOnlyNotice className="px-6 pb-6" />}
      <Filter
        isShowDocumentation={false}
        placeholder={t('form:name-desc-search-placeholder')}
        name="holdout-groups-list-search"
        onOpenFilter={onOpenFilterModal}
        filterCount={statuses.length ? 1 : undefined}
        action={
          <DisabledButtonTooltip
            type="admin"
            hidden={isOrganizationAdmin}
            trigger={
              <Button
                className="flex-1 lg:flex-none"
                disabled={!isOrganizationAdmin}
                onClick={onAdd}
              >
                <Icon icon={IconAddOutlined} size="sm" />
                {t('new-holdout-group')}
              </Button>
            }
          />
        }
        searchValue={filters.searchQuery}
        onSearchChange={searchQuery => onChangeFilters({ searchQuery })}
      />
      {openFilterModal && (
        <FilterHoldoutGroupModal
          isOpen={openFilterModal}
          filters={{ ...filters, statuses }}
          onClose={onCloseFilterModal}
          onSubmit={value => {
            onChangeFilters(value);
            onCloseFilterModal();
          }}
          onClearFilters={onClearFilters}
        />
      )}
      <Tabs
        className="flex-1 flex h-full flex-col mt-6"
        value={filters.status}
        onValueChange={value =>
          onChangeFilters({ status: value as CollectionStatusType })
        }
      >
        <TabsList className="px-6">
          <TabsTrigger value="ACTIVE">{t('common:active')}</TabsTrigger>
          <TabsTrigger value="ARCHIVED">{t('common:archived')}</TabsTrigger>
        </TabsList>

        <TabsContent value={filters.status} className="mt-0">
          <TableListContainer>
            <CollectionLoader
              isOrganizationAdmin={isOrganizationAdmin}
              filters={{ ...filters, statuses }}
              setFilters={onChangeFilters}
              onAdd={onAdd}
            />
          </TableListContainer>
        </TabsContent>
      </Tabs>
    </PageLayout.Content>
  );
};

export default PageContent;
