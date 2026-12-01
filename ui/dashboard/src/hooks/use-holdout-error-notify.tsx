import { useToast } from './use-toast';

// Shows the error of a holdout group request. An error that names another
// group, a flag or a limit is shown with that name; a holdout error this
// dashboard has no text for is shown with the message of the server.
// `errorNotify` reads a holdout error that way for every page, because the
// flag and the segment pages get such errors too.
export const useHoldoutErrorNotify = () => useToast().errorNotify;
