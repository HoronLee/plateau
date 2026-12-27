import type * as VueRouterModule from 'vue-router';

import type { AdminApi } from '#/api/client';

import { createApp } from 'vue';

import { initStores, useAccessStore, useUserStore } from '@vben/stores';

import { AdminUserErrorReason } from '@plateau/api/plateau/admin/v1/user.errors';
import { SecurityErrorReason } from '@servora/proto-utils/error-reasons/servora/security/errors/v1/errors';
import { ApiError } from '@servora/proto-utils/errors';
import { message } from 'ant-design-vue';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import * as apiModule from '#/api/client';

import { resolveUserDisplayName, useAuthStore } from '../auth';

const getAccessMock = vi.fn();
const logoutMock = vi.fn();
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
  beforeEach(async () => {
    await initStores(createApp({}), { namespace: 'admin-test' });
    logoutMock.mockReset();
    getAccessMock.mockReset();
    replaceMock.mockReset();
    vi.spyOn(apiModule, 'createAdminApi').mockReturnValue({
      access: {
        GetAccess: getAccessMock,
      },
      audit: {} as AdminApi['audit'],
      auth: { Logout: logoutMock },
      identityProviders: {} as AdminApi['identityProviders'],
      oauthClients: {} as AdminApi['oauthClients'],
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
        'manage_clients',
        'read_audit',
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
    expect(authStore.hasPermission('manage_clients')).toBe(true);
    expect(authStore.hasPermission('read_audit')).toBe(true);
    expect(userStore.userInfo?.realName).toBe('Platform Admin');
    expect(accessStore.accessCodes).toEqual([
      'access_admin',
      'manage_users',
      'expunge_users',
      'manage_idps',
      'manage_clients',
      'read_audit',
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

  it('starts one Admin login on concurrent 401 responses and preserves the current page', async () => {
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
    authStore.redirectToLogin(undefined, navigateLogin);
    expect(navigateLogin).toHaveBeenCalledTimes(1);
    expect(navigateLogin).toHaveBeenCalledWith(
      '/v1/admin/auth/login?return_to=%2Fusers%3Fview%3Ddeleted',
    );
  });

  it('waits for logout, clears access and stays on the local login page despite late responses', async () => {
    const authStore = useAuthStore();
    const access = {
      permissions: ['access_admin', 'manage_users'],
      user: { userId: 'u_admin' },
    };
    getAccessMock.mockResolvedValueOnce(access);
    await authStore.ensureAccess();
    const check = Promise.withResolvers<typeof access>();
    getAccessMock.mockReturnValueOnce(check.promise);
    const pendingAccess = authStore.ensureAccess(true);
    const request = Promise.withResolvers<undefined>();
    logoutMock.mockReturnValueOnce(request.promise);
    const logout = authStore.logout();
    await authStore.logout();
    expect(logoutMock).toHaveBeenCalledTimes(1);
    expect(logoutMock).toHaveBeenCalledWith({});
    expect(replaceMock).not.toHaveBeenCalled();
    expect(authStore.currentUser?.userId).toBe('u_admin');
    request.resolve(undefined);
    await logout;
    check.resolve(access);
    await pendingAccess;
    expect(replaceMock).toHaveBeenCalledWith('/login');
    expect(useAccessStore().accessCodes).toEqual([]);
    expect(useUserStore().userInfo).toBeNull();
    const navigate = vi.fn();
    authStore.redirectToLogin(undefined, navigate);
    expect(navigate).not.toHaveBeenCalled();
    authStore.startOidcLogin(undefined, navigate);
    expect(navigate).toHaveBeenCalledWith(
      '/v1/admin/auth/login?return_to=%2Foverview',
    );
    expect(authStore.accessStatus).toBe('unauthenticated');
    expect(authStore.currentUser).toBeNull();
  });

  it('treats an expired session during logout as signed out without starting SSO', async () => {
    const authStore = useAuthStore();
    logoutMock.mockRejectedValueOnce(
      new ApiError({
        httpStatus: 401,
        kind: 'http',
        message: 'HTTP 401',
        method: 'Logout',
        service: 'AuthService',
      }),
    );
    await authStore.logout();
    expect(replaceMock).toHaveBeenCalledWith('/login');
    expect(authStore.loggedOut).toBe(true);
    expect(getAccessMock).not.toHaveBeenCalled();
  });

  it('does not report a successful logout when the service is unreachable', async () => {
    const authStore = useAuthStore();
    getAccessMock.mockResolvedValueOnce({
      permissions: ['access_admin'],
      user: { userId: 'u_admin' },
    });
    await authStore.ensureAccess();
    logoutMock.mockRejectedValueOnce(new Error('network unavailable'));
    const notify = vi.spyOn(message, 'error');
    try {
      await authStore.logout();
      expect(notify).toHaveBeenCalledWith('退出管理后台失败，请稍后重试。');
      expect(replaceMock).not.toHaveBeenCalled();
      expect(authStore.currentUser?.userId).toBe('u_admin');
      expect(authStore.logoutLoading).toBe(false);
    } finally {
      message.destroy();
      notify.mockRestore();
    }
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
