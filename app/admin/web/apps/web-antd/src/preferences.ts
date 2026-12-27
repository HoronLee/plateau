import { defineOverridesPreferences } from '@vben/preferences';

export const overridesPreferences = defineOverridesPreferences({
  app: {
    accessMode: 'frontend',
    defaultAvatar: '',
    defaultHomePath: '/overview',
    enableRefreshToken: false,
    loginExpiredMode: 'page',
    name: import.meta.env.VITE_APP_TITLE,
  },
  copyright: {
    enable: false,
  },
  logo: {
    source: '/favicon.ico',
  },
  shortcutKeys: {
    globalLockScreen: false,
    globalSearch: false,
  },
  widget: {
    globalSearch: false,
    languageToggle: false,
    lockScreen: false,
    notification: false,
  },
});
