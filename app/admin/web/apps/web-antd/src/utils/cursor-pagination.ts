import type { CursorPaginationState } from '@servora/plateau-utils/crud';

import {
  applyCursorPage,
  createCursorPagination,
  nextCursorPage,
  prevCursorPage,
} from '@servora/plateau-utils/crud';

export type { CursorPaginationState };

export function createInitialCursorState(pageSize = 20): CursorPaginationState {
  return createCursorPagination(pageSize);
}

export function applyCursorPageResult(
  state: CursorPaginationState,
  itemsCount: number,
  nextPageToken: string | undefined,
  totalSize: string | undefined,
): { fallbackToPreviousPage: boolean; state: CursorPaginationState } {
  return applyCursorPage(state, {
    itemCount: itemsCount,
    nextPageToken,
    totalSize,
  });
}

export function stepCursorNext(
  state: CursorPaginationState,
): CursorPaginationState | null {
  return nextCursorPage(state);
}

export function stepCursorPrev(
  state: CursorPaginationState,
): CursorPaginationState | null {
  return prevCursorPage(state);
}

export function isLoopbackHost(hostname: string): boolean {
  const lower = hostname.trim().toLowerCase();
  if (!lower) {
    return false;
  }
  if (
    lower === 'localhost' ||
    lower.endsWith('.localhost') ||
    lower === '[::1]' ||
    lower === '::1'
  ) {
    return true;
  }
  return /^127(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}$/.test(lower);
}

export function normalizeSafeHttpImageUrl(raw?: null | string): string {
  const trimmed = raw?.trim() ?? '';
  if (!trimmed || trimmed.includes('*') || trimmed.includes('#')) {
    return '';
  }
  try {
    const parsed = new URL(trimmed);
    const protocol = parsed.protocol.toLowerCase();
    if (protocol === 'https:' && parsed.hostname) {
      return trimmed;
    }
    if (protocol === 'http:' && isLoopbackHost(parsed.hostname)) {
      return trimmed;
    }
    return '';
  } catch {
    return '';
  }
}

export function validateLogoUri(raw: string): null | string {
  const uri = raw.trim();
  if (!uri) {
    return null;
  }
  if (uri.includes('*') || uri.includes('#')) {
    return '图标 URL 不能包含通配符 * 或 #fragment 片段';
  }
  let parsed: URL;
  try {
    parsed = new URL(uri);
  } catch {
    return '请输入合法的完整图标 URL（如 https://example.com/logo.png）';
  }
  const protocol = parsed.protocol.toLowerCase();
  if (protocol === 'https:' && parsed.hostname) {
    return null;
  }
  if (protocol === 'http:' && isLoopbackHost(parsed.hostname)) {
    return null;
  }
  return '图标 URL 必须使用 https://（仅本地回环地址允许使用 http://）';
}

export function formatSecretPrefixMask(secretPrefix?: null | string): string {
  const clean = secretPrefix?.trim() ?? '';
  if (!clean) {
    return '••••••••';
  }
  if (clean.endsWith('••••') || clean.endsWith('*')) {
    return clean;
  }
  return `${clean}••••`;
}
