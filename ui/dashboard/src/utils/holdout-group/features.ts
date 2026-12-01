import { Feature, HoldoutGroupFeature } from '@types';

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
