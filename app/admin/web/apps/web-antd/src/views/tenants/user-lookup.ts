import type { User } from '@plateau/api/plateau/identity/v1';

import { buildFilter } from '@horonlee/plateau-utils/crud';
import { UserFields } from '@plateau/api/plateau/identity/v1/user.crud';

import { createAdminApi } from '#/api';
import { resolveUserDisplayName } from '#/store';

// crud AIP-160 单个 filter 表达式最多允许 64 个 OR 项，按 50 分批留出安全余量。
export const USER_LOOKUP_BATCH_SIZE = 50;

export interface UserDisplaySummary {
  isDeleted: boolean;
  primary: string;
  resolved: boolean;
  secondary: string;
}

export function buildUserIdsOrFilter(userIds: readonly string[]): string {
  const clauses = userIds.map((id) => ({
    field: UserFields.userId,
    operator: '=' as const,
    value: id,
  }));
  const [first] = clauses;
  if (clauses.length === 1 && first) {
    return buildFilter(UserFields, first) ?? '';
  }
  return buildFilter(UserFields, { or: clauses }) ?? '';
}

export function normalizeUniqueUserIds(
  ids: Iterable<null | string | undefined>,
): string[] {
  const seen = new Set<string>();
  for (const raw of ids) {
    const trimmed = raw?.trim();
    if (trimmed) {
      seen.add(trimmed);
    }
  }
  return [...seen];
}

export function formatUserSummary(
  userId: string | undefined,
  cache: Readonly<Record<string, null | undefined | User>>,
): UserDisplaySummary {
  const cleanId = userId?.trim() ?? '';
  if (!cleanId) {
    return {
      isDeleted: false,
      primary: '—',
      resolved: false,
      secondary: '',
    };
  }
  const user = cache[cleanId];
  if (!user) {
    return {
      isDeleted: false,
      primary: cleanId,
      resolved: false,
      secondary: '',
    };
  }
  const email = user.email?.trim() ?? '';
  const displayName = resolveUserDisplayName(user);
  const primary = email || displayName;
  const secondary = email && displayName !== email ? displayName : cleanId;
  return {
    isDeleted: Boolean(user.deleteTime),
    primary,
    resolved: true,
    secondary,
  };
}

export async function lookupUsersIntoCache(options: {
  cache: Record<string, null | User>;
  canManageUsers: boolean;
  ids: Iterable<null | string | undefined>;
  signal?: AbortSignal;
}): Promise<Record<string, null | User>> {
  const { cache, canManageUsers, ids, signal } = options;
  if (!canManageUsers) {
    return cache;
  }

  const pending = normalizeUniqueUserIds(ids).filter((id) => !(id in cache));
  if (pending.length === 0) {
    return cache;
  }

  const nextCache: Record<string, null | User> = { ...cache };
  const usersApi = createAdminApi(signal).users;

  for (let i = 0; i < pending.length; i += USER_LOOKUP_BATCH_SIZE) {
    if (signal?.aborted) {
      return nextCache;
    }
    const batch = pending.slice(i, i + USER_LOOKUP_BATCH_SIZE);
    try {
      const response = await usersApi.ListUsers({
        filter: buildUserIdsOrFilter(batch),
        pageSize: batch.length,
        showDeleted: true,
      });
      const returnedIds = new Set<string>();
      for (const user of response.users ?? []) {
        const uid = user.userId?.trim();
        if (uid) {
          nextCache[uid] = user;
          returnedIds.add(uid);
        }
      }
      for (const id of batch) {
        if (!returnedIds.has(id)) {
          nextCache[id] = null;
        }
      }
    } catch {
      // Identity 暂时不可用或权限不足时优雅降级，不中断主视图渲染。
      return nextCache;
    }
  }

  return nextCache;
}
