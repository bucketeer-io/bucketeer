import { describe, expect, it } from 'vitest';
import {
  Experiment,
  Goal,
  HoldoutGroup,
  HoldoutGroupFeature,
  HoldoutGroupStatus
} from '@types';
import {
  findExperimentHoldoutTarget,
  findHoldoutFlagTarget,
  findHoldoutGroupOfReason,
  findHoldoutGroupsMeasuringGoal,
  findHoldoutSegmentLock,
  getHoldoutFlagDisableWarning,
  getHoldoutGroupPhase,
  HOLDOUT_GROUP_ACTIVE_STATUSES,
  isFlagArchiveBlockedByHoldout,
  isFlagDisableConfirmationWaiting,
  isGoalInUseOnlyByHoldout,
  isHoldoutGroupActive,
  isVariationDeleteBlockedByHoldout
} from './indicators';

const STATUSES: HoldoutGroupStatus[] = [
  'WAITING',
  'RUNNING',
  'ANALYSIS',
  'STOPPED',
  'FORCE_STOPPED'
];

const START = 1_800_000_000;
const DAY = 86_400;
const STOP = START + 90 * DAY;
// What an experiment that has not been stopped carries as the time it was
// stopped.
const NOT_STOPPED = '9223372036854775807';

const target = (
  featureId: string,
  holdoutVariationId = `${featureId}-off`,
  overrides: Partial<HoldoutGroupFeature> = {}
): HoldoutGroupFeature => ({
  id: `target-${featureId}`,
  holdoutGroupId: 'group-1',
  featureId,
  environmentId: 'env-1',
  holdoutVariationId,
  addedAt: String(START - DAY),
  removedAt: '0',
  ...overrides
});

const group = (overrides: Partial<HoldoutGroup> = {}): HoldoutGroup => ({
  id: 'group-1',
  environmentId: 'env-1',
  name: 'Q1 program',
  description: '',
  assignmentType: 'HASH',
  samplingSeed: 'seed',
  bucketStart: 10,
  percentage: 5,
  segmentId: '',
  status: 'RUNNING',
  startAt: String(START),
  stopAt: String(STOP),
  startAnalysisAt: '0',
  analysisStartedAt: '0',
  stoppedAt: '0',
  goalIds: [],
  experimentId: '',
  analysisExperimentId: '',
  createdBy: 'admin@example.com',
  updatedBy: 'admin@example.com',
  createdAt: String(START - 7 * DAY),
  updatedAt: String(START - 7 * DAY),
  archived: false,
  deleted: false,
  features: [],
  ...overrides
});

describe('the groups that are waiting or serving', () => {
  it('are the ones the API protects the target flags of', () => {
    expect([...HOLDOUT_GROUP_ACTIVE_STATUSES].sort()).toEqual(
      ['ANALYSIS', 'RUNNING', 'WAITING'].sort()
    );
  });

  it.each(STATUSES)('tells whether a %s group is one of them', status => {
    const expected = ['WAITING', 'RUNNING', 'ANALYSIS'].includes(status);
    expect(isHoldoutGroupActive(group({ status }))).toBe(expected);
  });

  it('leaves out an archived and a deleted group', () => {
    expect(isHoldoutGroupActive(group({ archived: true }))).toBe(false);
    expect(isHoldoutGroupActive(group({ deleted: true }))).toBe(false);
  });

  it('tells a group that holds users out now from one that has not started', () => {
    expect(getHoldoutGroupPhase(group({ status: 'WAITING' }))).toBe('WAITING');
    expect(getHoldoutGroupPhase(group({ status: 'RUNNING' }))).toBe('SERVING');
    expect(getHoldoutGroupPhase(group({ status: 'ANALYSIS' }))).toBe('SERVING');
    expect(getHoldoutGroupPhase(group({ status: 'STOPPED' }))).toBeUndefined();
    expect(
      getHoldoutGroupPhase(group({ status: 'FORCE_STOPPED' }))
    ).toBeUndefined();
  });
});

describe('the holdout of a flag', () => {
  it('is none without groups or without a flag', () => {
    expect(findHoldoutFlagTarget(undefined, 'flag-1')).toBeUndefined();
    expect(findHoldoutFlagTarget([], 'flag-1')).toBeUndefined();
    expect(
      findHoldoutFlagTarget(
        [group({ features: [target('flag-1')] })],
        undefined
      )
    ).toBeUndefined();
  });

  it('is none for a flag no group targets', () => {
    expect(
      findHoldoutFlagTarget([group({ features: [target('flag-2')] })], 'flag-1')
    ).toBeUndefined();
  });

  it.each(STATUSES)('is found for a target of a %s group or not', status => {
    const found = findHoldoutFlagTarget(
      [group({ status, features: [target('flag-1', 'variation-off')] })],
      'flag-1'
    );
    if (status === 'STOPPED' || status === 'FORCE_STOPPED') {
      expect(found).toBeUndefined();
      return;
    }
    expect(found).toMatchObject({
      group: { id: 'group-1', name: 'Q1 program' },
      phase: status === 'WAITING' ? 'WAITING' : 'SERVING',
      holdoutVariationId: 'variation-off',
      addedAt: String(START - DAY)
    });
  });

  it('is the same for a HASH and a SEGMENT group', () => {
    for (const assignmentType of ['HASH', 'SEGMENT'] as const) {
      expect(
        findHoldoutFlagTarget(
          [
            group({
              assignmentType,
              segmentId: assignmentType === 'SEGMENT' ? 'segment-1' : '',
              features: [target('flag-1')]
            })
          ],
          'flag-1'
        )?.phase
      ).toBe('SERVING');
    }
  });

  it('leaves out a flag that was removed from the group', () => {
    expect(
      findHoldoutFlagTarget(
        [
          group({
            features: [target('flag-1', 'v', { removedAt: String(START) })]
          })
        ],
        'flag-1'
      )
    ).toBeUndefined();
  });

  it('leaves out an archived and a deleted group', () => {
    expect(
      findHoldoutFlagTarget(
        [
          group({ archived: true, features: [target('flag-1')] }),
          group({ deleted: true, features: [target('flag-1')] })
        ],
        'flag-1'
      )
    ).toBeUndefined();
  });

  it('prefers the serving group to one that has not started', () => {
    const groups = [
      group({
        id: 'group-next',
        status: 'WAITING',
        features: [target('flag-1', 'next')]
      }),
      group({ id: 'group-now', features: [target('flag-1', 'now')] })
    ];
    expect(findHoldoutFlagTarget(groups, 'flag-1')).toMatchObject({
      group: { id: 'group-now' },
      holdoutVariationId: 'now'
    });
  });
});

describe('what the holdout of a flag rules out', () => {
  const groups = (status: HoldoutGroupStatus) => [
    group({ status, features: [target('flag-1', 'variation-off')] })
  ];

  it.each(STATUSES)('archiving a target of a %s group', status => {
    // The API rejects the archive while the group is waiting or serving.
    expect(
      isFlagArchiveBlockedByHoldout(
        findHoldoutFlagTarget(groups(status), 'flag-1')
      )
    ).toBe(['WAITING', 'RUNNING', 'ANALYSIS'].includes(status));
  });

  it('does not offer the archive while a confirmation still reads the groups', () => {
    expect(isFlagArchiveBlockedByHoldout(undefined, true)).toBe(true);
    expect(isFlagArchiveBlockedByHoldout(undefined, false)).toBe(false);
  });

  it('does not rule out archiving another flag', () => {
    expect(
      isFlagArchiveBlockedByHoldout(
        findHoldoutFlagTarget(groups('RUNNING'), 'flag-2')
      )
    ).toBe(false);
  });

  it.each(STATUSES)('deleting the holdout variation of a %s group', status => {
    const flagTarget = findHoldoutFlagTarget(groups(status), 'flag-1');
    expect(isVariationDeleteBlockedByHoldout(flagTarget, 'variation-off')).toBe(
      ['WAITING', 'RUNNING', 'ANALYSIS'].includes(status)
    );
    // The other variations of the flag stay free.
    expect(isVariationDeleteBlockedByHoldout(flagTarget, 'variation-on')).toBe(
      false
    );
  });

  it('rules nothing out for a flag without a holdout', () => {
    expect(isFlagArchiveBlockedByHoldout(undefined)).toBe(false);
    expect(isVariationDeleteBlockedByHoldout(undefined, 'variation-off')).toBe(
      false
    );
  });
});

describe('the warning when a flag is turned off', () => {
  const targetOf = (status: HoldoutGroupStatus) =>
    findHoldoutFlagTarget(
      [group({ status, features: [target('flag-1')] })],
      'flag-1'
    );

  it('says the held-out users keep the holdout variation while the group serves', () => {
    for (const status of ['RUNNING', 'ANALYSIS'] as const) {
      expect(
        getHoldoutFlagDisableWarning({
          isDisabling: true,
          target: targetOf(status)
        })
      ).toBe('SERVING');
    }
  });

  it('says they get it from the start of a group that has not started', () => {
    expect(
      getHoldoutFlagDisableWarning({
        isDisabling: true,
        target: targetOf('WAITING')
      })
    ).toBe('WAITING');
  });

  it('is not shown when the change does not turn the flag off', () => {
    expect(
      getHoldoutFlagDisableWarning({
        isDisabling: false,
        target: targetOf('RUNNING')
      })
    ).toBeUndefined();
  });

  it('is not shown for a flag without a holdout or of a stopped group', () => {
    expect(
      getHoldoutFlagDisableWarning({ isDisabling: true, target: undefined })
    ).toBeUndefined();
    for (const status of ['STOPPED', 'FORCE_STOPPED'] as const) {
      expect(
        getHoldoutFlagDisableWarning({
          isDisabling: true,
          target: targetOf(status)
        })
      ).toBeUndefined();
    }
  });

  it('says that the groups could not be read when they could not', () => {
    expect(
      getHoldoutFlagDisableWarning({
        isDisabling: true,
        target: undefined,
        hasReadFailed: true
      })
    ).toBe('UNKNOWN');
    // A change that does not turn the flag off has nothing to say.
    expect(
      getHoldoutFlagDisableWarning({
        isDisabling: false,
        target: undefined,
        hasReadFailed: true
      })
    ).toBeUndefined();
  });

  it('holds the confirmation back until the groups are read', () => {
    expect(
      isFlagDisableConfirmationWaiting({ isDisabling: true, isChecking: true })
    ).toBe(true);
    // A read that has ended, with the groups or without, holds nothing back:
    // the API accepts the change either way.
    expect(
      isFlagDisableConfirmationWaiting({
        isDisabling: true,
        isChecking: false
      })
    ).toBe(false);
  });

  it('does not hold back a change that does not turn the flag off', () => {
    expect(
      isFlagDisableConfirmationWaiting({
        isDisabling: false,
        isChecking: true
      })
    ).toBe(false);
  });
});

describe('the lock of a segment', () => {
  const segmentGroup = (overrides: Partial<HoldoutGroup> = {}) =>
    group({ assignmentType: 'SEGMENT', segmentId: 'segment-1', ...overrides });

  it.each(STATUSES)('is held by a %s group or not', status => {
    // The API locks the segment only while the group serves.
    const locked = findHoldoutSegmentLock(
      [segmentGroup({ status })],
      'segment-1'
    );
    expect(!!locked).toBe(status === 'RUNNING' || status === 'ANALYSIS');
  });

  it('names the group', () => {
    expect(findHoldoutSegmentLock([segmentGroup()], 'segment-1')).toMatchObject(
      { id: 'group-1', name: 'Q1 program' }
    );
  });

  it('compares the segment IDs without regard to case, as the API does', () => {
    expect(
      findHoldoutSegmentLock(
        [segmentGroup({ segmentId: 'SEGMENT-1' })],
        'segment-1'
      )
    ).toBeDefined();
  });

  it('is not held on another segment', () => {
    expect(
      findHoldoutSegmentLock([segmentGroup()], 'segment-2')
    ).toBeUndefined();
  });

  it('is not held by a HASH group', () => {
    expect(
      findHoldoutSegmentLock([group({ segmentId: '' })], '')
    ).toBeUndefined();
    expect(
      findHoldoutSegmentLock(
        [group({ assignmentType: 'HASH', segmentId: 'segment-1' })],
        'segment-1'
      )
    ).toBeUndefined();
  });

  it('is not held without groups', () => {
    expect(findHoldoutSegmentLock(undefined, 'segment-1')).toBeUndefined();
    expect(findHoldoutSegmentLock([], 'segment-1')).toBeUndefined();
  });
});

describe('the groups that measure a goal', () => {
  const goal = (overrides: Partial<Goal> = {}): Goal => ({
    id: 'goal-1',
    name: 'Purchase',
    description: '',
    deleted: false,
    createdAt: '0',
    updatedAt: '0',
    isInUseStatus: true,
    archived: false,
    connectionType: 'EXPERIMENT',
    experiments: [],
    autoOpsRules: [],
    ...overrides
  });

  const measured = (overrides: Partial<HoldoutGroup> = {}) =>
    group({ goalIds: ['goal-1'], experimentId: 'experiment-1', ...overrides });

  it.each(STATUSES)('include a %s group', status => {
    // The internal experiments stay after the group has stopped, so the
    // goal stays in use.
    expect(
      findHoldoutGroupsMeasuringGoal([measured({ status })], 'goal-1')
    ).toHaveLength(1);
  });

  it('include an archived group and leave out a deleted one', () => {
    expect(
      findHoldoutGroupsMeasuringGoal(
        [
          measured({ id: 'archived', status: 'STOPPED', archived: true }),
          measured({ id: 'deleted', status: 'WAITING', deleted: true })
        ],
        'goal-1'
      ).map(g => g.id)
    ).toEqual(['archived']);
  });

  it('leave out a group that measures other goals', () => {
    expect(
      findHoldoutGroupsMeasuringGoal(
        [measured({ goalIds: ['goal-2'] })],
        'goal-1'
      )
    ).toEqual([]);
  });

  it('never include a group without goals', () => {
    const groups = [
      group({ status: 'RUNNING', features: [target('flag-1')] }),
      group({ status: 'WAITING' }),
      group({ status: 'STOPPED' })
    ];
    expect(findHoldoutGroupsMeasuringGoal(groups, 'goal-1')).toEqual([]);
    expect(isGoalInUseOnlyByHoldout(goal(), [])).toBe(false);
  });

  it('are none without groups or without a goal', () => {
    expect(findHoldoutGroupsMeasuringGoal(undefined, 'goal-1')).toEqual([]);
    expect(findHoldoutGroupsMeasuringGoal([measured()], undefined)).toEqual([]);
  });

  it('explain a goal that is in use with an empty experiment list', () => {
    expect(isGoalInUseOnlyByHoldout(goal(), [measured()])).toBe(true);
    expect(
      isGoalInUseOnlyByHoldout(goal(), [
        measured({ experimentId: '', analysisExperimentId: 'experiment-2' })
      ])
    ).toBe(true);
  });

  it('do not explain a goal that is not in use', () => {
    expect(
      isGoalInUseOnlyByHoldout(goal({ isInUseStatus: false }), [measured()])
    ).toBe(false);
  });

  it('do not explain it before the group has internal experiments', () => {
    // A group with goals creates its internal experiments when it starts.
    expect(
      isGoalInUseOnlyByHoldout(goal(), [
        measured({ status: 'WAITING', experimentId: '' })
      ])
    ).toBe(false);
  });

  it('are not the only use of a goal with an experiment or an operation', () => {
    expect(
      isGoalInUseOnlyByHoldout(
        goal({
          experiments: [
            {
              id: 'experiment-9',
              name: 'Checkout',
              featureId: 'flag-1',
              featureName: 'Flag 1',
              status: 'RUNNING'
            }
          ]
        }),
        [measured()]
      )
    ).toBe(false);
    expect(
      isGoalInUseOnlyByHoldout(
        goal({
          connectionType: 'OPERATION',
          autoOpsRules: [
            {
              id: 'rule-1',
              featureId: 'flag-1',
              featureName: 'Flag 1',
              autoOpsStatus: 'RUNNING'
            }
          ]
        }),
        [measured()]
      )
    ).toBe(false);
  });
});

describe('the holdout of an experiment', () => {
  const experiment = (
    overrides: Partial<Experiment> = {}
  ): Pick<
    Experiment,
    'featureId' | 'kind' | 'startAt' | 'stopAt' | 'stoppedAt'
  > => ({
    featureId: 'flag-1',
    kind: 'KIND_EXPERIMENT',
    startAt: String(START + 10 * DAY),
    stopAt: String(START + 20 * DAY),
    stoppedAt: NOT_STOPPED,
    ...overrides
  });

  const groups = (overrides: Partial<HoldoutGroup> = {}) => [
    group({ features: [target('flag-1')], ...overrides })
  ];

  it('is the group that holds users out of the flag while it runs', () => {
    expect(findExperimentHoldoutTarget(experiment(), groups())).toMatchObject({
      group: { id: 'group-1' },
      phase: 'SERVING'
    });
    expect(
      findExperimentHoldoutTarget(experiment(), groups({ status: 'ANALYSIS' }))
        ?.phase
    ).toBe('SERVING');
  });

  it('is none for an experiment on another flag', () => {
    expect(
      findExperimentHoldoutTarget(experiment({ featureId: 'flag-2' }), groups())
    ).toBeUndefined();
  });

  it('is none without groups', () => {
    expect(
      findExperimentHoldoutTarget(experiment(), undefined)
    ).toBeUndefined();
    expect(findExperimentHoldoutTarget(experiment(), [])).toBeUndefined();
  });

  it('is none for a group that has stopped', () => {
    for (const status of ['STOPPED', 'FORCE_STOPPED'] as const) {
      expect(
        findExperimentHoldoutTarget(experiment(), groups({ status }))
      ).toBeUndefined();
    }
  });

  it('is the group that starts before the experiment ends', () => {
    expect(
      findExperimentHoldoutTarget(
        experiment({
          startAt: String(START - 5 * DAY),
          stopAt: String(START + 5 * DAY)
        }),
        groups({ status: 'WAITING' })
      )?.phase
    ).toBe('WAITING');
  });

  it('is none for an experiment that ends before the group starts', () => {
    expect(
      findExperimentHoldoutTarget(
        experiment({
          startAt: String(START - 20 * DAY),
          stopAt: String(START - 10 * DAY)
        }),
        groups({ status: 'WAITING' })
      )
    ).toBeUndefined();
    // Ending at the very start of the group is before it.
    expect(
      findExperimentHoldoutTarget(
        experiment({
          startAt: String(START - 20 * DAY),
          stopAt: String(START)
        }),
        groups({ status: 'WAITING' })
      )
    ).toBeUndefined();
  });

  it('is none for an experiment that was stopped before the group starts', () => {
    expect(
      findExperimentHoldoutTarget(
        experiment({
          startAt: String(START - 20 * DAY),
          stopAt: String(START + 20 * DAY),
          stoppedAt: String(START - DAY)
        }),
        groups({ status: 'WAITING' })
      )
    ).toBeUndefined();
  });

  it('is none for an experiment that was stopped before it started', () => {
    // Stopped while it was waiting: it ran at no time, although the group
    // holds users out before and after both of its times.
    expect(
      findExperimentHoldoutTarget(
        experiment({
          startAt: String(START + 10 * DAY),
          stopAt: String(START + 20 * DAY),
          stoppedAt: String(START + 5 * DAY)
        }),
        groups()
      )
    ).toBeUndefined();
    // Stopped at the very time it was to start.
    expect(
      findExperimentHoldoutTarget(
        experiment({
          startAt: String(START + 10 * DAY),
          stoppedAt: String(START + 10 * DAY)
        }),
        groups()
      )
    ).toBeUndefined();
  });

  it('is none for an experiment that starts when the group has stopped', () => {
    expect(
      findExperimentHoldoutTarget(
        experiment({
          startAt: String(STOP),
          stopAt: String(STOP + 10 * DAY)
        }),
        groups()
      )
    ).toBeUndefined();
  });

  it('is none for an experiment that ended before the flag was added', () => {
    const added = START + 30 * DAY;
    const withLateTarget = [
      group({ features: [target('flag-1', 'v', { addedAt: String(added) })] })
    ];
    expect(
      findExperimentHoldoutTarget(experiment(), withLateTarget)
    ).toBeUndefined();
    expect(
      findExperimentHoldoutTarget(
        experiment({ stopAt: String(added + DAY) }),
        withLateTarget
      )
    ).toBeDefined();
  });

  it('is none for an internal experiment of a group', () => {
    expect(
      findExperimentHoldoutTarget(
        experiment({ kind: 'HOLDOUT', featureId: 'group-1' }),
        [group({ id: 'group-1', features: [target('group-1')] })]
      )
    ).toBeUndefined();
  });
});

describe('the group of an evaluation reason', () => {
  const groups = [group({ id: 'group-1' }), group({ id: 'group-2' })];

  it('is the group a HOLDOUT reason names', () => {
    expect(
      findHoldoutGroupOfReason(
        { type: 'HOLDOUT', holdoutGroupId: 'group-2' },
        groups
      )?.id
    ).toBe('group-2');
  });

  it('is none for another reason', () => {
    for (const type of ['DEFAULT', 'RULE', 'TARGET', 'OFF_VARIATION']) {
      expect(
        findHoldoutGroupOfReason({ type, holdoutGroupId: 'group-1' }, groups)
      ).toBeUndefined();
    }
  });

  it('is none when the reason names no group or one that is not listed', () => {
    expect(
      findHoldoutGroupOfReason({ type: 'HOLDOUT' }, groups)
    ).toBeUndefined();
    expect(
      findHoldoutGroupOfReason(
        { type: 'HOLDOUT', holdoutGroupId: 'group-3' },
        groups
      )
    ).toBeUndefined();
    expect(
      findHoldoutGroupOfReason(
        { type: 'HOLDOUT', holdoutGroupId: 'group-1' },
        undefined
      )
    ).toBeUndefined();
    expect(findHoldoutGroupOfReason(undefined, groups)).toBeUndefined();
  });
});
