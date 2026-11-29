export interface CursorPaginationState {
  currentPageIndex: number;
  cursorStack: string[];
  nextPageToken: string;
  pageSize: number;
  totalSize: number;
}

export function createInitialCursorState(pageSize = 20): CursorPaginationState {
  return {
    currentPageIndex: 0,
    cursorStack: [''],
    nextPageToken: '',
    pageSize,
    totalSize: 0,
  };
}

export function applyCursorPageResult(
  state: CursorPaginationState,
  itemsCount: number,
  nextPageToken: string | undefined,
  totalSize: string | undefined,
): { fallbackToPreviousPage: boolean; state: CursorPaginationState } {
  const parsedTotal = Number.parseInt(totalSize ?? '0', 10);
  const safeTotal =
    Number.isFinite(parsedTotal) && parsedTotal >= 0 ? parsedTotal : 0;

  if (itemsCount === 0 && state.currentPageIndex > 0) {
    const prevIndex = state.currentPageIndex - 1;
    return {
      fallbackToPreviousPage: true,
      state: {
        ...state,
        currentPageIndex: prevIndex,
        cursorStack: state.cursorStack.slice(0, prevIndex + 1),
        nextPageToken: '',
        totalSize: safeTotal,
      },
    };
  }

  return {
    fallbackToPreviousPage: false,
    state: {
      ...state,
      nextPageToken: nextPageToken ?? '',
      totalSize: safeTotal,
    },
  };
}

export function stepCursorNext(
  state: CursorPaginationState,
): CursorPaginationState | null {
  if (!state.nextPageToken) {
    return null;
  }
  const nextIndex = state.currentPageIndex + 1;
  const nextStack = state.cursorStack.slice(0, nextIndex);
  nextStack.push(state.nextPageToken);
  return {
    ...state,
    currentPageIndex: nextIndex,
    cursorStack: nextStack,
    nextPageToken: '',
  };
}

export function stepCursorPrev(
  state: CursorPaginationState,
): CursorPaginationState | null {
  if (state.currentPageIndex <= 0) {
    return null;
  }
  return {
    ...state,
    currentPageIndex: state.currentPageIndex - 1,
    nextPageToken: '',
  };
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
