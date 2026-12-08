import { Feature, HoldoutGroupFeature } from '@types';
import { getRecommendedHoldoutVariationId } from './variation';

// The target flags of a group in the order the page lists them: the flag
// added last first, and flags added together by ID.
export const sortHoldoutGroupFeatures = (
  features: HoldoutGroupFeature[] = []
): HoldoutGroupFeature[] =>
  [...features].sort(
    (a, b) =>
      Number(b.addedAt) - Number(a.addedAt) ||
      a.featureId.localeCompare(b.featureId)
  );

export interface HoldoutVariationChoice {
  featureId: string;
  // The variation chosen for the held-out users. Empty until one is chosen.
  holdoutVariationId: string;
  // The variation the dialog recommends for the flag, if it has one.
  recommendedVariationId?: string;
}

// The choices of the add-flags dialog for the flags selected in it. A flag
// starts on its recommended variation and keeps the variation chosen for it
// afterwards. A flag that is selected before it is loaded, as a flag the
// dialog is opened for is, takes its recommended variation once it is.
//
// A flag ID can be the name of a property every object has, such as
// "constructor", so a chosen variation is read as an own property only.
export const toHoldoutVariationChoices = (
  selectedFlagIds: string[],
  chosenVariationIds: Record<string, string | undefined>,
  getFlag: (
    id: string
  ) =>
    Pick<Feature, 'variations' | 'offVariation' | 'defaultStrategy'> | undefined
): HoldoutVariationChoice[] =>
  selectedFlagIds.map(featureId => {
    const flag = getFlag(featureId);
    const recommendedVariationId = flag
      ? getRecommendedHoldoutVariationId(flag)
      : undefined;
    const chosenVariationId = Object.prototype.hasOwnProperty.call(
      chosenVariationIds,
      featureId
    )
      ? chosenVariationIds[featureId]
      : undefined;
    return {
      featureId,
      holdoutVariationId: chosenVariationId || recommendedVariationId || '',
      recommendedVariationId
    };
  });

// What the row of a selected flag shows where its variation is chosen.
// PICKER: the variations of the flag.
// LOADING: the flag is being read.
// FAILED: the flag could not be read. It can be read again.
export type HoldoutSelectedFlagState = 'PICKER' | 'LOADING' | 'FAILED';

// A flag the dialog opens with is read by itself. While it is known from
// nowhere else, its row has no variation to choose from, so the row says
// whether the flag is still being read or could not be read. A flag that
// was selected in the list is known from the list and has no read.
export const getHoldoutSelectedFlagState = (
  isKnown: boolean,
  read?: { isFetching: boolean; isError: boolean }
): HoldoutSelectedFlagState => {
  if (isKnown || !read) return 'PICKER';
  if (read.isFetching) return 'LOADING';
  return read.isError ? 'FAILED' : 'PICKER';
};

// The choices that differ from the recommendation of their flag. Each needs
// the explicit confirmation of the administrator before it is submitted.
export const getUnrecommendedHoldoutVariationChoices = (
  choices: HoldoutVariationChoice[]
): HoldoutVariationChoice[] =>
  choices.filter(
    choice =>
      !!choice.holdoutVariationId &&
      choice.holdoutVariationId !== choice.recommendedVariationId
  );

// Whether the choices can be submitted: there is at least one flag, every
// flag has a variation, and every variation that is not the recommended one
// is confirmed.
export const canSubmitHoldoutVariationChoices = (
  choices: HoldoutVariationChoice[],
  confirmed: boolean
): boolean => {
  if (!choices.length) return false;
  if (choices.some(choice => !choice.holdoutVariationId)) return false;
  return !getUnrecommendedHoldoutVariationChoices(choices).length || confirmed;
};

export interface HoldoutFlagChoice {
  id: string;
  name: string;
  enabled: boolean;
  // Whether the flag is a target of the group already and cannot be added.
  isTarget: boolean;
}

// The flags the add-flags dialog lists, in the order they were loaded. A flag
// that is already a target of the group stays in the list, marked, instead of
// being left out: the list loads its next page when it is scrolled, so a page
// that holds targets only must still give it rows to scroll.
export const toHoldoutFlagChoices = (
  flags: Pick<Feature, 'id' | 'name' | 'enabled'>[],
  targetFlagIds: string[]
): HoldoutFlagChoice[] =>
  flags.map(({ id, name, enabled }) => ({
    id,
    name,
    enabled,
    isTarget: targetFlagIds.includes(id)
  }));
