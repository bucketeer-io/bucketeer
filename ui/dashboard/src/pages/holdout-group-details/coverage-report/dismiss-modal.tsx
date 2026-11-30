import { useState } from 'react';
import { Trans } from 'react-i18next';
import { holdoutGroupCoverageEntryDismisser } from '@api/holdout-group';
import { useMutation } from '@tanstack/react-query';
import { HOLDOUT_GROUP_COVERAGE_NOTE_MAX_LENGTH } from 'constants/holdout-group';
import { useToast } from 'hooks';
import { useTranslation } from 'i18n';
import { HoldoutGroup, HoldoutGroupCoverageEntry } from '@types';
import {
  countHoldoutCoverageNoteCharacters,
  getHoldoutCoverageNoteError,
  normalizeHoldoutCoverageNote
} from 'utils/holdout-group';
import { cn } from 'utils/style';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import DialogModal from 'components/modal/dialog';
import TextArea from 'components/textarea';

const NOTE_FIELD_ID = 'holdout-coverage-note';

// The dialog that dismisses an entry of the coverage report with a note, or
// replaces the note of an entry that is dismissed already.
const DismissModal = ({
  holdoutGroup,
  entry,
  onClose,
  onError
}: {
  holdoutGroup: HoldoutGroup;
  entry: HoldoutGroupCoverageEntry;
  onClose: () => void;
  onError: (error: unknown) => void;
}) => {
  const { t } = useTranslation(['holdout', 'common']);
  const { notify } = useToast();
  const isDismissed = !!entry.dismissal;
  const [note, setNote] = useState(entry.dismissal?.note || '');
  // The error of an empty note is held back until the note was edited.
  const [isTouched, setIsTouched] = useState(false);

  const noteError = getHoldoutCoverageNoteError(note);
  const length = countHoldoutCoverageNoteCharacters(note);
  const shownError =
    noteError === 'TOO_LONG' || (noteError === 'REQUIRED' && isTouched)
      ? noteError
      : undefined;

  const mutation = useMutation({
    mutationFn: () =>
      holdoutGroupCoverageEntryDismisser({
        id: holdoutGroup.id,
        environmentId: holdoutGroup.environmentId,
        featureId: entry.featureId,
        note: normalizeHoldoutCoverageNote(note)
      }),
    onSuccess: () => {
      notify({
        message: t(isDismissed ? 'done.note-updated' : 'done.entry-dismissed')
      });
      onClose();
    },
    onError
  });

  return (
    <DialogModal
      className="w-[560px] max-w-[calc(100vw-48px)]"
      title={t(
        isDismissed ? 'coverage.edit-note-title' : 'coverage.dismiss-title'
      )}
      isOpen
      onClose={onClose}
    >
      <div className="flex flex-col w-full gap-y-4 p-5">
        <p className="typo-para-medium text-gray-700 break-words">
          <Trans
            i18nKey={
              isDismissed
                ? 'holdout:coverage.edit-note-desc'
                : 'holdout:coverage.dismiss-desc'
            }
            values={{
              flag: entry.featureName || entry.featureId,
              group: holdoutGroup.name
            }}
            components={{ bold: <strong /> }}
          />
        </p>
        <div className="flex flex-col gap-y-1">
          <label
            htmlFor={NOTE_FIELD_ID}
            className="typo-para-small text-gray-600"
          >
            {t('coverage.note')}
          </label>
          <TextArea
            id={NOTE_FIELD_ID}
            rows={4}
            value={note}
            placeholder={t('coverage.note-placeholder')}
            aria-invalid={!!shownError}
            onChange={event => {
              setIsTouched(true);
              setNote(event.target.value);
            }}
          />
          <div className="flex items-start justify-between gap-x-4">
            <p className="typo-para-small text-accent-red-500">
              {shownError === 'REQUIRED' && t('coverage.note-required')}
              {shownError === 'TOO_LONG' &&
                t('coverage.note-too-long', {
                  max: HOLDOUT_GROUP_COVERAGE_NOTE_MAX_LENGTH.toLocaleString()
                })}
            </p>
            <p
              className={cn('typo-para-small text-gray-500 whitespace-nowrap', {
                'text-accent-red-500': noteError === 'TOO_LONG'
              })}
            >
              {t('coverage.note-length', {
                length: length.toLocaleString(),
                max: HOLDOUT_GROUP_COVERAGE_NOTE_MAX_LENGTH.toLocaleString()
              })}
            </p>
          </div>
        </div>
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
            disabled={!!noteError}
            onClick={() => mutation.mutate()}
          >
            {t(isDismissed ? 'common:save' : 'coverage.dismiss')}
          </Button>
        }
      />
    </DialogModal>
  );
};

export default DismissModal;
