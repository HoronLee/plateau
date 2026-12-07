import {
  createAccountServiceClient,
  createAuthnServiceClient,
  createSessionServiceClient,
} from "@plateau/api/plateau/identity/v1"
import { createHttpClient, createTransport } from "@horonlee/plateau-utils/client"

export function createIdentityApi(signal?: AbortSignal) {
  const transport = createTransport(
    createHttpClient({ service: "identity", cache: "no-store" }),
    {
      signal,
    }
  )

  return {
    account: createAccountServiceClient(transport),
    authn: createAuthnServiceClient(transport),
    session: createSessionServiceClient(transport),
  }
}
