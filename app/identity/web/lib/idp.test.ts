import assert from "node:assert/strict"
import test from "node:test"

import {
  buildIdpLinkStartUrl,
  buildIdpLoginStartUrl,
  canUnlinkExternalIdentity,
  emailsMatchForConfirmation,
  filterAutoSignupProviders,
  resolveIdpDisplayName,
} from "./idp.ts"

test("resolveIdpDisplayName prefers displayName then preset template then idpId", () => {
  assert.equal(
    resolveIdpDisplayName({
      idpId: "corp-sso",
      displayName: " 企业统一登录 ",
      template: "IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC",
    }),
    "企业统一登录"
  )
  assert.equal(
    resolveIdpDisplayName({
      idpId: "google",
      displayName: "   ",
      template: "IDENTITY_PROVIDER_TEMPLATE_GOOGLE",
    }),
    "Google"
  )
  assert.equal(
    resolveIdpDisplayName({
      idpId: "gh",
      template: "IDENTITY_PROVIDER_TEMPLATE_GITHUB",
    }),
    "GitHub"
  )
  assert.equal(
    resolveIdpDisplayName({
      idpId: "custom-oidc",
      template: "IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC",
    }),
    "custom-oidc"
  )
  assert.equal(resolveIdpDisplayName(null, "外部账号"), "外部账号")
})

test("buildIdpLoginStartUrl and buildIdpLinkStartUrl encode path and query parameters", () => {
  assert.equal(
    buildIdpLoginStartUrl("google", "flow_123"),
    "/v1/identity/authn/idp/google/start?flow=flow_123"
  )
  assert.equal(
    buildIdpLoginStartUrl("corp sso", "flow/1"),
    "/v1/identity/authn/idp/corp%20sso/start?flow=flow%2F1"
  )
  assert.equal(
    buildIdpLinkStartUrl("github"),
    "/v1/identity/authn/idp/github/start?intent=link"
  )
})

test("filterAutoSignupProviders keeps only active entries with allowAutoSignup enabled", () => {
  const filtered = filterAutoSignupProviders([
    {
      idpId: "google",
      displayName: "Google",
      allowAutoSignup: true,
    },
    {
      idpId: "corp-sso",
      displayName: "企业 SSO",
      allowAutoSignup: false,
    },
    {
      idpId: "   ",
      displayName: "Invalid",
      allowAutoSignup: true,
    },
    {
      idpId: "github",
      displayName: "GitHub",
      allowAutoSignup: true,
    },
  ])
  assert.deepEqual(
    filtered.map((item) => item.idpId),
    ["google", "github"]
  )
  assert.deepEqual(filterAutoSignupProviders(undefined), [])
})

test("canUnlinkExternalIdentity enforces sole login method lockout protection", () => {
  assert.equal(canUnlinkExternalIdentity(false, 0), false)
  assert.equal(canUnlinkExternalIdentity(false, 1), false)
  assert.equal(canUnlinkExternalIdentity(false, 2), true)
  assert.equal(canUnlinkExternalIdentity(true, 1), true)
  assert.equal(canUnlinkExternalIdentity(true, 0), true)
})

test("emailsMatchForConfirmation compares trimmed case-insensitive NFC emails", () => {
  assert.equal(
    emailsMatchForConfirmation("  Alice@Example.com ", "alice@example.com"),
    true
  )
  assert.equal(
    emailsMatchForConfirmation("bob@example.com", "alice@example.com"),
    false
  )
  assert.equal(emailsMatchForConfirmation("", "alice@example.com"), false)
})
