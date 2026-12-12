import type * as VueRouterModule from 'vue-router';

import type { AdminApi } from '#/api/client';

import { useAccessStore, useUserStore } from '@vben/stores';

import { AdminUserErrorReason } from '@plateau/api/plateau/admin/v1/user.errors';
import { SecurityErrorReason } from '@servora/proto-utils/error-reasons/servora/security/errors/v1/errors';
import { ApiError } from '@servora/proto-utils/errors';
import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import * as apiModule from '#/api/client';

import { resolveUserDisplayName, useAuthStore } from '../auth';

const getAccessMock = vi.fn();
const replaceMock = vi.fn();

vi.mock('vue-router', async (importOriginal) => {
  const actual = await importOriginal<typeof VueRouterModule>();
  return {
    ...actual,
    useRouter: () => ({
      currentRoute: { value: { fullPath: '/users?view=deleted' } },
      replace: replaceMock,
    }),
  };
});

describe('useAuthStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia());
    getAccessMock.mockReset();
    replaceMock.mockReset();
    vi.spyOn(apiModule, 'createAdminApi').mockReturnValue({
      access: {
        GetAccess: getAccessMock,
      },
      audit: {} as AdminApi['audit'],
      identityProviders: {} as AdminApi['identityProviders'],
      oauthClients: {} as AdminApi['oauthClients'],
      tenants: {} as AdminApi['tenants'],
      users: {} as AdminApi['users'],
    });
  });

  it('deduplicates concurrent ensureAccess calls and populates user + permissions in memory only', async () => {
    const { promise, resolve: resolveCall } = Promise.withResolvers<unknown>();
    getAccessMock.mockReturnValue(promise);

    const authStore = useAuthStore();
    const userStore = useUserStore();
    const accessStore = useAccessStore();

    const p1 = authStore.ensureAccess();
    const p2 = authStore.ensureAccess();

    resolveCall({
      permissions: [
        'access_admin',
        'manage_users',
        'expunge_users',
        'manage_idps',
        'view_tenants',
        'manage_tenants',
      ],
      user: {
        email: 'admin@plateau.local',
        profile: {
          name: 'Platform Admin',
          picture: 'https://img.example/a.png',
        },
        status: 'USER_STATUS_ACTIVE',
        userId: 'u_admin',
      },
    });

    const [s1, s2] = await Promise.all([p1, p2]);
    expect(s1).toBe('authenticated');
    expect(s2).toBe('authenticated');
    expect(getAccessMock).toHaveBeenCalledTimes(1);
    expect(authStore.hasPermission('manage_users')).toBe(true);
    expect(authStore.hasPermission('expunge_users')).toBe(true);
    expect(authStore.hasPermission('manage_idps')).toBe(true);
    expect(authStore.hasPermission('view_tenants')).toBe(true);
    expect(authStore.hasPermission('manage_tenants')).toBe(true);
    expect(userStore.userInfo?.realName).toBe('Platform Admin');
    expect(accessStore.accessCodes).toEqual([
      'access_admin',
      'manage_users',
      'expunge_users',
      'manage_idps',
      'view_tenants',
      'manage_tenants',
    ]);
  });

  it('rejects authenticated user without access_admin permission or 403 response as forbidden without redirect loops', async () => {
    getAccessMock.mockResolvedValueOnce({
      permissions: [],
      user: { email: 'member@plateau.local', userId: 'u_member' },
    });

    const authStore = useAuthStore();
    expect(await authStore.ensureAccess()).toBe('forbidden');
    expect(authStore.currentUser).toBeNull();
    expect(authStore.accessErrorMessage).toContain('未获授平台管理员访问权限');

    getAccessMock.mockRejectedValueOnce(
      new ApiError({
        httpStatus: 403,
        kind: 'http',
        message: 'HTTP 403',
        method: 'GetAccess',
        responseBody: {
          code: 403,
          message: 'admin access denied',
          reason: SecurityErrorReason.SECURITY_ERROR_REASON_PERMISSION_DENIED,
        },
        service: 'AccessService',
      }),
    );

    expect(await authStore.retryAccess()).toBe('forbidden');
    expect(authStore.currentUser).toBeNull();
    expect(authStore.accessErrorMessage).toContain('未获授平台管理员访问权限');
  });

  it('keeps unavailable status on 503 downstream failure without marking access unauthenticated, and recovers on retry', async () => {
    getAccessMock.mockRejectedValueOnce(
      new ApiError({
        httpStatus: 503,
        kind: 'http',
        message: 'HTTP 503',
        method: 'GetAccess',
        responseBody: {
          code: 503,
          message: 'openfga unavailable',
          reason:
            AdminUserErrorReason.ADMIN_USER_ERROR_REASON_DOWNSTREAM_UNAVAILABLE,
        },
        service: 'AccessService',
      }),
    );

    const authStore = useAuthStore();
    expect(await authStore.ensureAccess()).toBe('unavailable');
    expect(authStore.accessStatus).toBe('unavailable');

    getAccessMock.mockResolvedValueOnce({
      permissions: ['access_admin', 'manage_users'],
      user: { email: 'admin@plateau.local', userId: 'u_admin' },
    });

    expect(await authStore.retryAccess()).toBe('authenticated');
    expect(authStore.currentUser?.userId).toBe('u_admin');
  });

  it('handles 401 via gateway full-page navigation and navigates to /oauth2/logout on logout', async () => {
    getAccessMock.mockRejectedValueOnce(
      new ApiError({
        httpStatus: 401,
        kind: 'http',
        message: 'HTTP 401',
        method: 'GetAccess',
        responseBody: {
          code: 401,
          message: 'authentication required',
          reason: SecurityErrorReason.SECURITY_ERROR_REASON_UNAUTHENTICATED,
        },
        service: 'AccessService',
      }),
    );

    const authStore = useAuthStore();
    expect(await authStore.ensureAccess()).toBe('unauthenticated');

    const navigateLogin = vi.fn();
    authStore.redirectToLogin(undefined, navigateLogin);
    expect(navigateLogin).toHaveBeenCalledWith('/users?view=deleted');

    const navigateLogout = vi.fn();
    await authStore.logout(navigateLogout);
    expect(navigateLogout).toHaveBeenCalledWith('/oauth2/logout');
    expect(authStore.accessStatus).toBe('unauthenticated');
    expect(authStore.currentUser).toBeNull();
  });

  it('invalidates accessStore.isAccessChecked when refreshed access permissions change', async () => {
    getAccessMock.mockResolvedValueOnce({
      permissions: ['access_admin', 'read_audit'],
      user: { email: 'admin@plateau.local', userId: 'u_admin' },
    });

    const authStore = useAuthStore();
    const accessStore = useAccessStore();
    expect(await authStore.ensureAccess()).toBe('authenticated');
    accessStore.setIsAccessChecked(true);

    getAccessMock.mockResolvedValueOnce({
      permissions: ['access_admin'],
      user: { email: 'admin@plateau.local', userId: 'u_admin' },
    });
    expect(await authStore.ensureAccess(true)).toBe('authenticated');
    expect(authStore.hasPermission('read_audit')).toBe(false);
    expect(accessStore.isAccessChecked).toBe(false);
  });

  it('resolves user display name by priority', () => {
    expect(
      resolveUserDisplayName({
        email: 'a@b.com',
        profile: { name: 'Alice', nickname: 'Ali' },
      }),
    ).toBe('Alice');
    expect(
      resolveUserDisplayName({
        email: 'a@b.com',
        profile: { nickname: 'Ali' },
      }),
    ).toBe('Ali');
    expect(resolveUserDisplayName({ email: 'a@b.com' })).toBe('a@b.com');
  });
});
