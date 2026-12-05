import type { AdminApi } from '#/api/client';

import { beforeEach, describe, expect, it, vi } from 'vitest';

import * as apiModule from '#/api';

import {
  buildUserIdsOrFilter,
  formatUserSummary,
  lookupUsersIntoCache,
  USER_LOOKUP_BATCH_SIZE,
} from '../user-lookup';

const listUsersMock = vi.fn();

describe('tenant user lookup helper', () => {
  beforeEach(() => {
    listUsersMock.mockReset();
    vi.spyOn(apiModule, 'createAdminApi').mockReturnValue({
      access: {} as AdminApi['access'],
      audit: {} as AdminApi['audit'],
      identityProviders: {} as AdminApi['identityProviders'],
      oauthClients: {} as AdminApi['oauthClients'],
      tenants: {} as AdminApi['tenants'],
      users: {
        ListUsers: listUsersMock,
      } as unknown as AdminApi['users'],
    });
  });

  it('skips lookup completely when operator lacks manage_users permission', async () => {
    const initial = {};
    const result = await lookupUsersIntoCache({
      cache: initial,
      canManageUsers: false,
      ids: ['u-1', 'u-2'],
    });
    expect(result).toBe(initial);
    expect(listUsersMock).not.toHaveBeenCalled();
  });

  it('builds OR filters, caches hits and misses, and batches above 50 ids', async () => {
    expect(buildUserIdsOrFilter(['u-1'])).toBe('user_id = "u-1"');
    expect(buildUserIdsOrFilter(['u-1', 'u-2'])).toBe(
      '(user_id = "u-1" OR user_id = "u-2")',
    );

    const ids = Array.from(
      { length: USER_LOOKUP_BATCH_SIZE + 2 },
      (_, idx) => `u-${idx + 1}`,
    );
    listUsersMock.mockResolvedValueOnce({
      users: [
        {
          email: 'alice@example.com',
          profile: { name: 'Alice' },
          userId: 'u-1',
        },
        {
          deleteTime: '2026-12-01T00:00:00Z',
          email: 'deleted@example.com',
          userId: 'u-2',
        },
      ],
    });
    listUsersMock.mockResolvedValueOnce({
      users: [{ email: 'bob@example.com', userId: 'u-51' }],
    });

    const first = await lookupUsersIntoCache({
      cache: {},
      canManageUsers: true,
      ids,
    });
    expect(listUsersMock).toHaveBeenCalledTimes(2);
    expect(listUsersMock.mock.calls[0]?.[0]).toMatchObject({
      pageSize: USER_LOOKUP_BATCH_SIZE,
      showDeleted: true,
    });
    expect(listUsersMock.mock.calls[1]?.[0]).toMatchObject({
      pageSize: 2,
      showDeleted: true,
    });

    expect(formatUserSummary('u-1', first)).toEqual({
      isDeleted: false,
      primary: 'alice@example.com',
      resolved: true,
      secondary: 'Alice',
    });
    expect(formatUserSummary('u-2', first)).toEqual({
      isDeleted: true,
      primary: 'deleted@example.com',
      resolved: true,
      secondary: 'u-2',
    });
    // Missing user was recorded as null so subsequent calls do not refetch it
    expect(first['u-3']).toBeNull();
    expect(formatUserSummary('u-3', first)).toEqual({
      isDeleted: false,
      primary: 'u-3',
      resolved: false,
      secondary: '',
    });

    // Re-running with cached ids does not trigger extra requests
    listUsersMock.mockClear();
    await lookupUsersIntoCache({
      cache: first,
      canManageUsers: true,
      ids: ['u-1', 'u-3', 'u-51'],
    });
    expect(listUsersMock).not.toHaveBeenCalled();
  });

  it('degrades silently when Identity ListUsers fails', async () => {
    listUsersMock.mockRejectedValueOnce(new Error('503 unavailable'));
    const cache = await lookupUsersIntoCache({
      cache: {},
      canManageUsers: true,
      ids: ['u-9'],
    });
    expect(formatUserSummary('u-9', cache)).toEqual({
      isDeleted: false,
      primary: 'u-9',
      resolved: false,
      secondary: '',
    });
  });
});
