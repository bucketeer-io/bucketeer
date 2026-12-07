import { EnvironmentUpdateParams } from '@api/environment';

export interface EnvironmentCreateUpdateForm {
  projectId: string;
  name: string;
  urlCode: string;
  description?: string;
  requireComment: boolean;
  autoArchiveEnabled: boolean;
  autoArchiveUnusedDays?: number;
  autoArchiveCheckCodeRefs: boolean;
}

export type EnvironmentUpdateFormValues = Omit<
  EnvironmentCreateUpdateForm,
  'projectId' | 'urlCode'
>;

// The API rejects the other auto-archive fields unless auto-archive ends up enabled
export const toEnvironmentUpdatePayload = (
  id: string,
  values: EnvironmentUpdateFormValues
): EnvironmentUpdateParams => ({
  id,
  name: values.name,
  description: values.description,
  requireComment: values.requireComment,
  autoArchiveEnabled: values.autoArchiveEnabled,
  ...(values.autoArchiveEnabled && {
    autoArchiveUnusedDays: values.autoArchiveUnusedDays,
    autoArchiveCheckCodeRefs: values.autoArchiveCheckCodeRefs
  })
});
