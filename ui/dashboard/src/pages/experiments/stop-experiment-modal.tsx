import { useMemo, useState } from 'react';
import { Trans } from 'react-i18next';
import { useQueryFeature } from '@queries/feature-details';
import { getCurrentEnvironment, useAuth } from 'auth';
import { useTranslation } from 'i18n';
import { Experiment } from '@types';
import { hasEnrollment } from 'utils/experiment-enrollment';
import Dropdown from 'components/dropdown';
import { RadioGroup, RadioGroupItem } from 'components/radio';
import ConfirmModal from 'elements/confirm-modal';
import VariationLabel from 'elements/variation-label';

type AfterStop = 'split' | 'one';

// Stopping a running experiment with an enrollment also decides what its
// rule serves next: the split of the experiment, or one variation.
const StopExperimentModal = ({
  experiment,
  isOpen,
  loading,
  disabled,
  onClose,
  onSubmit
}: {
  experiment: Experiment;
  isOpen: boolean;
  loading?: boolean;
  disabled?: boolean;
  onClose: () => void;
  onSubmit: (ruleVariationId?: string) => void;
}) => {
  const { t } = useTranslation(['form', 'table']);
  const { consoleAccount } = useAuth();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const asksForRule =
    experiment.status === 'RUNNING' && hasEnrollment(experiment.enrollment);

  const { data } = useQueryFeature({
    params: { id: experiment.featureId, environmentId: currentEnvironment.id },
    enabled: asksForRule
  });
  const feature = data?.feature;

  const [afterStop, setAfterStop] = useState<AfterStop>('split');
  const [variationId, setVariationId] = useState('');

  const ruleTitle = useMemo(() => {
    const ruleId = experiment.enrollment?.ruleId ?? '';
    if (!ruleId) return t('targeting.default-rule');
    const index = feature?.rules.findIndex(rule => rule.id === ruleId) ?? -1;
    return index < 0
      ? t('experiments.targeting-rule')
      : t('table:feature-flags.rule-index', { index: index + 1 });
  }, [experiment, feature, t]);

  const variationOptions = useMemo(
    () =>
      (feature?.variations ?? experiment.variations).map(
        (variation, index) => ({
          label: (
            <VariationLabel
              label={variation.name || variation.value}
              index={index}
            />
          ),
          value: variation.id
        })
      ),
    [feature, experiment]
  );

  const pickedOne = asksForRule && afterStop === 'one';

  return (
    <ConfirmModal
      isOpen={isOpen}
      onClose={onClose}
      onSubmit={() => onSubmit(pickedOne ? variationId : undefined)}
      title={t('table:popover.stop-experiment')}
      loading={loading}
      disabled={disabled || (pickedOne && !variationId)}
      description={
        <div className="flex flex-col gap-y-4">
          <p>
            <Trans
              i18nKey="table:experiment.confirm-stop-desc"
              values={{ name: experiment.name }}
              components={{ bold: <strong /> }}
            />
          </p>
          {asksForRule && (
            <div className="flex flex-col gap-y-3">
              <p className="typo-para-medium text-gray-800">
                {t('experiments.after-stop', { rule: ruleTitle })}
              </p>
              <RadioGroup
                value={afterStop}
                onValueChange={value => setAfterStop(value as AfterStop)}
                className="flex flex-col gap-y-3"
              >
                <div className="flex items-start gap-x-2">
                  <RadioGroupItem value="split" id="after-stop-split" />
                  <label
                    htmlFor="after-stop-split"
                    className="flex flex-col cursor-pointer"
                  >
                    <span className="typo-para-medium text-gray-700">
                      {t('experiments.after-stop-split')}
                    </span>
                    <span className="typo-para-small text-gray-500">
                      {t('experiments.after-stop-split-desc')}
                    </span>
                  </label>
                </div>
                <div className="flex items-start gap-x-2">
                  <RadioGroupItem value="one" id="after-stop-one" />
                  <label
                    htmlFor="after-stop-one"
                    className="flex flex-col cursor-pointer"
                  >
                    <span className="typo-para-medium text-gray-700">
                      {t('experiments.after-stop-one')}
                    </span>
                    <span className="typo-para-small text-gray-500">
                      {t('experiments.after-stop-one-desc')}
                    </span>
                  </label>
                </div>
              </RadioGroup>
              {afterStop === 'one' && (
                <Dropdown
                  placeholder={t('experiments.select-variation')}
                  options={variationOptions}
                  value={variationId}
                  onChange={value => setVariationId(String(value))}
                  className="w-full"
                />
              )}
            </div>
          )}
        </div>
      }
    />
  );
};

export default StopExperimentModal;
