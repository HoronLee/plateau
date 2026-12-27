import { createApp } from 'vue';
import { createMemoryHistory, createRouter, routerKey } from 'vue-router';

import { createPinia } from 'pinia';
import { describe, expect, it, vi } from 'vitest';

import { useAuthStore } from '#/store';

import { createRouterGuard } from '../guard';
import { routes } from '../routes';

function setupNavigation() {
  const router = createRouter({ history: createMemoryHistory(), routes });
  const pinia = createPinia();
  createApp({}).use(pinia).provide(routerKey, router);
  const auth = useAuthStore(pinia);
  const check = vi
    .spyOn(auth, 'ensureAccess')
    .mockResolvedValue('unauthenticated');
  const navigate = vi.fn();
  const redirect = auth.redirectToLogin;
  vi.spyOn(auth, 'redirectToLogin').mockImplementation((to) =>
    redirect(to, navigate),
  );
  createRouterGuard(router);

  // 在真实路由匹配和权限守卫之后截住导航，不加载整套后台布局。
  const pages: string[] = [];
  router.beforeEach((to) => {
    pages.push(to.fullPath);
    return false;
  });
  return { check, navigate, pages, router };
}

describe('admin session navigation', () => {
  it('leaves logout and failed callbacks on the login page without probing or restarting SSO', async () => {
    const { check, navigate, pages, router } = setupNavigation();
    await router.push('/login');
    await router.push('/login?error=login_failed');
    await router.push('/login?error=access_denied');
    expect(pages).toEqual([
      '/login',
      '/login?error=login_failed',
      '/login?error=access_denied',
    ]);
    expect(check).not.toHaveBeenCalled();
    expect(navigate).not.toHaveBeenCalled();
  });

  it('sends the requested page, not the previous route, to Admin on 401', async () => {
    const { navigate, pages, router } = setupNavigation();
    await router.push('/users?view=deleted');
    expect(navigate).toHaveBeenCalledWith(
      '/v1/admin/auth/login?return_to=%2Fusers%3Fview%3Ddeleted',
    );
    expect(pages).toEqual([]);
  });

  it('keeps access denials and outages in the SPA and preserves the retry destination', async () => {
    const { check, navigate, pages, router } = setupNavigation();
    check
      .mockResolvedValueOnce('forbidden')
      .mockResolvedValueOnce('unavailable');
    await router.push('/users');
    await router.push('/audit');
    expect(pages).toEqual([
      '/forbidden',
      '/service-unavailable?redirect=/audit',
    ]);
    expect(navigate).not.toHaveBeenCalled();
  });
});
