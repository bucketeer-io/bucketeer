export type FlagRefresh = 'done' | 'pending' | 'failed';

// Save stays blocked while a focus refresh is in flight or failed, and until
// the form has adopted the version that refresh fetched. The experiment list
// can return first and would otherwise unlock Save on the previous split.
export function flagRefreshBlocksSave(
  refresh: FlagRefresh,
  refreshedVersion: number | null,
  loadedVersion: number
): boolean {
  if (refresh !== 'done') return true;
  return refreshedVersion !== null && loadedVersion < refreshedVersion;
}

// The highest version of this flag in this environment. Another cached copy
// of the same id, or another environment, is not this page's flag.
export function fetchedFlagVersion(
  queries: ReadonlyArray<
    readonly [
      readonly unknown[],
      { feature?: { id: string; version: number } } | undefined
    ]
  >,
  featureId: string,
  environmentId: string
): number | null {
  let version: number | null = null;
  for (const [key, data] of queries) {
    const params = key[1] as
      { id?: string; environmentId?: string } | undefined;
    if (params?.id !== featureId || params.environmentId !== environmentId) {
      continue;
    }
    const next = data?.feature?.version;
    if (next === undefined) continue;
    version = version === null ? next : Math.max(version, next);
  }
  return version;
}
