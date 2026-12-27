import type { Router } from 'vue-router';

import { preferences } from '@vben/preferences';
import { useAccessStore } from '@vben/stores';
import { startProgress, stopProgress } from '@vben/utils';

import { accessRoutes, coreRouteNames } from '#/router/routes';
import { useAuthStore } from '#/store';

import { generateAccess } from './access';

function setupCommonGuard(router: Router) {
  const loadedPaths = new Set<string>();

  router.beforeEach((to) => {
    to.meta.loaded = loadedPaths.has(to.path);
    if (!to.meta.loaded && preferences.transition.progress) {
      startProgress();
    }
    return true;
  });

  router.afterEach((to) => {
    loadedPaths.add(to.path);
    if (preferences.transition.progress) {
      stopProgress();
    }
  });
}

function setupAccessGuard(router: Router) {
  router.beforeEach(async (to) => {
    // 登录、回调错误及退出结果页不探测会话，只有用户主动登录才启动 SSO。
    if (coreRouteNames.includes(to.name as string) || to.meta.ignoreAccess) {
      return true;
    }

    const accessStore = useAccessStore();
    const authStore = useAuthStore();
    const status = await authStore.ensureAccess();

    if (status === 'unauthenticated') {
      authStore.redirectToLogin(to.fullPath);
      return false;
    }

    if (status === 'forbidden') {
      return {
        path: '/forbidden',
        replace: true,
      };
    }

    if (status === 'unavailable') {
      return {
        path: '/service-unavailable',
        query: { redirect: to.fullPath },
        replace: true,
      };
    }

    if (accessStore.isAccessChecked) {
      return true;
    }

    const { accessibleMenus, accessibleRoutes } = await generateAccess({
      roles: ['admin', ...authStore.permissions],
      router,
      routes: accessRoutes,
    });

    accessStore.setAccessMenus(accessibleMenus);
    accessStore.setAccessRoutes(accessibleRoutes);
    accessStore.setIsAccessChecked(true);

    return {
      ...router.resolve(to.fullPath),
      replace: true,
    };
  });
}

function createRouterGuard(router: Router) {
  setupCommonGuard(router);
  setupAccessGuard(router);
}

export { createRouterGuard };
