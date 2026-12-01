import { matchRoutes } from 'react-router';
import { PAGE_PATH_ANY_NEW } from 'constants/routing';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import {
  getHoldoutGroupDetailsPath,
  getHoldoutGroupNavigationPath,
  getHoldoutGroupRoutePaths
} from './holdout-console';

const config = vi.hoisted(() => ({ holdoutGroupsEnabled: false }));

vi.mock('configs', () => ({
  get HOLDOUT_GROUPS_ENABLED() {
    return config.holdoutGroupsEnabled;
  }
}));

// The route a URL of an environment leads to, with the routes of the holdout
// groups in the places the app gives them. `editable` is whether the account
// can edit the environment: one that cannot is denied the create URLs.
const routeOf = (pathname: string, editable: boolean) => {
  const holdoutPaths = getHoldoutGroupRoutePaths();
  const routes = [
    ...(!editable
      ? [
          ...(holdoutPaths
            ? [{ id: 'holdouts-create', path: holdoutPaths.create }]
            : []),
          { id: 'access-denied', path: PAGE_PATH_ANY_NEW }
        ]
      : []),
    { id: 'experiments', path: '/experiments/*' },
    ...(holdoutPaths ? [{ id: 'holdouts', path: holdoutPaths.all }] : []),
    { id: 'not-found', path: '*' }
  ];
  return matchRoutes(routes, pathname)?.at(-1)?.route.id;
};

const HOLDOUT_URLS = [
  '/holdouts',
  '/holdouts/new',
  '/holdouts/group-1',
  '/holdouts/group-1/overview'
];

describe('the holdout groups in the console', () => {
  describe('while they are not enabled', () => {
    beforeEach(() => {
      config.holdoutGroupsEnabled = false;
    });

    it('has no sidebar entry', () => {
      expect(getHoldoutGroupNavigationPath('production')).toBeNull();
    });

    it('has no routes', () => {
      expect(getHoldoutGroupRoutePaths()).toBeNull();
    });

    it('has no URL for the page of a group', () => {
      expect(getHoldoutGroupDetailsPath('production', 'group-1')).toBeNull();
    });

    it('leads no URL to a page of the holdout groups', () => {
      for (const editable of [true, false]) {
        for (const url of HOLDOUT_URLS) {
          expect(['not-found', 'access-denied']).toContain(
            routeOf(url, editable)
          );
        }
      }
      expect(routeOf('/holdouts', false)).toBe('not-found');
      expect(routeOf('/holdouts/group-1/overview', true)).toBe('not-found');
    });

    it('leaves the other pages where they are', () => {
      expect(routeOf('/experiments', true)).toBe('experiments');
      expect(routeOf('/experiments/new', false)).toBe('access-denied');
    });
  });

  describe('once they are enabled', () => {
    beforeEach(() => {
      config.holdoutGroupsEnabled = true;
    });

    it('has a sidebar entry that leads to the list of the environment', () => {
      expect(getHoldoutGroupNavigationPath('production')).toBe(
        '/production/holdouts'
      );
    });

    it('has a URL for the page of a group that leads to it', () => {
      const path = getHoldoutGroupDetailsPath('production', 'group-1');
      expect(path).toBe('/production/holdouts/group-1/overview');
      expect(routeOf(path!.replace('/production', ''), false)).toBe('holdouts');
    });

    it('leads every URL of the holdout groups to their pages', () => {
      for (const url of HOLDOUT_URLS) {
        expect(routeOf(url, true)).toBe('holdouts');
      }
      expect(routeOf('/holdouts', false)).toBe('holdouts');
      expect(routeOf('/holdouts/group-1/overview', false)).toBe('holdouts');
      expect(routeOf('/holdouts/new', false)).toBe('holdouts-create');
    });
  });
});
