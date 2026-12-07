import type {
  AccessService,
  AuditService,
  IdentityProviderService,
  OAuthClientService,
  TenantService,
  UserService,
} from '@plateau/api/plateau/admin/v1';

import {
  createHttpClient,
  createTransport,
} from '@horonlee/plateau-utils/client';
import {
  createAccessServiceClient,
  createAuditServiceClient,
  createIdentityProviderServiceClient,
  createOAuthClientServiceClient,
  createTenantServiceClient,
  createUserServiceClient,
} from '@plateau/api/plateau/admin/v1';

export const GATEWAY_LOGOUT_PATH = '/oauth2/logout';

const DEFAULT_RETURN_PATH = '/overview';
const DISALLOWED_RETURN_PREFIXES = [
  '/auth',
  '/oauth2',
  '/forbidden',
  '/service-unavailable',
];

export interface AdminApi {
  access: AccessService;
  audit: AuditService;
  identityProviders: IdentityProviderService;
  oauthClients: OAuthClientService;
  tenants: TenantService;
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
    identityProviders: createIdentityProviderServiceClient(transport),
    oauthClients: createOAuthClientServiceClient(transport),
    tenants: createTenantServiceClient(transport),
    users: createUserServiceClient(transport),
  };
}

export function sanitizeReturnTo(returnTo?: null | string): string {
  if (!returnTo) {
    return DEFAULT_RETURN_PATH;
  }
  const trimmed = returnTo.trim();
  if (
    !trimmed.startsWith('/') ||
    trimmed.startsWith('//') ||
    trimmed.includes('\\')
  ) {
    return DEFAULT_RETURN_PATH;
  }
  const pathname = trimmed.split(/[?#]/, 1)[0] ?? trimmed;
  if (
    pathname.startsWith('/v1/') ||
    DISALLOWED_RETURN_PREFIXES.some(
      (prefix) => pathname === prefix || pathname.startsWith(`${prefix}/`),
    )
  ) {
    return DEFAULT_RETURN_PATH;
  }
  return trimmed;
}

export function buildOidcLoginUrl(returnTo?: null | string): string {
  if (!returnTo?.trim()) {
    return '/';
  }
  return sanitizeReturnTo(returnTo);
}
