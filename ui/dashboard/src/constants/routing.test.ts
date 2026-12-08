import { matchRoutes } from 'react-router';
import { describe, expect, it } from 'vitest';
import {
  PAGE_PATH_ANY_NEW,
  PAGE_PATH_EXPERIMENTS,
  PAGE_PATH_HOLDOUTS,
  PAGE_PATH_HOLDOUTS_NEW
} from './routing';

// The routes of an environment that decide where a create URL leads, in the
// order the app lists them for an account that cannot edit the environment.
const routes = [
  { id: 'holdouts-new', path: PAGE_PATH_HOLDOUTS_NEW },
  { id: 'access-denied', path: PAGE_PATH_ANY_NEW },
  { id: 'experiments', path: `${PAGE_PATH_EXPERIMENTS}/*` },
  { id: 'holdouts', path: `${PAGE_PATH_HOLDOUTS}/*` }
];

const routeOf = (pathname: string) =>
  matchRoutes(routes, pathname)?.at(-1)?.route.id;

describe('the create URLs of an environment', () => {
  it('leads the create URL of the holdout groups to their own page', () => {
    expect(routeOf('/holdouts/new')).toBe('holdouts-new');
  });

  it('denies the create URL of the other pages', () => {
    expect(routeOf('/experiments/new')).toBe('access-denied');
  });

  it('leaves the other URLs of the holdout groups to their routes', () => {
    expect(routeOf('/holdouts')).toBe('holdouts');
    expect(routeOf('/holdouts/group-1/overview')).toBe('holdouts');
  });

  it('would deny the create URL of the holdout groups without its own route', () => {
    const withoutOwnRoute = routes.filter(route => route.id !== 'holdouts-new');
    expect(
      matchRoutes(withoutOwnRoute, '/holdouts/new')?.at(-1)?.route.id
    ).toBe('access-denied');
  });
});
