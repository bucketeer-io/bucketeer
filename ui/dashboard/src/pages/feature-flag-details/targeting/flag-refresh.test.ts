import { describe, expect, it } from 'vitest';
import { fetchedFlagVersion, flagRefreshBlocksSave } from './flag-refresh';

describe('flagRefreshBlocksSave', () => {
  it('blocks while the refresh is in flight and when it fails', () => {
    expect(flagRefreshBlocksSave('pending', null, 3)).toBe(true);
    expect(flagRefreshBlocksSave('failed', null, 3)).toBe(true);
  });

  it('blocks until the form has adopted the fetched version', () => {
    expect(flagRefreshBlocksSave('done', 4, 3)).toBe(true);
    expect(flagRefreshBlocksSave('done', 4, 4)).toBe(false);
  });

  it('does not block before the first refresh', () => {
    expect(flagRefreshBlocksSave('done', null, 3)).toBe(false);
  });
});

describe('fetchedFlagVersion', () => {
  const feature = (id: string, version: number) => ({
    feature: { id, version }
  });

  it('uses this flag in this environment, and the later of two copies', () => {
    const queries = [
      [
        ['feature-details', { id: 'flag', environmentId: 'e2e' }],
        feature('flag', 3)
      ],
      [
        ['feature-details', { id: 'flag', environmentId: 'e2e' }],
        feature('flag', 5)
      ],
      [
        ['feature-details', { id: 'flag', environmentId: 'other' }],
        feature('flag', 9)
      ],
      [
        ['feature-details', { id: 'other', environmentId: 'e2e' }],
        feature('other', 8)
      ]
    ] as const;
    expect(fetchedFlagVersion(queries, 'flag', 'e2e')).toBe(5);
  });

  it('is missing when this flag was not fetched', () => {
    expect(fetchedFlagVersion([], 'flag', 'e2e')).toBeNull();
  });
});
