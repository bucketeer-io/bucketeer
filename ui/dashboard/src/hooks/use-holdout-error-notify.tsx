import { useCallback } from 'react';
import { i18n, useTranslation } from 'i18n';
import { resolveHoldoutErrorMessage } from 'utils/holdout-group';
import { useToast } from './use-toast';

// Shows the error of a holdout group request. An error that names another
// group, a flag or a limit is shown with that name; a holdout error this
// dashboard has no text for is shown with the message of the server.
export const useHoldoutErrorNotify = () => {
  const { t } = useTranslation(['holdout']);
  const { notify, errorNotify } = useToast();

  return useCallback(
    (error: unknown) => {
      const resolved = resolveHoldoutErrorMessage(error, key =>
        i18n.exists(key)
      );
      switch (resolved.type) {
        case 'TRANSLATION':
          return notify({
            messageType: 'error',
            message: t(resolved.key, resolved.values)
          });
        case 'SERVER':
          return notify({ messageType: 'error', message: resolved.message });
        default:
          return errorNotify(error);
      }
    },
    [errorNotify, notify, t]
  );
};
