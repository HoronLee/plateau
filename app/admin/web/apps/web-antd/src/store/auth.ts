/* cspell:ignore idps */
import type { User } from '@plateau/api/plateau/identity/v1';

import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';

import { resetAllStores, useAccessStore, useUserStore } from '@vben/stores';

import { defineStore } from 'pinia';

import {
  buildOidcLoginUrl,
  createAdminApi,
  GATEWAY_LOGOUT_PATH,
  resolveAdminApiError,
} from '#/api';

export const ADMIN_PERMISSION_CODES = [
  'access_admin',
  'manage_users',
  'expunge_users',
  'manage_clients',
  'manage_idps',
  'read_audit',
  'view_tenants',
  'manage_tenants',
] as const;

export type AdminPermissionCode = (typeof ADMIN_PERMISSION_CODES)[number];

export type AccessStatus =
  | 'authenticated'
  | 'forbidden'
  | 'unauthenticated'
  | 'unavailable'
  | 'unknown';

export function resolveUserDisplayName(user?: null | User): string {
  const profile = user?.profile;
  return (
    profile?.name?.trim() ||
    profile?.nickname?.trim() ||
    profile?.preferredUsername?.trim() ||
    user?.email?.trim() ||
    user?.userId ||
    '管理员'
  );
}

export const useAuthStore = defineStore('auth', () => {
  const accessStore = useAccessStore();
  const userStore = useUserStore();
  const router = useRouter();

  const accessStatus = ref<AccessStatus>('unknown');
  const currentUser = ref<null | User>(null);
  const permissions = ref<string[]>([]);
  const accessErrorMessage = ref('');
  const logoutLoading = ref(false);

  let inflightAccessPromise: null | Promise<AccessStatus> = null;

  const permissionSet = computed(() => new Set(permissions.value));

  function hasPermission(code: string): boolean {
    return permissionSet.value.has(code);
  }

  function haveSamePermissions(a: string[], b: string[]): boolean {
    if (a.length !== b.length) {
      return false;
    }
    const left = [...a].toSorted();
    const right = [...b].toSorted();
    return left.every((code, index) => code === right[index]);
  }

  function syncUserSnapshot(user: User, nextPermissions?: string[]) {
    currentUser.value = user;
    if (nextPermissions !== undefined) {
      const changed = !haveSamePermissions(permissions.value, nextPermissions);
      permissions.value = [...nextPermissions];
      accessStore.setAccessCodes([...nextPermissions]);
      if (changed && accessStore.isAccessChecked) {
        accessStore.setIsAccessChecked(false);
      }
    }
    const displayName = resolveUserDisplayName(user);
    userStore.setUserInfo({
      avatar: user.profile?.picture?.trim() || '',
      homePath: '/overview',
      realName: displayName,
      roles: ['admin'],
      userId: user.userId || '',
      username: user.email || '',
    });
  }

  function clearMemoryAccess(nextStatus: AccessStatus, errorMsg = '') {
    currentUser.value = null;
    permissions.value = [];
    accessErrorMessage.value = errorMsg;
    accessStatus.value = nextStatus;
    accessStore.setAccessCodes([]);
    accessStore.setAccessToken(null);
    accessStore.setIsAccessChecked(false);
    accessStore.setLoginExpired(false);
    userStore.setUserInfo(null);
  }

  function markUnauthenticated() {
    clearMemoryAccess('unauthenticated');
  }

  async function ensureAccess(force = false): Promise<AccessStatus> {
    if (!force && accessStatus.value === 'authenticated') {
      return 'authenticated';
    }
    if (!force && inflightAccessPromise) {
      return inflightAccessPromise;
    }

    let activePromise: null | Promise<AccessStatus> = null;
    activePromise = (async (): Promise<AccessStatus> => {
      try {
        const response = await createAdminApi().access.GetAccess({});
        const granted = response.permissions ?? [];
        if (!response.user || !granted.includes('access_admin')) {
          clearMemoryAccess(
            'forbidden',
            '当前 Plateau Account Center 账号未获授平台管理员访问权限，请切换管理员账号后再试。',
          );
          return 'forbidden';
        }
        accessErrorMessage.value = '';
        accessStatus.value = 'authenticated';
        syncUserSnapshot(response.user, granted);
        return 'authenticated';
      } catch (error) {
        const resolved = resolveAdminApiError(error);
        if (resolved.category === 'unauthenticated') {
          markUnauthenticated();
          return 'unauthenticated';
        }
        if (resolved.category === 'forbidden') {
          clearMemoryAccess(
            'forbidden',
            '当前 Plateau Account Center 账号未获授平台管理员访问权限，请切换管理员账号后再试。',
          );
          return 'forbidden';
        }
        accessErrorMessage.value = resolved.message;
        accessStatus.value = 'unavailable';
        return 'unavailable';
      } finally {
        if (inflightAccessPromise === activePromise) {
          inflightAccessPromise = null;
        }
      }
    })();

    inflightAccessPromise = activePromise;
    return activePromise;
  }

  async function retryAccess(): Promise<AccessStatus> {
    accessStatus.value = 'unknown';
    return ensureAccess(true);
  }

  function startOidcLogin(
    returnTo?: null | string,
    navigate: (url: string) => void = (url) => window.location.assign(url),
  ) {
    navigate(buildOidcLoginUrl(returnTo));
  }

  function redirectToLogin(
    returnTo?: null | string,
    navigate: (url: string) => void = (url) => window.location.assign(url),
  ) {
    markUnauthenticated();
    const fallbackPath =
      typeof window === 'undefined'
        ? undefined
        : `${window.location.pathname}${window.location.search}`;
    const target =
      returnTo ?? router?.currentRoute?.value?.fullPath ?? fallbackPath;
    startOidcLogin(target, navigate);
  }

  async function logout(
    navigate: (url: string) => void = (url) => window.location.assign(url),
  ) {
    resetAllStores();
    clearMemoryAccess('unauthenticated');
    logoutLoading.value = true;
    navigate(GATEWAY_LOGOUT_PATH);
  }

  function $reset() {
    inflightAccessPromise = null;
    logoutLoading.value = false;
    accessStatus.value = 'unknown';
    currentUser.value = null;
    permissions.value = [];
    accessErrorMessage.value = '';
  }

  return {
    $reset,
    accessErrorMessage,
    accessStatus,
    currentUser,
    ensureAccess,
    hasPermission,
    logout,
    logoutLoading,
    markUnauthenticated,
    permissions,
    permissionSet,
    redirectToLogin,
    retryAccess,
    startOidcLogin,
    syncUserSnapshot,
  };
});
