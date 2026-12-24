# Changelog

## [0.0.12] (2026-12-24)

### Fix

- fix(evaluation): read numbers in the TypeScript clause evaluator the way the Go evaluator does [#3213](https://github.com/bucketeer-io/bucketeer/pull/3213)

## [0.0.11] (2026-12-08)

### Fix

- fix(evaluation): hash non-ASCII user IDs as UTF-8 in the TypeScript evaluator [#3116](https://github.com/bucketeer-io/bucketeer/pull/3116)

## [0.0.10] (2026-11-19)

### Features

- feat: evaluate users for universal holdout before flag assignment [#2880](https://github.com/bucketeer-io/bucketeer/pull/2880)
- feat: serve holdout groups from the gateway cache [#2881](https://github.com/bucketeer-io/bucketeer/pull/2881)
- feat: deliver holdout groups to local evaluation SDKs [#3023](https://github.com/bucketeer-io/bucketeer/pull/3023)

### Miscellaneous

- refactor: drop the disabled/no-off-variation holdout cascade [#2883](https://github.com/bucketeer-io/bucketeer/pull/2883)

## [0.0.7] (2026-01-20)

### Fix

- fix(evaluation): align equals/in semver fallback behavior with comparison operators [#2355](https://github.com/bucketeer-io/bucketeer/pull/2355)

## [0.0.6] (2025-11-19)

### Features

- add yaml flag type support [#2217](https://github.com/bucketeer-io/bucketeer/pull/2217)

## [0.0.5] (2025-09-26)

### Fix

- fix: resolve missing dependencies in incremental feature flag evaluation [#2315](https://github.com/bucketeer-io/bucketeer/pull/2135)

## [0.0.4] (2025-09-01)

### Feat

- feat: support not equal operator for evaluation [#2095](https://github.com/bucketeer-io/bucketeer/pull/2095)

## [0.0.3] (2025-03-07)

### Fix

- fix(evaluation/typescript): missing proto import when build release lib [#1567]([https://github.com/bucketeer-io/bucketeer/pull/1567)

## [0.0.2] (2025-03-04)

### Miscellaneous

- chore(evaluation/typescript): export function getFeatureIDsDependsOn [#1553](https://github.com/bucketeer-io/bucketeer/pull/1553)

- chore: improve bucket hash algorithm using murmurHash3 instead of md5 [#1523](https://github.com/bucketeer-io/bucketeer/pull/1523)

## [0.0.1] (2025-01-22)

### Features

- initial release [#1258](https://github.com/bucketeer-io/bucketeer/pull/1258)
