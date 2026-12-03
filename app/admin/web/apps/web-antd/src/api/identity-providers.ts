/* cspell:ignore idp */
import type {
  CreateIdentityProviderRequest,
  DeleteIdentityProviderRequest,
  DisableIdentityProviderRequest,
  EnableIdentityProviderRequest,
  GetIdentityProviderRequest,
  IdentityProviderService,
  ListIdentityProvidersRequest,
  ListIdentityProvidersResponse,
  UpdateIdentityProviderRequest,
} from '@plateau/api/plateau/admin/idp/v1';
import type { IdentityProvider } from '@plateau/api/plateau/identity/v1';

import { createAdminApi } from './client';

export function createIdentityProvidersApi(
  signal?: AbortSignal,
): IdentityProviderService {
  return createAdminApi(signal).identityProviders;
}

export function listIdentityProviders(
  request: ListIdentityProvidersRequest,
  signal?: AbortSignal,
): Promise<ListIdentityProvidersResponse> {
  return createIdentityProvidersApi(signal).ListIdentityProviders(request);
}

export function getIdentityProvider(
  request: GetIdentityProviderRequest,
  signal?: AbortSignal,
): Promise<IdentityProvider> {
  return createIdentityProvidersApi(signal).GetIdentityProvider(request);
}

export function createIdentityProvider(
  request: CreateIdentityProviderRequest,
  signal?: AbortSignal,
): Promise<IdentityProvider> {
  return createIdentityProvidersApi(signal).CreateIdentityProvider(request);
}

export function updateIdentityProvider(
  request: UpdateIdentityProviderRequest,
  signal?: AbortSignal,
): Promise<IdentityProvider> {
  return createIdentityProvidersApi(signal).UpdateIdentityProvider(request);
}

export function disableIdentityProvider(
  request: DisableIdentityProviderRequest,
  signal?: AbortSignal,
): Promise<IdentityProvider> {
  return createIdentityProvidersApi(signal).DisableIdentityProvider(request);
}

export function enableIdentityProvider(
  request: EnableIdentityProviderRequest,
  signal?: AbortSignal,
): Promise<IdentityProvider> {
  return createIdentityProvidersApi(signal).EnableIdentityProvider(request);
}

export function deleteIdentityProvider(
  request: DeleteIdentityProviderRequest,
  signal?: AbortSignal,
): Promise<Record<never, never>> {
  return createIdentityProvidersApi(signal).DeleteIdentityProvider(request);
}
