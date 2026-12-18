import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { FormProvider, useFieldArray, useForm } from 'react-hook-form';
import { Link } from 'react-router';
import { featureUpdater } from '@api/features';
import { yupResolver } from '@hookform/resolvers/yup';
import { useQueryExperiments } from '@queries/experiments';
import {
  FEATURE_QUERY_KEY,
  updateFeatureCache
} from '@queries/feature-details';
import { useQueryFeatures } from '@queries/features';
import { useQueryRollouts } from '@queries/rollouts';
import { useCreateScheduledFlagChange } from '@queries/scheduled-flag-changes';
import { useQueryClient } from '@tanstack/react-query';
import { getCurrentEnvironment, useAuth } from 'auth';
import { SCHEDULED_FLAG_CHANGES_ENABLED } from 'configs';
import { PAGE_PATH_EXPERIMENTS } from 'constants/routing';
import {
  useRefreshAtStatusChange,
  useRunningExperiments,
  useToast,
  useToggleOpen
} from 'hooks';
import useOptions from 'hooks/use-options';
import { useUnsavedLeavePage } from 'hooks/use-unsaved-leave-page';
import { useUserSegmentsLoader } from 'hooks/use-user-segments-loading-more';
import { useTranslation } from 'i18n';
import { isEqual, isNil } from 'lodash';
import cloneDeep from 'lodash/cloneDeep';
import uniq from 'lodash/uniq';
import {
  Evaluation,
  Feature,
  FeatureRule,
  FeatureRuleClauseOperator,
  FeatureRuleStrategy,
  ScheduledChangePayload
} from '@types';
import { isEmpty, isNotEmpty } from 'utils/data-type';
import { experimentsInStatus } from 'utils/experiment-enrollment';
import { checkFieldDirty } from 'utils/function';
import { IconDebugger } from '@icons';
import { AddDebuggerFormType } from 'pages/debugger/form-schema';
import Button from 'components/button';
import { ButtonBar } from 'components/button-bar';
import Form from 'components/form';
import Icon from 'components/icon';
import InfoMessage from 'components/info-message';
import { Tooltip } from 'components/tooltip';
import DisabledButtonTooltip from 'elements/disabled-button-tooltip';
import PageLayout from 'elements/page-layout';
import ConfirmationRequiredModal, {
  ConfirmRequiredValues
} from '../elements/confirm-required-modal';
import { SCHEDULE_TYPE_SCHEDULE } from '../elements/confirm-required-modal/form-schema';
import DiscardChangeModal from '../elements/discard-changes-modal';
import ScheduledChangesBanner from '../elements/scheduled-changes-banner';
import AddRule from './add-rule';
import AudienceTraffic from './audience-traffic';
import { initialPrerequisite } from './constants';
import CreateDebuggerForm from './debugger/create-form';
import TargetingDebuggerResults from './debugger/results';
import DefaultRule from './default-rule';
import { EvaluationFlow, FLOW_LABELS, FlowStep } from './evaluation-flow';
import FlagOffDescription from './flag-off-description';
import {
  fetchedFlagVersion,
  flagRefreshBlocksSave,
  FlagRefresh
} from './flag-refresh';
import FlagSwitch from './flag-switch';
import { formSchema, TargetingSchema } from './form-schema';
import IndividualRule from './individual-rule';
import PrerequisiteRule from './prerequisite-rule';
import PrerequisiteBanner from './prerequisite-rule/prerequisite-banner';
import TargetSegmentRule from './segment-rule';
import {
  DiscardChangesState,
  DiscardChangesStateData,
  DiscardChangesType,
  IndividualRuleItem,
  PrerequisiteSchema,
  RuleCategory
} from './types';
import {
  checkDefaultRuleDiscardChanges,
  computeRuleOrder,
  getDefaultRule,
  getFeatureRuleLabels,
  handleCheckIndividualDiscardChanges,
  handleCheckIndividualRules,
  handleCheckPrerequisiteDiscardChanges,
  handleCheckPrerequisites,
  handleCheckRuleDeleted,
  handleCheckSegmentRules,
  handleCheckSegmentRulesDiscardChanges,
  handleCreateDefaultValues,
  handleGetDefaultRuleStrategy,
  handleGetStrategy,
  handleSwapRuleFeature,
  hasRulePositionChanged,
  normalizeSegmentRules,
  reorderWithReset
} from './utils';

const TargetingPage = ({
  feature,
  editable
}: {
  feature: Feature;
  editable: boolean;
}) => {
  const { consoleAccount } = useAuth();
  const {
    situationOptions,
    conditionerCompareOptions,
    conditionerDateOptions
  } = useOptions();
  const currentEnvironment = getCurrentEnvironment(consoleAccount!);
  const { t } = useTranslation(['common', 'form', 'message']);
  const { notify, errorNotify } = useToast();
  const queryClient = useQueryClient();

  const [isOpenConfirmModal, onOpenConfirmModal, onCloseConfirmModal] =
    useToggleOpen(false);

  const [isOpenDebuggerModal, onOpenDebuggerModal, onCloseDebuggerModal] =
    useToggleOpen(false);

  const [evaluations, setEvaluations] = useState<Evaluation[]>([]);
  const [isOpenResults, onOpenResultsModal, onCloseResultsModal] =
    useToggleOpen(false);
  const [debuggerForm, setDebuggerForm] = useState<AddDebuggerFormType | null>(
    null
  );
  const [trackedFeature, setTrackedFeature] = useState<Feature>(
    cloneDeep(feature)
  );
  const [actionRuleSegment, setActionRuleSegment] = useState<
    'new-rule' | 'edit-rule' | undefined
  >(undefined);
  const [ruleDiscardChange, setRuleDiscardChange] = useState<
    DiscardChangesType | undefined
  >(undefined);
  const [reorderRule, setReorderRule] = useState<boolean>(false);
  const [isShowRules, setIsShowRules] = useState<boolean>(feature.enabled);
  const [discardChangesState, setDiscardChangesState] =
    useState<DiscardChangesState>({
      type: undefined,
      isOpen: false,
      data: [],
      ruleIndex: undefined
    });

  const { data: rolloutCollection } = useQueryRollouts({
    params: {
      cursor: String(0),
      environmentId: currentEnvironment.id,
      featureIds: [feature.id]
    }
  });

  const { data: collection } = useQueryFeatures({
    params: {
      cursor: String(0),
      environmentId: currentEnvironment.id,
      archived: false
    },
    enabled: !!currentEnvironment
  });

  const waitingRunningRollouts =
    rolloutCollection?.progressiveRollouts?.filter(item =>
      ['WAITING', 'RUNNING'].includes(item.status)
    ) || [];

  // Archived experiments are included because an archived waiting experiment
  // still holds its rule.
  const { data: experimentCollection, refetch: refetchExperiments } =
    useQueryExperiments({
      params: {
        cursor: String(0),
        environmentId: currentEnvironment.id,
        featureId: feature.id,
        statuses: ['WAITING', 'RUNNING'],
        kinds: ['KIND_EXPERIMENT']
      }
    });

  // An experiment can start or stop in another window, which changes what
  // this page lets the user edit and can rewrite the bound rule of the flag.
  // The experiment list can return first. Save and the confirm dialog stay
  // closed until the flag refresh has succeeded and the form is on that
  // version. A failed refresh keeps them closed until the next focus.
  const [flagRefresh, setFlagRefresh] = useState<FlagRefresh>('done');
  const [refreshedVersion, setRefreshedVersion] = useState<number | null>(null);
  const flagRefreshRef = useRef<FlagRefresh>('done');
  const refreshedVersionRef = useRef<number | null>(null);
  const latestRefresh = useRef(0);
  const rememberFlagRefresh = useCallback(
    (refresh: FlagRefresh, version: number | null) => {
      flagRefreshRef.current = refresh;
      refreshedVersionRef.current = version;
      setFlagRefresh(refresh);
      setRefreshedVersion(version);
    },
    []
  );
  const refreshFromOtherWindows = useCallback(() => {
    refetchExperiments({ cancelRefetch: false });
    const refresh = ++latestRefresh.current;
    rememberFlagRefresh('pending', refreshedVersionRef.current);
    onCloseConfirmModal();
    queryClient
      .refetchQueries(
        { queryKey: [FEATURE_QUERY_KEY], type: 'active' },
        { throwOnError: true }
      )
      .then(() => {
        if (refresh !== latestRefresh.current) return;
        const version = fetchedFlagVersion(
          queryClient.getQueriesData({ queryKey: [FEATURE_QUERY_KEY] }),
          feature.id,
          currentEnvironment.id
        );
        if (version === null) {
          rememberFlagRefresh('failed', refreshedVersionRef.current);
          return;
        }
        rememberFlagRefresh('done', version);
      })
      .catch(() => {
        if (refresh !== latestRefresh.current) return;
        rememberFlagRefresh('failed', refreshedVersionRef.current);
      });
  }, [
    refetchExperiments,
    queryClient,
    feature.id,
    currentEnvironment.id,
    onCloseConfirmModal,
    rememberFlagRefresh
  ]);
  useEffect(() => {
    window.addEventListener('focus', refreshFromOtherWindows);
    return () => window.removeEventListener('focus', refreshFromOtherWindows);
  }, [refreshFromOtherWindows]);
  // Starting or stopping also happens on time, with this window in front.
  useRefreshAtStatusChange(
    experimentCollection?.experiments,
    refreshFromOtherWindows
  );
  const enrollmentExperiments = experimentCollection?.experiments;
  const { active: runningExperiments } = useRunningExperiments(
    experimentsInStatus(experimentCollection?.experiments, 'RUNNING'),
    currentEnvironment.id
  );

  const features = useMemo(() => collection?.features || [], [collection]);

  const activeFeatures = useMemo(
    () => features.filter(item => !item.archived) || [],
    [features]
  );

  const form = useForm<TargetingSchema>({
    resolver: yupResolver(formSchema),
    defaultValues: handleCreateDefaultValues(feature),
    mode: 'onChange'
  });

  const {
    control,
    formState: { isDirty, isValid, dirtyFields, isSubmitting },
    watch,
    setValue,
    reset,
    resetField,
    getValues
  } = form;

  useUnsavedLeavePage({
    isShow: isDirty && !isSubmitting
  });

  // Save sends the default strategy whole, so edits made on an older version
  // of the flag would overwrite what changed since.
  const [loadedVersion, setLoadedVersion] = useState(feature.version);
  const flagChanged = feature.version !== loadedVersion;
  // The form is reconciled when loadedVersion reaches the version the focus
  // refresh fetched. Until then Save still holds the previous split.
  const flagRefreshing =
    flagRefreshBlocksSave(flagRefresh, refreshedVersion, loadedVersion) ||
    flagRefreshBlocksSave(
      flagRefreshRef.current,
      refreshedVersionRef.current,
      loadedVersion
    );
  const loadLatestFlag = useCallback(() => {
    reset(handleCreateDefaultValues(feature));
    setTrackedFeature(cloneDeep(feature));
    setIsShowRules(feature.enabled);
    setLoadedVersion(feature.version);
  }, [feature, reset]);
  useEffect(() => {
    if (!flagChanged) return;
    onCloseConfirmModal();
    if (!isDirty) loadLatestFlag();
  }, [flagChanged, isDirty, loadLatestFlag, onCloseConfirmModal]);

  const enabledWatch = watch('enabled');
  const prerequisitesWatch = [...(watch('prerequisites') || [])];
  const segmentRulesWatch = [...(watch('segmentRules') || [])];

  const referencedSegmentIds = useMemo(() => {
    const collectFromRules = (rules: FeatureRule[]) =>
      rules.flatMap(rule =>
        rule.clauses
          .filter(
            clause => clause.operator === FeatureRuleClauseOperator.SEGMENT
          )
          .flatMap(clause => clause.values || [])
      );
    return uniq([
      ...collectFromRules(feature.rules),
      ...collectFromRules(segmentRulesWatch as unknown as FeatureRule[])
    ]);
  }, [feature.rules, segmentRulesWatch]);

  const { userSegments: allSegments } = useUserSegmentsLoader({
    environmentId: currentEnvironment.id,
    selectedSegmentIds: referencedSegmentIds
  });

  const operatorOptions = useMemo(
    () => [...conditionerCompareOptions, ...conditionerDateOptions],
    [conditionerCompareOptions, conditionerDateOptions]
  );

  const createScheduleMutation = useCreateScheduledFlagChange();

  const hasPrerequisiteFlags = activeFeatures.filter(item =>
    item.prerequisites.find(p => p.featureId === feature.id)
  );

  const isDisableAddPrerequisite = useMemo(() => {
    if (!features?.length) return true;
    const filterFeatures = activeFeatures.filter(f => f.id !== feature.id);
    const featuresSelected = prerequisitesWatch.map(
      (item: PrerequisiteSchema) => item.featureId
    );

    return (
      !filterFeatures.filter(f => !featuresSelected.includes(f.id))?.length ||
      filterFeatures?.length === prerequisitesWatch?.length
    );
  }, [prerequisitesWatch, activeFeatures, feature]);

  const {
    fields: prerequisites,
    append: prerequisiteAppend,
    remove: prerequisiteRemove
  } = useFieldArray({
    control,
    name: 'prerequisites'
  });

  const { fields: individualRules, append: individualAppend } = useFieldArray({
    control,
    name: 'individualRules'
  });

  const {
    fields: segmentRules,
    insert: segmentRulesInsert,
    remove: segmentRulesRemove,
    swap: segmentRulesSwap,
    replace: segmentRulesReplace,
    move: segmentRulesMove
  } = useFieldArray({
    control,
    name: 'segmentRules',
    keyName: 'segmentId'
  });

  const onAddRule = useCallback(
    (rule: RuleCategory, index?: number) => {
      if (rule === RuleCategory.PREREQUISITE) {
        return prerequisiteAppend(cloneDeep(initialPrerequisite));
      }
      if (rule === RuleCategory.INDIVIDUAL) {
        return individualAppend(
          feature.variations.map(item => ({
            variationId: item.id,
            name: item.name,
            users: []
          }))
        );
      }
      const segmentIndex = isNotEmpty(index)
        ? index
        : segmentRulesWatch.length + 1;
      const newSegmentRule = getDefaultRule(feature);
      segmentRulesInsert(segmentIndex!, newSegmentRule);
      setTrackedFeature(prev => ({
        ...prev,
        rules: [
          ...prev.rules.slice(0, segmentIndex),
          cloneDeep(newSegmentRule),
          ...prev.rules.slice(segmentIndex)
        ]
      }));
      return;
    },
    [feature, segmentRulesWatch]
  );

  const handleCheckSegmentEditing = useCallback(
    (index: number) => {
      const currentRule = trackedFeature.rules[index] as FeatureRule;

      const matchedRuleIndex = feature.rules.findIndex(
        r => r.id === currentRule?.id
      );
      if (matchedRuleIndex < 0) return true;
      const { ...originSegmentRules } = handleCreateDefaultValues(
        cloneDeep(feature)
      );
      const segmentRulesDefault = {
        clauses: originSegmentRules.segmentRules
          ? originSegmentRules.segmentRules[matchedRuleIndex]?.clauses
          : [],
        strategy: originSegmentRules.segmentRules
          ? originSegmentRules.segmentRules[matchedRuleIndex]?.strategy
          : {}
      } as FeatureRule;
      const segmentRuleChange = {
        clauses: segmentRulesWatch[index].clauses,
        strategy: segmentRulesWatch[index].strategy
      } as FeatureRule;
      return (
        !isEqual(
          handleGetStrategy(feature.rules[matchedRuleIndex].strategy, 1),
          handleGetStrategy(segmentRulesWatch[index].strategy)
        ) || !isEqual(segmentRuleChange.clauses, segmentRulesDefault.clauses)
      );
    },
    [feature.rules, trackedFeature.rules, segmentRulesWatch, feature]
  );

  const checkEditRule = useCallback(
    (type: RuleCategory, index?: number): boolean => {
      switch (type) {
        case RuleCategory.CUSTOM:
          if (isNil(index)) return false;
          return (
            handleCheckSegmentEditing(index) ||
            (feature.rules.some(r => r.id === segmentRulesWatch[index]?.id) &&
              hasRulePositionChanged(
                segmentRulesWatch[index]?.id,
                feature,
                trackedFeature
              ))
          );

        case RuleCategory.PREREQUISITE:
          return checkFieldDirty(
            dirtyFields.prerequisites as unknown as { [key: string]: boolean }
          );

        case RuleCategory.INDIVIDUAL:
          return checkFieldDirty(
            dirtyFields.individualRules as unknown as {
              [key: string]: boolean;
            }
          );

        case RuleCategory.DEFAULT:
          return checkFieldDirty(
            dirtyFields.defaultRule as unknown as { [key: string]: boolean }
          );

        default:
          return false;
      }
    },
    [
      segmentRulesWatch,
      individualRules,
      prerequisitesWatch,
      dirtyFields,
      feature,
      watch
    ]
  );

  const handleSegmentRuleRemove = (segmentIndex: number) => {
    segmentRulesRemove(segmentIndex);
    setTrackedFeature(prev => ({
      ...prev,
      rules: prev.rules.filter((_, index) => index !== segmentIndex)
    }));
  };

  const handleSwapSegmentRule = useCallback(
    (indexA: number, indexB: number) => {
      segmentRulesSwap(indexA, indexB);
      const featureRuleSwap = handleSwapRuleFeature(
        trackedFeature,
        indexA,
        indexB
      );
      setTrackedFeature(featureRuleSwap);
    },
    [trackedFeature]
  );

  const handleMoveSegmentRule = useCallback(
    (fromIndex: number, toIndex: number) => {
      segmentRulesMove(fromIndex, toIndex);
      setTrackedFeature(prev => {
        const newRules = [...prev.rules];
        const [moved] = newRules.splice(fromIndex, 1);
        newRules.splice(toIndex, 0, moved);
        return { ...prev, rules: newRules };
      });
    },
    [segmentRulesMove]
  );

  const buildSchedulePayload = useCallback(
    (
      values: TargetingSchema,
      resetSampling?: boolean
    ): ScheduledChangePayload => {
      const {
        enabled,
        individualRules,
        segmentRules,
        prerequisites,
        defaultRule,
        offVariation
      } = values;

      const { rules, targets, prerequisites: featurePrerequisites } = feature;

      const payload: ScheduledChangePayload = {};

      if (dirtyFields.enabled) {
        payload.enabled = enabled;
      }

      const ruleChanges = handleCheckSegmentRules(rules, segmentRules);
      if (ruleChanges.length > 0) {
        payload.ruleChanges = ruleChanges;
      }

      const ruleOrder = computeRuleOrder(rules, segmentRules);
      if (ruleOrder) {
        payload.orderedRuleIds = ruleOrder;
      }

      const targetChanges = handleCheckIndividualRules(
        targets,
        individualRules
      );
      if (targetChanges.length > 0) {
        payload.targetChanges = targetChanges;
      }

      const prerequisiteChanges = handleCheckPrerequisites(
        featurePrerequisites,
        prerequisites
      );
      if (prerequisiteChanges.length > 0) {
        payload.prerequisiteChanges = prerequisiteChanges;
      }

      if (dirtyFields.defaultRule) {
        payload.defaultStrategy = handleGetDefaultRuleStrategy(defaultRule);
      }

      if (dirtyFields.offVariation) {
        payload.offVariation = offVariation;
      }

      if (resetSampling) {
        payload.resetSamplingSeed = true;
      }

      return payload;
    },
    [feature, dirtyFields]
  );
  const handleSegmentRuleDeleted = () => {
    return handleCheckRuleDeleted(
      segmentRulesWatch as unknown as FeatureRule[],
      feature.rules,
      features,
      allSegments,
      situationOptions,
      operatorOptions,
      feature.variations,
      t
    );
  };

  const handleSegmentRuleReorder = (): DiscardChangesStateData | null => {
    const hasPositionChange = segmentRulesWatch.some(
      r =>
        feature.rules.some(orig => orig.id === r.id) &&
        hasRulePositionChanged(r.id, feature, trackedFeature)
    );
    if (!hasPositionChange) return null;
    const formatCurrentRules = normalizeSegmentRules(
      trackedFeature.rules,
      segmentRulesWatch
    );
    const cloneTracked = { ...trackedFeature, rules: formatCurrentRules };
    const labelRuleOrders = getFeatureRuleLabels(
      feature,
      cloneTracked as Feature,
      features,
      allSegments,
      situationOptions,
      operatorOptions,
      t,
      feature.variations
    );
    return {
      label: '',
      labelType: 'REORDER',
      changeType: 'reorder',
      variationIndex: 0,
      ruleOrders: labelRuleOrders
    };
  };

  const handleSegmentRuleChangeDiscard = (index: number, isAction: boolean) => {
    const ruleId = segmentRulesWatch[index]?.id;
    const preRules = feature.rules.find(r => r.id === ruleId) || null;
    const { changes, action } = handleCheckSegmentRulesDiscardChanges(
      preRules || null,
      allSegments,
      segmentRulesWatch[index] as unknown as FeatureRule,
      situationOptions,
      features,
      operatorOptions,
      feature.variations,
      t
    );
    if (action && isAction) {
      setActionRuleSegment(action);
    }
    return changes;
  };

  const handleDiscardChanges = useCallback(
    (type: DiscardChangesType, index?: number) => {
      setRuleDiscardChange(type);
      const { prerequisites, individualRules, segmentRules, defaultRule } =
        getValues();
      let discardData: DiscardChangesStateData[] | null = null;

      if (type === DiscardChangesType.PREREQUISITE) {
        discardData = handleCheckPrerequisiteDiscardChanges(
          prerequisites as PrerequisiteSchema[],
          feature,
          activeFeatures
        );
      }

      if (type === DiscardChangesType.INDIVIDUAL) {
        discardData = handleCheckIndividualDiscardChanges(
          feature,
          individualRules as IndividualRuleItem[]
        );
      }

      if (type === DiscardChangesType.CUSTOM && !isNil(index)) {
        if (segmentRules) {
          discardData = handleSegmentRuleChangeDiscard(index, true);

          const ruleId = trackedFeature.rules[index]?.id;
          const isExistingRule = feature.rules.some(r => r.id === ruleId);
          const isChangePosition =
            isExistingRule &&
            hasRulePositionChanged(ruleId, feature, trackedFeature);
          if (isChangePosition) {
            setReorderRule(true);
            const formatCurrentRules = normalizeSegmentRules(
              trackedFeature.rules,
              segmentRules
            );
            const cloneFeatureRef = {
              ...trackedFeature,
              rules: formatCurrentRules
            };

            const labelRuleOrders = getFeatureRuleLabels(
              feature,
              cloneFeatureRef as Feature,
              features,
              allSegments,
              situationOptions,
              operatorOptions,
              t,
              feature.variations
            );

            discardData = discardData ?? [];
            discardData.push({
              label: '',
              labelType: 'REORDER',
              changeType: 'reorder',
              variationIndex: 0,
              ruleOrders: labelRuleOrders
            });
          }
        }
      }

      if (type === DiscardChangesType.DEFAULT) {
        discardData = checkDefaultRuleDiscardChanges(
          feature.defaultStrategy,
          defaultRule as FeatureRuleStrategy,
          feature.variations
        );
      }

      if (isEmpty(discardData)) return onDiscardChanges(type);
      setDiscardChangesState({
        type,
        isOpen: true,
        data: discardData!,
        ruleIndex: index
      });
    },
    [activeFeatures, feature, segmentRulesWatch, trackedFeature]
  );

  const handleOnCloseDiscardModal = useCallback(() => {
    setReorderRule(false);
    setDiscardChangesState({
      type: undefined,
      isOpen: false,
      data: []
    });
  }, []);

  const onDiscardChanges = useCallback(
    (type: DiscardChangesType, index?: number) => {
      if (type === DiscardChangesType.PREREQUISITE) {
        resetField('prerequisites');
      }

      if (type === DiscardChangesType.INDIVIDUAL) {
        resetField('individualRules');
      }

      if (type === DiscardChangesType.CUSTOM && typeof index === 'number') {
        setActionRuleSegment(undefined);
        setReorderRule(false);
        const currentRule = trackedFeature.rules[index] as FeatureRule;

        const matchedRuleIndex = feature.rules.findIndex(
          r => r.id === currentRule.id
        );

        if (matchedRuleIndex !== -1) {
          const resetSegmentRules = form.formState.defaultValues?.segmentRules;
          const resetSwap = resetSegmentRules?.find(
            r => r?.id === currentRule.id
          );

          const isPositionChanged = hasRulePositionChanged(
            currentRule.id,
            feature,
            trackedFeature
          );

          if (isPositionChanged && resetSwap) {
            // Rule exists in original and position changed — restore position and content
            const formatCurrentRules = normalizeSegmentRules(
              trackedFeature.rules,
              segmentRulesWatch
            );

            const { reordered, resetIndex } = reorderWithReset(
              feature.rules,
              formatCurrentRules as FeatureRule[],
              currentRule.id,
              resetSwap as FeatureRule
            );

            // Build new tracked rules (IDs only, no form content)
            const reorderedTracked = reordered.map(r => ({
              ...trackedFeature.rules.find(tr => tr.id === r.id)!,
              ...r
            }));
            segmentRulesReplace(reordered);
            setTrackedFeature(prev => ({ ...prev, rules: reorderedTracked }));
            // Reset the moved rule's dirty state using its new position
            resetField(`segmentRules.${resetIndex}`, {
              defaultValue: resetSwap as FeatureRule,
              keepDirty: false
            });
            setTimeout(() => form.trigger('segmentRules'), 0);
          } else {
            // Rule exists in original, content changed only — reset content
            const resetSegmentRule =
              form.formState.defaultValues?.segmentRules?.[matchedRuleIndex];
            setValue(`segmentRules.${index}`, resetSegmentRule as FeatureRule, {
              shouldDirty: false,
              shouldValidate: true
            });
          }
        } else {
          // New rule — remove it
          segmentRulesRemove(index);
          setTrackedFeature(() => ({
            ...trackedFeature,
            rules: trackedFeature.rules.filter((_, i) => i !== index)
          }));
        }
      }

      if (type === DiscardChangesType.DEFAULT) {
        resetField('defaultRule');
      }
      handleOnCloseDiscardModal();
    },
    [feature, trackedFeature, segmentRulesWatch]
  );

  const onSubmit = useCallback(
    async (
      values: TargetingSchema,
      additionalValues?: ConfirmRequiredValues
    ) => {
      const refreshBlocksSave = flagRefreshBlocksSave(
        flagRefreshRef.current,
        refreshedVersionRef.current,
        loadedVersion
      );
      if (editable && !flagChanged && !flagRefreshing && !refreshBlocksSave) {
        try {
          const {
            enabled,
            individualRules,
            segmentRules,
            prerequisites,
            defaultRule,
            offVariation
          } = values;

          const { comment, resetSampling, scheduleType, scheduleAt } =
            additionalValues || {};

          const {
            id,
            rules,
            targets,
            prerequisites: featurePrerequisites
          } = feature;

          const isScheduleUpdate = scheduleType === SCHEDULE_TYPE_SCHEDULE;

          if (isScheduleUpdate) {
            const payload = buildSchedulePayload(values, resetSampling);
            const resp = await createScheduleMutation.mutateAsync({
              environmentId: currentEnvironment.id,
              featureId: feature.id,
              scheduledAt: scheduleAt as string,
              payload,
              comment
            });
            if (resp) {
              notify({
                message: t('form:feature-flags.schedule-configured', {
                  name: feature.name
                })
              });
              reset(handleCreateDefaultValues(feature));
              onCloseConfirmModal();
            }
          } else {
            const resp = await featureUpdater({
              id,
              environmentId: currentEnvironment.id,
              enabled,
              defaultStrategy: handleGetDefaultRuleStrategy(defaultRule),
              ruleChanges: handleCheckSegmentRules(rules, segmentRules),
              orderedRuleIds: computeRuleOrder(rules, segmentRules) ?? [],
              targetChanges: handleCheckIndividualRules(
                targets,
                individualRules
              ),
              prerequisiteChanges: handleCheckPrerequisites(
                featurePrerequisites,
                prerequisites
              ),
              comment,
              resetSamplingSeed: resetSampling,
              offVariation
            });
            if (resp) {
              notify({
                message: t('message:collection-action-success', {
                  collection: t('source-type.feature-flag'),
                  action: t('updated')
                })
              });
              const updatedFeature = resp.feature;
              updateFeatureCache(
                queryClient,
                { id: feature.id, environmentId: currentEnvironment.id },
                updatedFeature
              );
              reset(handleCreateDefaultValues(updatedFeature));
              setTrackedFeature(cloneDeep(updatedFeature));
              setLoadedVersion(updatedFeature.version);
              onCloseConfirmModal();
            }
          }
        } catch (error) {
          errorNotify(error);
        }
      }
    },
    [
      feature,
      currentEnvironment,
      editable,
      flagChanged,
      flagRefreshing,
      loadedVersion,
      buildSchedulePayload
    ]
  );

  return (
    <PageLayout.Content className="p-6 pt-0 gap-y-6 min-w-[900px]">
      <FormProvider {...form}>
        <Form
          onSubmit={form.handleSubmit(values => onSubmit(values))}
          className="flex flex-col w-full"
        >
          {(SCHEDULED_FLAG_CHANGES_ENABLED ||
            hasPrerequisiteFlags?.length > 0) && (
            <div className="flex flex-col w-full gap-y-4 mb-2">
              {SCHEDULED_FLAG_CHANGES_ENABLED && (
                <ScheduledChangesBanner
                  featureId={feature.id}
                  environmentId={currentEnvironment.id}
                />
              )}
              {hasPrerequisiteFlags?.length > 0 && (
                <PrerequisiteBanner
                  hasPrerequisiteFlags={hasPrerequisiteFlags}
                />
              )}
            </div>
          )}
          {flagChanged && (
            <InfoMessage
              className="mb-4"
              typeOfIcon="warning"
              isToggleable={false}
              title={t('form:targeting.flag-updated')}
              description={
                <span className="flex flex-col items-start gap-y-2">
                  {t('form:targeting.flag-updated-desc')}
                  <Button
                    type="button"
                    variant="secondary"
                    size="sm"
                    onClick={loadLatestFlag}
                  >
                    {t('form:targeting.load-latest')}
                  </Button>
                </span>
              }
            />
          )}
          {runningExperiments.length > 0 && (
            <InfoMessage
              className="mb-4"
              title={t('form:experiments.targeting-running')}
              description={t('form:experiments.targeting-running-desc')}
              linkElements={runningExperiments.map(item => (
                <li
                  key={item.id}
                  className="typo-para-small text-primary-500 underline w-fit max-w-full truncate"
                >
                  <Link
                    target="_blank"
                    rel="noopener noreferrer"
                    to={`/${currentEnvironment.urlCode}${PAGE_PATH_EXPERIMENTS}/${item.id}/results`}
                  >
                    {item.name}
                  </Link>
                </li>
              ))}
            />
          )}
          <EvaluationFlow muted={!enabledWatch}>
            <FlowStep kind="start" align="center">
              <AudienceTraffic />
            </FlowStep>
            <FlowStep kind={enabledWatch ? 'gate' : 'gate-off'} align="center">
              <FlagSwitch
                feature={feature}
                setIsShowRules={setIsShowRules}
                editable={editable}
              />
            </FlowStep>
            {isShowRules && (
              <>
                {prerequisites?.length > 0 && (
                  <FlowStep
                    kind="prerequisite"
                    stepLabel={FLOW_LABELS.required}
                    tone="muted"
                  >
                    <PrerequisiteRule
                      currentEnvironment={currentEnvironment}
                      isDisableAddPrerequisite={isDisableAddPrerequisite}
                      features={activeFeatures}
                      feature={feature}
                      prerequisites={prerequisites}
                      onRemovePrerequisite={prerequisiteRemove}
                      handleDiscardChanges={handleDiscardChanges}
                      handleCheckEdit={checkEditRule}
                      onAddPrerequisite={() =>
                        onAddRule(RuleCategory.PREREQUISITE)
                      }
                    />
                  </FlowStep>
                )}
                {(!prerequisitesWatch?.length || !individualRules?.length) && (
                  <FlowStep kind="add" align="center">
                    <AddRule
                      isDisableAddPrerequisite={prerequisitesWatch?.length > 0}
                      isDisableAddIndividualRules={individualRules?.length > 0}
                      isInsertSegmentRule={true}
                      indexInsertSegmentRule={0}
                      onAddRule={onAddRule}
                    />
                  </FlowStep>
                )}
                {individualRules?.length > 0 && (
                  <>
                    <FlowStep kind="individual" stepLabel={FLOW_LABELS.if}>
                      <IndividualRule
                        individualRules={individualRules}
                        handleDiscardChanges={handleDiscardChanges}
                        handleCheckEdit={checkEditRule}
                      />
                    </FlowStep>
                    <FlowStep kind="add" align="center">
                      <AddRule
                        isDisableAddPrerequisite={
                          prerequisitesWatch?.length > 0
                        }
                        isDisableAddIndividualRules={
                          individualRules?.length > 0
                        }
                        isInsertSegmentRule={true}
                        indexInsertSegmentRule={0}
                        onAddRule={onAddRule}
                      />
                    </FlowStep>
                  </>
                )}
                {segmentRules.length > 0 && (
                  <>
                    <TargetSegmentRule
                      feature={feature}
                      features={activeFeatures}
                      enrollmentExperiments={enrollmentExperiments}
                      segmentRules={segmentRules}
                      isDisableAddPrerequisite={prerequisitesWatch?.length > 0}
                      isDisableAddIndividualRules={individualRules?.length > 0}
                      onAddRule={onAddRule}
                      segmentRulesRemove={handleSegmentRuleRemove}
                      segmentRulesSwap={handleSwapSegmentRule}
                      segmentRulesMove={handleMoveSegmentRule}
                      handleDiscardChanges={handleDiscardChanges}
                      handleCheckEdit={checkEditRule}
                      hasIndividualRules={individualRules?.length > 0}
                    />
                    <FlowStep kind="add" align="center">
                      <AddRule
                        isDisableAddPrerequisite={
                          prerequisitesWatch?.length > 0
                        }
                        isDisableAddIndividualRules={
                          individualRules?.length > 0
                        }
                        isInsertSegmentRule={true}
                        indexInsertSegmentRule={segmentRulesWatch.length + 1}
                        onAddRule={onAddRule}
                      />
                    </FlowStep>
                  </>
                )}
              </>
            )}
            {isShowRules && (
              <FlowStep
                kind="default"
                stepLabel={FLOW_LABELS.otherwise}
                tone="muted"
              >
                <DefaultRule
                  editable={editable}
                  urlCode={currentEnvironment.urlCode}
                  feature={feature}
                  waitingRunningRollouts={waitingRunningRollouts}
                  enrollmentExperiments={enrollmentExperiments}
                  handleDiscardChanges={handleDiscardChanges}
                  handleCheckEdit={checkEditRule}
                />
              </FlowStep>
            )}
          </EvaluationFlow>
          {!enabledWatch && (
            <FlagOffDescription
              isShowRules={isShowRules}
              setIsShowRules={setIsShowRules}
            />
          )}
          <ButtonBar
            // The top divider line is only meaningful when the flag is OFF —
            // it separates the off-variation notice from the action buttons.
            // When the flag is ON, the spine already terminates at the default
            // rule and no extra divider is needed.
            className={enabledWatch ? 'border-t-0' : undefined}
            primaryButton={
              <Tooltip
                side="top"
                className="max-w-[320px]"
                content={t('form:targeting.tooltip.debugger')}
                trigger={
                  <Button
                    type="button"
                    variant={'secondary-2'}
                    className="size-12"
                    onClick={onOpenDebuggerModal}
                  >
                    <Icon icon={IconDebugger} color="gray-500" />
                  </Button>
                }
              />
            }
            secondaryButton={
              <DisabledButtonTooltip
                hidden={
                  editable &&
                  runningExperiments.length === 0 &&
                  !flagChanged &&
                  !flagRefreshing
                }
                {...(editable && runningExperiments.length > 0
                  ? { content: t('form:experiments.targeting-running-desc') }
                  : editable && flagChanged
                    ? { content: t('form:targeting.flag-updated-desc') }
                    : editable && flagRefreshing
                      ? { content: t('form:targeting.flag-refreshing') }
                      : {})}
                trigger={
                  <Button
                    type="button"
                    disabled={
                      !isDirty ||
                      !isValid ||
                      !editable ||
                      runningExperiments.length > 0 ||
                      flagChanged ||
                      flagRefreshing
                    }
                    onClick={onOpenConfirmModal}
                  >
                    {t('save-with-comment')}
                  </Button>
                }
              />
            }
          />
        </Form>
      </FormProvider>
      {isOpenConfirmModal && (
        <ConfirmationRequiredModal
          feature={feature}
          activeFeatures={activeFeatures}
          targetingRule={getValues()}
          isDisablingFlag={feature.enabled && !getValues().enabled}
          isOpen={isOpenConfirmModal}
          isShowScheduleSelect={SCHEDULED_FLAG_CHANGES_ENABLED}
          onSegmentRuleChannge={handleSegmentRuleChangeDiscard}
          onSegmentRuleDeleted={handleSegmentRuleDeleted}
          onSegmentRuleReorder={handleSegmentRuleReorder}
          onClose={onCloseConfirmModal}
          onSubmit={additionalValues =>
            form.handleSubmit(values => onSubmit(values, additionalValues))()
          }
        />
      )}
      {isOpenDebuggerModal && (
        <CreateDebuggerForm
          isOpen={isOpenDebuggerModal}
          feature={feature}
          evaluations={evaluations}
          debuggerForm={debuggerForm}
          onClose={onCloseDebuggerModal}
          setEvaluations={setEvaluations}
          setDebuggerForm={setDebuggerForm}
          onShowResults={onOpenResultsModal}
        />
      )}
      {isOpenResults && (
        <TargetingDebuggerResults
          isOpen={isOpenResults}
          features={activeFeatures}
          evaluations={evaluations}
          onClose={() => {
            setEvaluations([]);
            onCloseResultsModal();
            setDebuggerForm(null);
          }}
          onEditFields={() => {
            onCloseResultsModal();
            setEvaluations([]);
            onOpenDebuggerModal();
          }}
        />
      )}
      {discardChangesState.isOpen && (
        <DiscardChangeModal
          {...discardChangesState}
          actionSegmentRule={actionRuleSegment}
          ruleDiscardChange={ruleDiscardChange}
          reorderRule={reorderRule}
          onClose={handleOnCloseDiscardModal}
          onSubmit={onDiscardChanges}
        />
      )}
    </PageLayout.Content>
  );
};

export default TargetingPage;
