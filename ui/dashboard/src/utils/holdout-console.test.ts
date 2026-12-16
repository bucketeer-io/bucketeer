import { matchRoutes } from 'react-router';
import { PAGE_PATH_ANY_NEW } from 'constants/routing';
import { describe, expect, it } from 'vitest';
import {
  getHoldoutGroupDetailsPath,
  getHoldoutGroupNavigationPath,
  getHoldoutGroupRoutePaths
} from './holdout-console';

// The route a URL of an environment leads to, with the routes of the holdout
// groups in the places the app gives them. `editable` is whether the account
// can edit the environment: one that cannot is denied the create URLs.
const routeOf = (pathname: string, editable: boolean) => {
  const holdoutPaths = getHoldoutGroupRoutePaths();
  const routes = [
    ...(!editable
      ? [
          { id: 'holdouts-create', path: holdoutPaths.create },
          { id: 'access-denied', path: PAGE_PATH_ANY_NEW }
        ]
      : []),
    { id: 'experiments', path: '/experiments/*' },
    { id: 'holdouts', path: holdoutPaths.all },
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
  it('has a sidebar entry that leads to the list of the environment', () => {
    expect(getHoldoutGroupNavigationPath('production')).toBe(
      '/production/holdouts'
    );
  });

  it('has a URL for the page of a group that leads to it', () => {
    const path = getHoldoutGroupDetailsPath('production', 'group-1');
    expect(path).toBe('/production/holdouts/group-1/overview');
    expect(routeOf(path.replace('/production', ''), false)).toBe('holdouts');
  });

  it('leads every URL of the holdout groups to their pages', () => {
    for (const url of HOLDOUT_URLS) {
      expect(routeOf(url, true)).toBe('holdouts');
    }
    expect(routeOf('/holdouts', false)).toBe('holdouts');
    expect(routeOf('/holdouts/group-1/overview', false)).toBe('holdouts');
    expect(routeOf('/holdouts/new', false)).toBe('holdouts-create');
  });

  it('leaves the other pages where they are', () => {
    expect(routeOf('/experiments', true)).toBe('experiments');
    expect(routeOf('/experiments/new', false)).toBe('access-denied');
  });
});
