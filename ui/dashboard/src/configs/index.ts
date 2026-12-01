import {
  PAGE_PATH_AUTH_CALLBACK,
  PAGE_PATH_AUTH_DEMO_CALLBACK
} from 'constants/routing';
import resolveConfig from 'tailwindcss/resolveConfig';
import customTailwindConfig from '../../tailwind.config';

export const tailwindConfig = resolveConfig(customTailwindConfig);

const releaseMode = import.meta.env.VITE_RELEASE_CHANNEL;

declare global {
  interface Window {
    env: {
      DEMO_SIGN_IN_ENABLED?: boolean;
      DEMO_SIGN_IN_EMAIL?: string;
      DEMO_SIGN_IN_PASSWORD?: string;
      GOOGLE_TAG_MANAGER_ID?: string;
      API_ENDPOINT?: string;
      SCHEDULED_FLAG_CHANGES_ENABLED?: boolean;
      AI_CHAT_ENABLED?: boolean;
      WALKTHROUGH_ENABLED?: boolean;
      HOLDOUT_GROUPS_ENABLED?: boolean;
    };
  }
}

export const urls = {
  WEB_API_ENDPOINT:
    releaseMode !== 'prod' ? import.meta.env.VITE_WEB_API_ENDPOINT : '',
  AUTH_REDIRECT:
    releaseMode !== 'prod'
      ? `${import.meta.env.VITE_AUTH_REDIRECT_ENDPOINT}${PAGE_PATH_AUTH_CALLBACK}`
      : `${window.location.origin}${PAGE_PATH_AUTH_CALLBACK}`,
  AUTH_DEMO_REDIRECT:
    releaseMode !== 'prod'
      ? `${import.meta.env.VITE_AUTH_REDIRECT_ENDPOINT}${PAGE_PATH_AUTH_DEMO_CALLBACK}`
      : `${window.location.origin}${PAGE_PATH_AUTH_DEMO_CALLBACK}`,
  ORIGIN_URL:
    releaseMode !== 'prod'
      ? `${import.meta.env.VITE_AUTH_REDIRECT_ENDPOINT}`
      : `${window.location.origin}`,
  API_ENDPOINT:
    releaseMode !== 'prod'
      ? import.meta.env.VITE_API_ENDPOINT
      : window.env?.API_ENDPOINT
};

export const GOOGLE_TAG_MANAGER_ID = window.env?.GOOGLE_TAG_MANAGER_ID || '';

export const DEMO_SIGN_IN_ENABLED =
  releaseMode !== 'prod'
    ? import.meta.env.VITE_DEMO_SIGN_IN_ENABLED
    : window.env?.DEMO_SIGN_IN_ENABLED;

export const DEMO_SIGN_IN_EMAIL =
  releaseMode !== 'prod'
    ? import.meta.env.VITE_DEMO_SIGN_IN_EMAIL
    : window.env?.DEMO_SIGN_IN_EMAIL;

export const DEMO_SIGN_IN_PASSWORD =
  releaseMode !== 'prod'
    ? import.meta.env.VITE_DEMO_SIGN_IN_PASSWORD
    : window.env?.DEMO_SIGN_IN_PASSWORD;

export const SCHEDULED_FLAG_CHANGES_ENABLED =
  releaseMode !== 'prod'
    ? import.meta.env.VITE_SCHEDULED_FLAG_CHANGES_ENABLED === 'true'
    : !!window.env?.SCHEDULED_FLAG_CHANGES_ENABLED;

export const AI_CHAT_ENABLED =
  releaseMode !== 'prod'
    ? import.meta.env.VITE_AI_CHAT_ENABLED === 'true'
    : !!window.env?.AI_CHAT_ENABLED;

// Whether the console shows the holdout groups: their sidebar entry and
// their pages. Off unless explicitly turned on.
export const HOLDOUT_GROUPS_ENABLED =
  releaseMode !== 'prod'
    ? import.meta.env.VITE_HOLDOUT_GROUPS_ENABLED === 'true'
    : !!window.env?.HOLDOUT_GROUPS_ENABLED;

// Enabled unless explicitly turned off.
export const WALKTHROUGH_ENABLED =
  releaseMode !== 'prod'
    ? import.meta.env.VITE_WALKTHROUGH_ENABLED !== 'false'
    : window.env?.WALKTHROUGH_ENABLED !== false;
