import { useMemo, useState } from 'react';
import { featureFetcher } from '@api/features';
import { holdoutGroupFeaturesAdder } from '@api/holdout-group';
import { FEATURE_QUERY_KEY } from '@queries/feature-details';
import { useMutation, useQueries } from '@tanstack/react-query';
import { useToast } from 'hooks';
import { useFeatureFlagsLoader } from 'hooks/use-feature-loading-more';
import { useHoldoutErrorNotify } from 'hooks/use-holdout-error-notify';
import { useTranslation } from 'i18n';
import { Feature, HoldoutGroup } from '@types';
import {
  canSubmitHoldoutVariationChoices,
  getHoldoutSelectedFlagState,
  getRecommendedHoldoutVariationId,
  getUnrecommendedHoldoutVariationChoices,
  toHoldoutFlagChoices,
  toHoldoutVariationChoices
} from 'utils/holdout-group';
import { IconClose } from '@icons';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import Checkbox from 'components/checkbox';
import Icon from 'components/icon';
import InfoMessage from 'components/info-message';
import DialogModal from 'components/modal/dialog';
import Spinner from 'components/spinner';
import DropdownMenuWithSearch from 'elements/dropdown-with-search';

const getVariationLabel = (
  feature: Feature | undefined,
  variationId: string
) => {
  const variation = feature?.variations.find(item => item.id === variationId);
  return variation ? variation.name || variation.value : variationId;
};

const AddFlagsModal = ({
  isOpen,
  holdoutGroup,
  initialFlagIds,
  notice,
  onClose
}: {
  isOpen: boolean;
  holdoutGroup: HoldoutGroup;
  // The flags the dialog opens with, selected. They can be deselected and
  // others selected, as in a dialog that opens with none.
  initialFlagIds?: string[];
  // What adding the flags the dialog opens with does besides making them
  // targets.
  notice?: string;
  onClose: () => void;
}) => {
  const { t } = useTranslation(['holdout', 'common', 'message']);
  const { notify } = useToast();
  const holdoutErrorNotify = useHoldoutErrorNotify();

  const targetFlagIds = useMemo(
    () => (holdoutGroup.features || []).map(feature => feature.featureId),
    [holdoutGroup.features]
  );

  // The variation chosen for each selected flag, by flag ID.
  const [variationIds, setVariationIds] = useState<Record<string, string>>({});
  const [selectedFlagIds, setSelectedFlagIds] = useState<string[]>(() =>
    (initialFlagIds || []).filter(id => !targetFlagIds.includes(id))
  );
  const [confirmed, setConfirmed] = useState(false);

  // A flag the dialog opens with is read by itself: the list below loads
  // page by page and may not have reached it.
  const initialFlagQueries = useQueries({
    queries: (initialFlagIds || []).map(id => {
      const params = { id, environmentId: holdoutGroup.environmentId };
      return {
        queryKey: [FEATURE_QUERY_KEY, params],
        queryFn: () => featureFetcher(params)
      };
    })
  });

  const {
    allAvailableFlags,
    filteredFlags,
    isInitialLoading,
    isLoadingMore,
    isSearching,
    hasMore,
    loadMore,
    onSearchChange
  } = useFeatureFlagsLoader({
    environmentId: holdoutGroup.environmentId,
    selectedFlagIds,
    filterSelected: true
  });

  const flagOptions = useMemo(
    () =>
      toHoldoutFlagChoices(filteredFlags, targetFlagIds).map(flag => ({
        label: flag.isTarget
          ? t('flags.already-target', { name: flag.name })
          : flag.name,
        value: flag.id,
        enabled: flag.enabled,
        disabled: flag.isTarget
      })),
    [filteredFlags, targetFlagIds, t]
  );

  const getFlag = (id: string): Feature | undefined =>
    allAvailableFlags.find(flag => flag.id === id) ||
    initialFlagQueries.find(query => query.data?.feature.id === id)?.data
      ?.feature;

  // The read of a flag the dialog opened with. The queries are in the order
  // of the IDs.
  const getInitialFlagQuery = (id: string) => {
    const index = (initialFlagIds || []).indexOf(id);
    return index < 0 ? undefined : initialFlagQueries[index];
  };

  const choices = toHoldoutVariationChoices(
    selectedFlagIds,
    variationIds,
    getFlag
  );
  const unrecommended = getUnrecommendedHoldoutVariationChoices(choices);

  const onToggleFlag = (id: string) => {
    if (targetFlagIds.includes(id)) return;
    setConfirmed(false);
    if (selectedFlagIds.includes(id)) {
      setSelectedFlagIds(selectedFlagIds.filter(item => item !== id));
      return;
    }
    const flag = getFlag(id);
    setSelectedFlagIds([...selectedFlagIds, id]);
    setVariationIds({
      ...variationIds,
      [id]: (flag && getRecommendedHoldoutVariationId(flag)) || ''
    });
  };

  const mutation = useMutation({
    mutationFn: () =>
      holdoutGroupFeaturesAdder({
        id: holdoutGroup.id,
        environmentId: holdoutGroup.environmentId,
        features: choices.map(({ featureId, holdoutVariationId }) => ({
          featureId,
          holdoutVariationId
        }))
      }),
    onSuccess: () => {
      notify({
        message: t('done.flags-added', { count: choices.length })
      });
      onClose();
    },
    onError: error => holdoutErrorNotify(error)
  });

  return (
    <DialogModal
      className="w-[720px] max-w-[calc(100vw-48px)]"
      title={t('flags.add-title')}
      isOpen={isOpen}
      onClose={onClose}
    >
      <div className="flex flex-col w-full gap-y-4 p-5 max-h-[70vh] overflow-y-auto">
        <p className="typo-para-medium text-gray-700">{t('flags.add-desc')}</p>
        {notice && <InfoMessage isToggleable={false} title={notice} />}
        {holdoutGroup.status === 'RUNNING' && (
          <InfoMessage
            typeOfIcon="warning"
            isToggleable={false}
            title={t('flags.add-running-title')}
            description={t(
              holdoutGroup.goalIds?.length
                ? 'flags.add-running-measured'
                : 'flags.add-running'
            )}
          />
        )}
        <div className="flex flex-col gap-y-1">
          <p className="typo-para-small text-gray-600">{t('flags.flags')}</p>
          <DropdownMenuWithSearch
            isMultiselect
            isLoading={isInitialLoading}
            isLoadingMore={isLoadingMore}
            isSearching={isSearching}
            isHasMore={hasMore}
            onHasMoreOptions={loadMore}
            onSearchChange={onSearchChange}
            placeholder={t('flags.select-flags')}
            label={
              selectedFlagIds.length
                ? t('flags.flags-selected', { count: selectedFlagIds.length })
                : ''
            }
            options={flagOptions}
            selectedOptions={selectedFlagIds}
            onSelectOption={value => onToggleFlag(String(value))}
          />
        </div>
        {!!choices.length && (
          <div className="flex flex-col w-full rounded-lg border border-gray-200">
            <div className="flex items-center gap-x-4 px-4 py-2 bg-gray-100 rounded-t-lg typo-para-small text-gray-600">
              <p className="flex-1">{t('common:flag')}</p>
              <p className="w-[300px]">{t('flags.holdout-variation')}</p>
              <span className="w-6" />
            </div>
            {choices.map(choice => {
              const flag = getFlag(choice.featureId);
              const read = getInitialFlagQuery(choice.featureId);
              const state = getHoldoutSelectedFlagState(!!flag, read);
              // The recommended variation carries its label in the list and
              // in the closed picker alike.
              const getOptionLabel = (variationId: string) => {
                const name = getVariationLabel(flag, variationId);
                return variationId === choice.recommendedVariationId
                  ? t('flags.recommended-variation', { name })
                  : name;
              };
              return (
                <div
                  key={choice.featureId}
                  className="flex items-center gap-x-4 px-4 py-3 border-t border-gray-200"
                >
                  <div className="flex flex-col flex-1 min-w-0">
                    <p className="typo-para-medium text-gray-700 truncate">
                      {flag?.name || choice.featureId}
                    </p>
                    <p className="typo-para-small text-gray-500 truncate">
                      {choice.featureId}
                    </p>
                  </div>
                  <div className="w-[300px]">
                    {state === 'LOADING' && <Spinner />}
                    {state === 'FAILED' && (
                      <div
                        role="alert"
                        className="flex items-center justify-between gap-x-2"
                      >
                        <p className="typo-para-small text-accent-red-500">
                          {t('flags.load-failed')}
                        </p>
                        <Button
                          type="button"
                          variant="text"
                          size="sm"
                          onClick={() => read?.refetch()}
                        >
                          {t('message:retry')}
                        </Button>
                      </div>
                    )}
                    {state === 'PICKER' && (
                      <DropdownMenuWithSearch
                        hideSearchInput
                        placeholder={t('flags.select-variation')}
                        label={
                          choice.holdoutVariationId
                            ? getOptionLabel(choice.holdoutVariationId)
                            : ''
                        }
                        options={(flag?.variations || []).map(variation => ({
                          label: getOptionLabel(variation.id),
                          value: variation.id
                        }))}
                        selectedOptions={
                          choice.holdoutVariationId
                            ? [choice.holdoutVariationId]
                            : []
                        }
                        onSelectOption={value => {
                          setConfirmed(false);
                          setVariationIds({
                            ...variationIds,
                            [choice.featureId]: String(value)
                          });
                        }}
                      />
                    )}
                  </div>
                  <button
                    type="button"
                    aria-label={t('flags.deselect-flag')}
                    className="flex-center size-6 rounded hover:bg-gray-100"
                    onClick={() => onToggleFlag(choice.featureId)}
                  >
                    <Icon icon={IconClose} size="xxs" color="gray-500" />
                  </button>
                </div>
              );
            })}
          </div>
        )}
        <p className="typo-para-small text-gray-600">
          {t('flags.recommended-hint')}
        </p>
        {!!unrecommended.length && (
          <div className="flex flex-col gap-y-3 p-4 rounded-lg border border-accent-yellow-500 bg-accent-yellow-50">
            <p className="typo-para-medium text-gray-700">
              {t('flags.other-variation-warning')}
            </p>
            <ul className="list-disc list-inside typo-para-small text-gray-700">
              {unrecommended.map(choice => {
                const flag = getFlag(choice.featureId);
                return (
                  <li key={choice.featureId} className="break-all">
                    {t('flags.other-variation-item', {
                      flag: flag?.name || choice.featureId,
                      variation: getVariationLabel(
                        flag,
                        choice.holdoutVariationId
                      )
                    })}
                  </li>
                );
              })}
            </ul>
            <Checkbox
              checked={confirmed}
              title={t('flags.other-variation-confirm')}
              onCheckedChange={checked => setConfirmed(checked === true)}
            />
          </div>
        )}
      </div>
      <ButtonBar
        primaryButton={
          <Button type="button" variant="secondary" onClick={onClose}>
            {t('common:cancel')}
          </Button>
        }
        secondaryButton={
          <Button
            type="button"
            loading={mutation.isPending}
            disabled={!canSubmitHoldoutVariationChoices(choices, confirmed)}
            onClick={() => mutation.mutate()}
          >
            {t('flags.add')}
          </Button>
        }
      />
    </DialogModal>
  );
};

export default AddFlagsModal;
