import type {
  AccessService,
  AuditService,
  AuthService,
  IdentityProviderService,
  OAuthClientService,
  UserService,
} from '@plateau/api/plateau/admin/v1';

import { LOGIN_PATH } from '@vben/constants';

import {
  createAccessServiceClient,
  createAuditServiceClient,
  createAuthServiceClient,
  createIdentityProviderServiceClient,
  createOAuthClientServiceClient,
  createUserServiceClient,
} from '@plateau/api/plateau/admin/v1';
import { createHttpClient, createTransport } from '@servora/proto-utils/client';

const DEFAULT_RETURN_PATH = '/overview';
const DISALLOWED_RETURN_PREFIXES = [
  LOGIN_PATH,
  '/v1',
  '/mcp',
  '/forbidden',
  '/service-unavailable',
];

export interface AdminApi {
  access: AccessService;
  audit: AuditService;
  auth: AuthService;
  identityProviders: IdentityProviderService;
  oauthClients: OAuthClientService;
  users: UserService;
}

export const adminHttpClient = createHttpClient({
  baseURL: '/',
  credentials: 'same-origin',
  retry: 0,
  service: 'admin',
  timeout: 10_000,
});

export function createAdminApi(signal?: AbortSignal): AdminApi {
  const transport = createTransport(adminHttpClient, { signal });
  return {
    access: createAccessServiceClient(transport),
    audit: createAuditServiceClient(transport),
    auth: createAuthServiceClient(transport),
    identityProviders: createIdentityProviderServiceClient(transport),
    oauthClients: createOAuthClientServiceClient(transport),
    users: createUserServiceClient(transport),
  };
}

export function sanitizeReturnTo(returnTo?: null | string): string {
  const trimmed = returnTo?.trim() ?? '';
  const pathname = trimmed.split(/[?#]/, 1)[0]?.toLowerCase() ?? '';
  // 管理页面只使用普通路径段，拒绝协议相对地址、编码分隔符和路径穿越。
  if (
    !/^\/(?:[\w-]+\/)*[\w-]*$/.test(pathname) ||
    /[\p{Cc}\\]/u.test(trimmed) ||
    DISALLOWED_RETURN_PREFIXES.some(
      (prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`),
    )
  ) {
    return DEFAULT_RETURN_PATH;
  }
  return trimmed;
}

export function buildOidcLoginUrl(returnTo?: null | string): string {
  const query = new URLSearchParams({ return_to: sanitizeReturnTo(returnTo) });
  return `/v1/admin/auth/login?${query}`;
}
