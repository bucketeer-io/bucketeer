import { useMemo } from 'react';
import { IconAddOutlined } from 'react-icons-material-design';
import { useLocation, useNavigate } from 'react-router';
import { useToggleOpen } from 'hooks';
import { useTranslation } from 'i18n';
import pickBy from 'lodash/pickBy';
import { CollectionStatusType } from '@types';
import { isNotEmpty } from 'utils/data-type';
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
  toHoldoutGroupFilters,
  toHoldoutGroupListQueryString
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

  // The filters are read from the URL on every render and kept nowhere else:
  // a change of a filter is a change of the URL, and the list follows the
  // URL when it changes in any other way, such as going back.
  const filters = useMemo(
    () => toHoldoutGroupFilters(searchOptions),
    [searchOptions]
  );

  const [openFilterModal, onOpenFilterModal, onCloseFilterModal] =
    useToggleOpen(false);

  // A change of anything but the page goes back to the first page.
  const onChangeFilters = (values: Partial<HoldoutGroupFilters>) => {
    const options = pickBy(
      { ...filters, ...values, page: values.page || 1 },
      v => isNotEmpty(v)
    );
    navigate(`${pathname}${toHoldoutGroupListQueryString(options)}`, {
      replace: true
    });
  };

  const onClearFilters = () => {
    onChangeFilters({ statuses: undefined });
    onCloseFilterModal();
  };

  // The search field reports its text again after it was set from the URL.
  // Only a text that differs from the one in the URL is a new search.
  const onSearchChange = (searchQuery: string) => {
    if (searchQuery !== filters.searchQuery) onChangeFilters({ searchQuery });
  };

  return (
    <PageLayout.Content>
      {!isOrganizationAdmin && <ReadOnlyNotice className="px-6 pb-6" />}
      <Filter
        isShowDocumentation={false}
        placeholder={t('form:name-desc-search-placeholder')}
        name="holdout-groups-list-search"
        onOpenFilter={onOpenFilterModal}
        filterCount={filters.statuses?.length ? 1 : undefined}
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
        onSearchChange={onSearchChange}
      />
      {openFilterModal && (
        <FilterHoldoutGroupModal
          isOpen={openFilterModal}
          filters={filters}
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
              filters={filters}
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
