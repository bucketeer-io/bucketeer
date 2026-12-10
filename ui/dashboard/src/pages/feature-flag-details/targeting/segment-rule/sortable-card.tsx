import { useForm, FormProvider } from 'react-hook-form';
import { Trans } from 'react-i18next';
import {
  IconArrowDownwardFilled,
  IconArrowUpwardFilled,
  IconUndoOutlined
} from 'react-icons-material-design';
import { Fragment } from 'react/jsx-runtime';
import { useSortable } from '@dnd-kit/sortable';
import { CSS } from '@dnd-kit/utilities';
import { useTranslation } from 'i18n';
import { GripVertical } from 'lucide-react';
import { Experiment, Feature } from '@types';
import { IconClose, IconDropZone, IconInfo } from '@icons';
import Icon from 'components/icon';
import { Tooltip } from 'components/tooltip';
import Card from '../../elements/card';
import ExperimentBadge from '../experiment-badge';
import { RuleSchema, TargetingSchema } from '../form-schema';
import { DiscardChangesType } from '../types';
import RuleForm from './rule';
import SegmentVariation from './variation';

export interface DragOverlayCardProps {
  segment: RuleSchemaFields;
  segmentIndex: number;
  feature: Feature;
  features: Feature[];
  sdkAttributeKeys: string[];
}

interface RuleSchemaFields extends RuleSchema {
  segmentId: string;
}

export interface SortableCardProps {
  segment: RuleSchemaFields;
  segmentIndex: number;
  segmentRules: RuleSchemaFields[];
  feature: Feature;
  features: Feature[];
  sdkAttributeKeys: string[];
  enrollmentExperiment?: Experiment;
  ghostHeight?: number | null;
  editSegmentRule: (index: number) => boolean;
  handleChangeIndexRule: (type: 'increase' | 'decrease', index: number) => void;
  handleDiscardChanges: (type: DiscardChangesType, index?: number) => void;
  segmentRulesRemove: (index: number) => void;
}

export interface CardContentProps extends Omit<
  SortableCardProps,
  'isDisableAddIndividualRules' | 'isDisableAddPrerequisite' | 'onAddRule'
> {
  displayIndex?: number;
  dragHandleProps?: {
    attributes: ReturnType<typeof useSortable>['attributes'];
    listeners: ReturnType<typeof useSortable>['listeners'];
  };
}

export const CardContent = ({
  segmentIndex,
  displayIndex,
  segmentRules,
  feature,
  features,
  sdkAttributeKeys,
  enrollmentExperiment,
  editSegmentRule,
  handleChangeIndexRule,
  handleDiscardChanges,
  segmentRulesRemove,
  dragHandleProps
}: CardContentProps) => {
  const { t } = useTranslation(['table', 'form']);

  return (
    <Card>
      <div className="w-full h-8 flex items-center justify-between">
        <div className="flex items-center gap-x-2">
          {segmentRules.length > 1 && (
            <div
              className="flex-center cursor-grab active:cursor-grabbing text-gray-400 hover:text-gray-600 touch-none"
              {...dragHandleProps?.attributes}
              {...dragHandleProps?.listeners}
            >
              <GripVertical size={16} />
            </div>
          )}
          <p className="typo-para-medium leading-5 text-gray-700">
            <Trans
              i18nKey={'table:feature-flags.rule-index'}
              values={{ index: (displayIndex ?? segmentIndex) + 1 }}
            />
          </p>
          {enrollmentExperiment && (
            <ExperimentBadge experiment={enrollmentExperiment} />
          )}
          <Tooltip
            align="start"
            alignOffset={-68}
            content={t('form:targeting.tooltip.custom-rules')}
            trigger={
              <div className="flex-center size-fit">
                <Icon icon={IconInfo} size={'xxs'} color="gray-500" />
              </div>
            }
            className="max-w-[400px]"
          />
        </div>
        <div className="flex items-center gap-x-2">
          {editSegmentRule(segmentIndex) && (
            <div
              className="flex-center h-8 w-8 px-2 rounded-md cursor-pointer group border border-gray-300 hover:border-gray-800"
              onClick={() =>
                handleDiscardChanges(DiscardChangesType.CUSTOM, segmentIndex)
              }
            >
              <Icon
                icon={IconUndoOutlined}
                size={'sm'}
                className="flex-center text-gray-500 group-hover:text-gray-700"
              />
            </div>
          )}
          {segmentRules.length > 1 && (
            <div className="flex items-center gap-x-1">
              {segmentIndex !== segmentRules.length - 1 && (
                <div
                  className="flex-center group cursor-pointer"
                  onClick={() =>
                    handleChangeIndexRule('increase', segmentIndex)
                  }
                >
                  <Icon
                    icon={IconArrowDownwardFilled}
                    size={'sm'}
                    className="text-gray-500 group-hover:text-gray-700"
                  />
                </div>
              )}
              {segmentIndex !== 0 && (
                <div
                  className="flex-center group cursor-pointer"
                  onClick={() =>
                    handleChangeIndexRule('decrease', segmentIndex)
                  }
                >
                  <Icon
                    icon={IconArrowUpwardFilled}
                    size={'sm'}
                    className="text-gray-500 group-hover:text-gray-700"
                  />
                </div>
              )}
            </div>
          )}
          {enrollmentExperiment ? (
            <Tooltip
              align="end"
              className="max-w-[320px]"
              content={t('form:experiments.rule-delete-held', {
                name: enrollmentExperiment.name
              })}
              trigger={
                <div
                  aria-disabled
                  className="flex-center cursor-not-allowed opacity-50"
                >
                  <Icon
                    icon={IconClose}
                    size={'sm'}
                    className="flex-center text-gray-500"
                  />
                </div>
              }
            />
          ) : (
            <div
              className="flex-center cursor-pointer group"
              onClick={() => segmentRulesRemove(segmentIndex)}
            >
              <Icon
                icon={IconClose}
                size={'sm'}
                className="flex-center text-gray-500 group-hover:text-gray-700"
              />
            </div>
          )}
        </div>
      </div>
      <Fragment>
        <RuleForm
          feature={feature}
          features={features}
          segmentIndex={segmentIndex}
          sdkAttributeKeys={sdkAttributeKeys}
        />
        <SegmentVariation
          feature={feature}
          segmentIndex={segmentIndex}
          segmentRules={segmentRules}
        />
      </Fragment>
    </Card>
  );
};

export const DragOverlayCard = ({
  segment,
  segmentIndex,
  feature,
  features,
  sdkAttributeKeys
}: DragOverlayCardProps) => {
  // Mount RuleForm/SegmentVariation in an isolated FormProvider seeded with a
  // frozen snapshot at index 0, so their useFieldArray / Form.Field hooks never
  // touch the live parent form store.
  const snapshotMethods = useForm<TargetingSchema>({
    defaultValues: {
      segmentRules: [segment]
    } as unknown as TargetingSchema
  });

  const noop = () => false;

  return (
    <FormProvider {...snapshotMethods}>
      <CardContent
        segment={segment}
        segmentIndex={0}
        displayIndex={segmentIndex}
        segmentRules={[segment]}
        feature={feature}
        features={features}
        sdkAttributeKeys={sdkAttributeKeys}
        editSegmentRule={noop}
        handleChangeIndexRule={() => {}}
        handleDiscardChanges={() => {}}
        segmentRulesRemove={() => {}}
      />
    </FormProvider>
  );
};

const SortableCard = ({
  segment,
  segmentIndex,
  segmentRules,
  feature,
  features,
  sdkAttributeKeys,
  ghostHeight,
  enrollmentExperiment,
  editSegmentRule,
  handleChangeIndexRule,
  handleDiscardChanges,
  segmentRulesRemove
}: SortableCardProps) => {
  const {
    attributes,
    listeners,
    setNodeRef,
    transform,
    transition,
    isDragging
  } = useSortable({ id: segment.segmentId });

  const style = {
    transform: CSS.Transform.toString(transform),
    transition
  };

  return (
    <div ref={setNodeRef} style={style} className="flex flex-col w-full">
      {isDragging ? (
        <div
          className="flex items-center justify-center gap-x-2 w-full rounded-lg border-2 border-dashed border-primary-500 bg-primary-50 text-primary-500"
          style={{ height: ghostHeight ?? undefined }}
        >
          <Icon icon={IconDropZone} className="w-[120px] h-[120px]" />
        </div>
      ) : (
        <CardContent
          segment={segment}
          segmentIndex={segmentIndex}
          segmentRules={segmentRules}
          feature={feature}
          features={features}
          sdkAttributeKeys={sdkAttributeKeys}
          enrollmentExperiment={enrollmentExperiment}
          editSegmentRule={editSegmentRule}
          handleChangeIndexRule={handleChangeIndexRule}
          handleDiscardChanges={handleDiscardChanges}
          segmentRulesRemove={segmentRulesRemove}
          dragHandleProps={{ attributes, listeners }}
        />
      )}
    </div>
  );
};

export default SortableCard;
