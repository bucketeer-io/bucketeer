import { EnvironmentUpdateParams } from '@api/environment';

export interface EnvironmentUpdateFormValues {
  name: string;
  description?: string;
  requireComment: boolean;
  autoArchiveEnabled: boolean;
  autoArchiveUnusedDays?: number;
  autoArchiveCheckCodeRefs: boolean;
}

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
