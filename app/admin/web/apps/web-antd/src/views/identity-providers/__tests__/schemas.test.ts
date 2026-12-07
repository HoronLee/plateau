import { describe, expect, it } from 'vitest';

import {
  applyCursorPage,
  applyPresetToCreateIdpForm,
  buildCreateIdentityProviderRequest,
  buildIdentityProvidersListRequest,
  buildPreviewCallbackUrl,
  buildUpdateIdentityProviderRequest,
  createCursorPagination,
  createInitialCreateIdpFormValues,
  extractEditIdentityProviderFormValues,
  getAutoSignupBadge,
  getEmailLinkingPolicyBadge,
  getIdentityProvidersGridColumns,
  getIdentityProviderStatusBadge,
  getTemplateBadge,
  GOOGLE_OIDC_ISSUER,
  isDeleteIdpIdConfirmed,
  nextCursorPage,
  parseLinkedUserCount,
  prevCursorPage,
  resolveIdentityProviderResourceName,
  resolveIdentityPublicOrigin,
  validateIdentityProviderForm,
  validateOidcIssuer,
} from '../schemas';

describe('buildIdentityProvidersListRequest', () => {
  it('builds AIP-160 filter and orderBy using generated IdentityProviderFields', () => {
    const req = buildIdentityProvidersListRequest(
      {
        keyword: ' google ',
        orderBy: 'update_time_desc',
        status: 'IDENTITY_PROVIDER_STATUS_ACTIVE',
        template: 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
      },
      20,
      'cursor_p2',
    );

    expect(req).toEqual({
      filter:
        '((display_name = "*google*" OR idp_id = "*google*") AND template = IDENTITY_PROVIDER_TEMPLATE_GOOGLE AND status = IDENTITY_PROVIDER_STATUS_ACTIVE)',
      includeTotal: true,
      orderBy: 'update_time desc',
      pageSize: 20,
      pageToken: 'cursor_p2',
    });
  });

  it('defaults to create_time desc and omits empty filters', () => {
    expect(buildIdentityProvidersListRequest({}, 10, '')).toEqual({
      filter: undefined,
      includeTotal: true,
      orderBy: 'create_time desc',
      pageSize: 10,
      pageToken: undefined,
    });
  });
});

describe('preset scenarios and callback URL preview', () => {
  it('initializes Google, GitHub, and Generic OIDC presets with recommended defaults', () => {
    const google = createInitialCreateIdpFormValues('google');
    expect(google).toMatchObject({
      allowAutoSignup: true,
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
      issuer: GOOGLE_OIDC_ISSUER,
      scopes: ['openid', 'profile', 'email'],
      template: 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
    });

    const github = applyPresetToCreateIdpForm(google, 'github');
    expect(github).toMatchObject({
      allowAutoSignup: true,
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
      issuer: '',
      scopes: ['read:user', 'user:email'],
      template: 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
    });

    const oidc = applyPresetToCreateIdpForm(github, 'generic_oidc');
    expect(oidc).toMatchObject({
      allowAutoSignup: true,
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
      issuer: '',
      scopes: ['openid', 'profile', 'email'],
      template: 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC',
    });
  });

  it('derives Identity callback URL from admin origin, loopback port, or explicit Identity origin', () => {
    expect(
      resolveIdentityPublicOrigin('http://admin.plateau.localhost:8080'),
    ).toBe('http://id.plateau.localhost:8080');
    expect(resolveIdentityPublicOrigin('http://127.0.0.1:20022')).toBe(
      'http://127.0.0.1:20000',
    );
    expect(
      resolveIdentityPublicOrigin(
        'https://admin.example.com',
        'https://sso.example.com/',
      ),
    ).toBe('https://sso.example.com');

    const ready = buildPreviewCallbackUrl(' corp-sso ', {
      currentOrigin: 'http://admin.plateau.localhost:8080',
    });
    expect(ready).toMatchObject({
      callbackPath: '/v1/identity/authn/idp/corp-sso/callback',
      canCopy: true,
      previewUrl:
        'http://id.plateau.localhost:8080/v1/identity/authn/idp/corp-sso/callback',
      status: 'ready',
    });

    expect(buildPreviewCallbackUrl('   ').status).toBe('auto_generated');
    expect(buildPreviewCallbackUrl('-Invalid_Slug-').status).toBe('invalid_id');
  });
});

describe('form validation and request builders', () => {
  it('validates OIDC issuer HTTPS requirement, custom idp_id slug, scopes, and secret rules', () => {
    expect(validateOidcIssuer('https://accounts.google.com')).toBeNull();
    expect(validateOidcIssuer('http://id.plateau.localhost:8080')).toBeNull();
    expect(validateOidcIssuer('http://idp.example.com')).toContain('https://');
    expect(validateOidcIssuer('https://idp.example.com?foo=1')).toContain(
      '查询参数',
    );

    const invalidCreate = validateIdentityProviderForm({
      ...createInitialCreateIdpFormValues('generic_oidc'),
      clientId: '   ',
      clientSecret: '',
      displayName: '',
      identityProviderId: '_bad_',
      isCreate: true,
      issuer: 'http://insecure.example.com',
      logoUri: 'http://insecure.example.com/logo.png',
      scopes: ['profile'],
    });
    expect(invalidCreate.displayName).toBeDefined();
    expect(invalidCreate.identityProviderId).toBeDefined();
    expect(invalidCreate.logoUri).toBeDefined();
    expect(invalidCreate.issuer).toBeDefined();
    expect(invalidCreate.clientId).toBeDefined();
    expect(invalidCreate.clientSecret).toBeDefined();
    expect(invalidCreate.scopes).toContain('openid');

    const editWithoutSecretChange = validateIdentityProviderForm({
      ...extractEditIdentityProviderFormValues({
        clientId: 'gh_client_id',
        displayName: 'GitHub',
        scopes: ['read:user', 'user:email'],
        template: 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
      }),
      isCreate: false,
      newClientSecret: '',
      replaceSecretEnabled: false,
    });
    expect(editWithoutSecretChange).toEqual({});

    const editExpandedEmptySecret = validateIdentityProviderForm({
      ...extractEditIdentityProviderFormValues({
        clientId: 'gh_client_id',
        displayName: 'GitHub',
        scopes: ['read:user', 'user:email'],
        template: 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
      }),
      isCreate: false,
      newClientSecret: '   ',
      replaceSecretEnabled: true,
    });
    expect(editExpandedEmptySecret.clientSecret).toBeDefined();
  });

  it('builds CreateIdentityProviderRequest and guards ClientSecret FieldMask on UpdateIdentityProviderRequest', () => {
    const createReq = buildCreateIdentityProviderRequest({
      ...createInitialCreateIdpFormValues('google'),
      allowAutoSignup: false,
      clientId: ' google-client-id ',
      clientSecret: ' google-secret-xyz ',
      customScopesText: 'hd',
      description: '  Google Workspace  ',
      displayName: '  Google 企业登录  ',
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL',
      identityProviderId: ' google ',
      logoUri: ' https://cdn.example.com/google.png ',
    });

    expect(createReq).toEqual({
      identityProvider: {
        allowAutoSignup: false,
        clientId: 'google-client-id',
        clientSecret: 'google-secret-xyz',
        description: 'Google Workspace',
        displayName: 'Google 企业登录',
        emailLinkingPolicy: 'EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL',
        issuer: GOOGLE_OIDC_ISSUER,
        logoUri: 'https://cdn.example.com/google.png',
        scopes: ['openid', 'profile', 'email', 'hd'],
        template: 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
      },
      identityProviderId: 'google',
    });

    const initialEdit = extractEditIdentityProviderFormValues({
      allowAutoSignup: true,
      clientId: 'oidc-client-1',
      description: 'Corp SSO',
      displayName: 'Okta SSO',
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
      idpId: 'corp-sso',
      issuer: 'https://okta.example.com',
      logoUri: 'https://cdn.example.com/okta.png',
      name: 'identityProviders/corp-sso',
      scopes: ['openid', 'profile', 'email', 'groups'],
      template: 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC',
    });

    expect(initialEdit.customScopesText).toBe('groups');

    expect(
      buildUpdateIdentityProviderRequest(
        'identityProviders/corp-sso',
        'W/"etag-1"',
        initialEdit,
        { ...initialEdit },
      ),
    ).toBeNull();

    // 普通编辑：未开启 replaceSecretEnabled 时即使 newClientSecret 有残留字符也绝不加入 updateMask
    const updateWithoutSecret = buildUpdateIdentityProviderRequest(
      'identityProviders/corp-sso',
      'W/"etag-1"',
      initialEdit,
      {
        ...initialEdit,
        allowAutoSignup: false,
        description: '   ',
        displayName: 'Okta Workforce SSO',
        newClientSecret: 'accidental-draft',
        replaceSecretEnabled: false,
      },
    );

    expect(updateWithoutSecret).toEqual({
      identityProvider: {
        allowAutoSignup: false,
        displayName: 'Okta Workforce SSO',
        etag: 'W/"etag-1"',
        name: 'identityProviders/corp-sso',
      },
      updateMask: 'display_name,description,allow_auto_signup',
    });
    expect(updateWithoutSecret?.updateMask).not.toContain('client_secret');

    // 显式展开更换密钥并填入非空新密钥时，client_secret 才纳入 updateMask
    const updateWithSecretRotation = buildUpdateIdentityProviderRequest(
      'identityProviders/corp-sso',
      'W/"etag-2"',
      initialEdit,
      {
        ...initialEdit,
        issuer: 'https://login.example.com',
        newClientSecret: ' rotated-secret-value ',
        replaceSecretEnabled: true,
      },
    );

    expect(updateWithSecretRotation).toEqual({
      identityProvider: {
        clientSecret: 'rotated-secret-value',
        etag: 'W/"etag-2"',
        issuer: 'https://login.example.com',
        name: 'identityProviders/corp-sso',
      },
      updateMask: 'issuer,client_secret',
    });
  });

  it('resolves badges, linked user count, delete confirmation, columns, and shared cursor pagination', () => {
    expect(resolveIdentityProviderResourceName({ idpId: 'github' })).toBe(
      'identityProviders/github',
    );
    expect(getTemplateBadge('IDENTITY_PROVIDER_TEMPLATE_GITHUB')).toMatchObject(
      {
        brandIcon: 'simple-icons:github',
        text: 'GitHub',
      },
    );
    expect(
      getIdentityProviderStatusBadge('IDENTITY_PROVIDER_STATUS_DISABLED').text,
    ).toBe('已停用');
    expect(getAutoSignupBadge(true).text).toBe('自动注册');
    expect(getAutoSignupBadge(false).text).toBe('禁止自动注册');
    expect(
      getEmailLinkingPolicyBadge('EMAIL_LINKING_POLICY_PROMPT_PASSWORD').text,
    ).toBe('验密关联');
    expect(
      getEmailLinkingPolicyBadge(
        'EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL',
      ).text,
    ).toBe('自动关联');

    expect(parseLinkedUserCount('42')).toBe(42);
    expect(parseLinkedUserCount(undefined)).toBe(0);

    expect(isDeleteIdpIdConfirmed(' github ', 'github')).toBe(true);
    expect(isDeleteIdpIdConfirmed('GITHUB', 'github')).toBe(false);

    const cols = getIdentityProvidersGridColumns() ?? [];
    expect(cols).toHaveLength(7);

    const p1 = applyCursorPage(createCursorPagination(20), {
      itemCount: 20,
      nextPageToken: 'next_tok',
      totalSize: '25',
    });
    const p2 = nextCursorPage(p1.state);
    if (!p2) {
      throw new Error('Expected second page cursor state');
    }
    const fallback = applyCursorPage(p2, {
      itemCount: 0,
      nextPageToken: '',
      totalSize: '20',
    });
    expect(fallback.fallbackToPreviousPage).toBe(true);
    expect(prevCursorPage(fallback.state)).toBeNull();
  });
});
