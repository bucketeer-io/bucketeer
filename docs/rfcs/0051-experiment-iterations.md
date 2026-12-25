# Experiment Iterations

This RFC describes **iterations**: splitting one experiment into consecutive runs, so a user can change the flag between runs and keep all results on the same experiment.

**Issue**: [https://github.com/bucketeer-io/bucketeer/issues/3112](https://github.com/bucketeer-io/bucketeer/issues/3112)

## 1. Background

A flag can't be updated while its experiment is `WAITING` or `RUNNING` (`validateFeatureStatus` in `pkg/feature/api`), and a stopped experiment can't be restarted. To change the flag, the user stops the experiment and creates a new one, so related results end up split across several experiments.

An experiment can also be bound to one strategy of its flag (`Experiment.enrollment`: the rule ID, plus the sampling seed and rollout strategy copied when the experiment is created). It then counts only the users that strategy enrolled. The copy stays valid because the flag can't change while the experiment counts users.

This RFC keeps flag updates blocked while an iteration is running. The flag can be updated only between iterations (§4.3).

## 2. Goals / Non-Goals

**Goals**

- An experiment has one or more iterations. Each one pins a flag version, a period and a snapshot of the flag's serving settings.
- Flow: **stop** the current iteration → update the flag → **start** the next iteration. The next iteration never starts automatically.
- Results are computed and stored per iteration, never pooled.
- When starting an iteration, the user chooses whether to keep or re-randomize assignments.
- Each iteration chooses its audience: one rule of the flag (`enrollment`), or every user of the flag.
- Existing experiments keep showing their results, unchanged.
- MySQL, PostgreSQL and BigQuery data warehouses keep working with **no event schema change** and **no SDK change**.

**Non-Goals**

- Allowing flag updates while an iteration runs, or starting an iteration automatically on certain flag changes.
- Pooling results across iterations.
- Iterations for holdout experiments (`Kind = HOLDOUT`).

## 3. Design Overview

Because the flag stays locked while an iteration runs, **each running iteration maps to exactly one flag version**. Today's event linking (`feature_id` + `feature_version`) and counting (`feature_version` + time window) therefore keep working, scoped by the iteration's version and period instead of the experiment's.

| # | Question | Decision |
|---|---|---|
| 1 | What is an iteration? | A row in a new `experiment_iteration` table: sequence number, flag version, period, snapshot of the flag's serving settings (§4.1). |
| 2 | Experiment status | Unchanged (`WAITING`/`RUNNING`/`STOPPED`/`FORCE_STOPPED`). A `RUNNING` experiment is **paused** while its latest iteration is stopped (§4.2). |
| 3 | Flag lock | Flag updates are blocked while the experiment is `WAITING` or an iteration is running. Allowed while paused (§4.3). |
| 4 | Event linking | Subscriber matches an event to any of the experiment's iterations by flag version (§4.4). |
| 5 | Result storage | One `experiment_result` row per iteration (§4.5). |
| 6 | Assignments | `reset_sampling_seed` option on start (§4.6). |
| 7 | Enrollment | Chosen at the start of each iteration: one rule of the flag, or every user (§4.7). |
| 8 | Existing experiments | Backfilled as iteration 1, with the iteration ID equal to the experiment ID, so existing result rows need no change (§4.8). |

## 4. Design Details

### 4.1 Data model

New table `experiment_iteration`, in `migration/mysql/` and `migration/postgres/`:

| Column | Type | Notes |
|---|---|---|
| `id` | VARCHAR(255) | UUID; iteration 1 of an existing experiment uses the experiment ID (§4.8) |
| `experiment_id`, `environment_id` | VARCHAR(255) | FK to `experiment` |
| `sequence` | INT | 1, 2, 3…; unique per experiment |
| `feature_version` | INT | flag version when the iteration started |
| `feature_snapshot` | JSON | variations, rules, default strategy and sampling seed when the iteration started; used for per-iteration SRM and the "changes from previous iteration" view |
| `enrollment` | JSON | NULL when the iteration counts every user of the flag. Otherwise the iteration's rule ID with the sampling seed and rollout strategy when the iteration started (§4.7) |
| `reset_sampling_seed` | BOOL | whether the seed was reset when this iteration started |
| `status` | INT | `0=WAITING`, `1=RUNNING`, `2=STOPPED`, `3=FORCE_STOPPED`, same as the experiment |
| `start_at`, `stopped_at` | BIGINT | epoch seconds; `stopped_at = 0` while running |
| `stop_at` | BIGINT | epoch seconds; when the iteration stops automatically. Defaults to the experiment's `stop_at` and can't be later than it |
| `created_by`, `created_at`, `updated_at` | | standard columns |

Proto: new `ExperimentIteration` message. `Experiment` gains `repeated ExperimentIteration iterations` (field 23), filled on reads. `Experiment.feature_version` and `Experiment.enrollment` keep meaning "of the current iteration".

Invariants: every experiment has at least one iteration; at most one iteration is `WAITING` or `RUNNING`; iteration periods of one experiment never overlap.

### 4.2 Lifecycle

```mermaid
stateDiagram-v2
    [*] --> Waiting: create experiment
    Waiting --> Running: start experiment
    Running --> Paused: stop iteration / iteration stop_at reached
    Paused --> Running: start next iteration
    Running --> Stopped: stop experiment / experiment stop_at reached
    Paused --> Stopped: stop experiment / experiment stop_at reached
    Stopped --> [*]

    Waiting: Waiting<br/>experiment WAITING<br/>iteration 1 WAITING
    Running: Running<br/>experiment RUNNING<br/>iteration N RUNNING
    Paused: Paused<br/>experiment RUNNING<br/>iteration N FORCE_STOPPED<br/>flag can be updated
    Stopped: Stopped<br/>experiment STOPPED or FORCE_STOPPED<br/>last iteration stopped too
```

- Creating an experiment creates iteration 1 as `WAITING`, with the experiment's `start_at`. The flag is locked while the experiment waits, so the version and snapshot taken at creation are still valid at start.
- Experiment start (manual or scheduled) sets iteration 1 to `RUNNING`.
- **Stop iteration** sets the iteration to `FORCE_STOPPED`; the experiment stays `RUNNING`.
- When the iteration's `stop_at` is reached, it becomes `STOPPED` and the experiment is paused.
- When the experiment's `stop_at` is reached, the running iteration becomes `STOPPED`. When the user stops the experiment, it becomes `FORCE_STOPPED`.
- **Start iteration** is allowed only while paused. It snapshots the current flag version and settings into iteration N+1.
- Stopping the experiment stops its running iteration. A paused experiment can also be stopped.
- The experiment's `stop_at` still applies to the whole experiment.
- The batch job that stops experiments at `stop_at` also stops iterations at theirs.
- An iteration can be edited only while `WAITING`: changing the period of a `WAITING` experiment also updates iteration 1. A running or stopped iteration can't be edited.

New RPCs on `ExperimentService`:

| RPC | Request | Notes |
|---|---|---|
| `StopExperimentIteration` | `id`, `environment_id` | `id` is the iteration's; fails unless that iteration is running |
| `StartExperimentIteration` | `id`, `environment_id`, `reset_sampling_seed`, `stop_at`, `enrollment_target` | fails unless paused; `stop_at` defaults to the experiment's; unset `enrollment_target` counts every user, as in `CreateExperiment` (§4.7) |
| `ListExperimentIterations` | `id`, `environment_id` | ordered by `sequence` |

Each RPC writes an audit log entry for the experiment.

### 4.3 Flag lock

`validateFeatureStatus` changes from "experiment is `WAITING` or `RUNNING`" to "experiment is `WAITING`, or `RUNNING` with a running iteration". The same rule applies to the progressive rollout check in `pkg/autoops`. The error message says the flag is used by a running experiment iteration.

Every flag change is blocked while an iteration runs, including ones unrelated to the experiment. There is no change classifier: a running iteration is always tied to one flag version.

### 4.4 Event linking

`existExperiment` in `pkg/subscriber/processor` matches `feature_id` + `feature_version` against `Experiment.feature_version`. It changes to match against the `feature_version` of **any iteration** of the experiment whose `stopped_at` is within the late-event window (`StoppedExperimentEventWindow`, 2 days), or which is running. When two iterations share a version, the event timestamp picks the one whose period contains it.

So after iteration N stops and the flag moves to a new version, late events for iteration N are still kept. The goal-event join (`QueryUserEvaluation`) is called with the matched iteration's version and period instead of the experiment's.

For an iteration with a rule, the enrollment check (`checkEnrollment`) and the goal-event audience gate (`IsInEnrollmentAudience`) use the matched iteration's enrollment and period (§4.7).

The data warehouse tables (`evaluation_event`, `goal_event`) are unchanged.

### 4.5 Calculation and results

- The calculator runs per iteration: for the running iteration, and for stopped iterations still in the late-event window. Each count request uses the iteration's `feature_version` and `[start_at, end]`: `end` is `stopped_at` once stopped, or the earlier of now and `stop_at` while running.
- SRM reads intended weights from the iteration, not the live flag: the rollout strategy in `enrollment` for an iteration with a rule, `feature_snapshot` otherwise.
- `experiment_result.id` becomes the iteration ID; `experiment_id` stays a column with an index. No primary key change.
- `GetExperimentResult` gains an optional `iteration_id`; when it is empty, the result of the latest iteration is returned.

Two iterations may share a flag version (stop, then start again without changing the flag). Their periods don't overlap, so counts stay separate.

### 4.6 Assignments between iterations

`StartExperimentIteration.reset_sampling_seed`:

- `false`: users keep their variation. Simple, but users carry exposure from the previous iteration (carryover bias).
- `true`: calls `Feature.ResetSamplingSeed()` before the snapshot, which re-randomizes users. This bumps the flag version and changes bucketing for **all** rules of the flag, not just the experiment's. The UI states this.

The UI defaults to re-randomize when the variation weights or rules changed since the previous iteration, and to keep otherwise. The user always decides.

### 4.7 Enrollment

Each iteration has its own audience, chosen when it starts:

- Iteration 1 uses the `enrollment_target` given to `CreateExperiment`. Later iterations use the one given to `StartExperimentIteration`, and the UI pre-fills the previous iteration's choice.
- With a target, the iteration counts only the users that rule enrolled. As at creation, an empty `rule_id` means the default strategy. Without a target, it counts every user of the flag version, as today.
- Each iteration's `enrollment` copies the flag's current sampling seed and its rule's rollout when the iteration starts. A re-randomized seed (§4.6) or new weights are therefore picked up by the next iteration.
- Starting an iteration with a target runs the same checks as creating an experiment with one: the rule still exists, its strategy is a rollout, it serves at least two variations, and it serves the base variation. Otherwise the start fails and the experiment stays paused.
- The iteration's arms are the variations its rollout serves, so they can differ from the previous iteration's.
- The check that an experiment with a rule doesn't overlap another experiment of the same flag stays on the experiment's period, and runs again when an iteration starts with a target.

### 4.8 Existing experiments

One migration inserts one iteration per existing experiment:

- `id = experiment.id`, `sequence = 1`, `feature_version = experiment.feature_version`, `start_at`, `stop_at` and `stopped_at` from the experiment, status copied from the experiment.
- `enrollment` copied from the experiment.
- `feature_snapshot` is left empty; SRM for these iterations keeps reading the version, or the enrollment, as today.

Because `experiment_result.id` already equals the experiment ID, existing results become iteration 1's results with no data change.

### 4.9 UI

- **Results tab**: shows the latest iteration. The status bar shows the iteration number, start date and flag version; "Stop Experiment" becomes **Stop** (stops the iteration). While paused, the bar shows **Start iteration N+1**.
- **Iterations tab**: past iterations with start, end, flag version and users; selecting one shows its settings (including its rule, or "every user"), changes from the previous iteration, and results.
- **Flag pages**: read-only while an iteration runs, with a notice linking to the experiment.

## 5. Rollout plan

1. Migrations: `experiment_iteration` table, backfill (§4.8), `experiment_result` index.
2. Backend: iteration domain, RPCs, lifecycle hooks on experiment start/stop. Start/stop iteration stays disabled until step 3 is fully deployed.
3. Subscriber linking, enrollment checks and calculator changes (§4.4, §4.5, §4.7).
4. Flag lock change (§4.3). Until this ships, flag edits stay blocked for the whole experiment, as today.
5. Dashboard: Results/Iterations tabs, start/stop actions, flag-page notice.

Each step is backward compatible. No SDK release is needed.

## 6. Open questions

- Should the end time (`stop_at`) of a running experiment and of a running iteration be editable?
- Should paused experiments notify the maintainer after some time without a new iteration?
