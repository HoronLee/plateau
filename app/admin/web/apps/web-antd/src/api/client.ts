import type {
  AuditService,
  AuthService,
  IdentityProviderService,
  OAuthClientService,
  UserService,
} from '@plateau/api/plateau/admin/v1';

import {
  createAuditServiceClient,
  createAuthServiceClient,
  createIdentityProviderServiceClient,
  createOAuthClientServiceClient,
  createUserServiceClient,
} from '@plateau/api/plateau/admin/v1';
import {
  createHttpClient,
  createTransport,
} from '@servora/plateau-utils/client';

const DEFAULT_RETURN_PATH = '/overview';

export interface AdminApi {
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
    audit: createAuditServiceClient(transport),
    auth: createAuthServiceClient(transport),
    identityProviders: createIdentityProviderServiceClient(transport),
    oauthClients: createOAuthClientServiceClient(transport),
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
    trimmed.includes('\\') ||
    trimmed === '/auth' ||
    trimmed.startsWith('/auth/') ||
    trimmed.startsWith('/v1/')
  ) {
    return DEFAULT_RETURN_PATH;
  }
  return trimmed;
}

export function buildOidcLoginUrl(returnTo?: null | string): string {
  const target = sanitizeReturnTo(returnTo);
  return `/v1/admin/auth/login?return_to=${encodeURIComponent(target)}`;
}
