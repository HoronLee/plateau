/* cspell:ignore idp idps zitadel */
import type {
  CreateIdentityProviderRequest,
  ListIdentityProvidersRequest,
  UpdateIdentityProviderRequest,
} from '@plateau/api/plateau/admin/idp/v1';
import type {
  EmailLinkingPolicy,
  IdentityProvider,
  IdentityProviderStatus,
  IdentityProviderTemplate,
} from '@plateau/api/plateau/iam/idp/v1';
import type { FilterExpression } from '@servora/plateau-utils/crud';

import type { VbenFormSchema } from '#/adapter/form';
import type { VxeTableGridOptions } from '#/adapter/vxe-table';

import {
  IdentityProviderFields,
  IdentityProviderName,
  IdentityProviderUpdateFields,
} from '@plateau/api/plateau/iam/idp/v1/idp.crud';
import {
  buildFilter,
  buildOrderBy,
  filterContains,
  makeUpdateMask,
  rawFilterValue,
} from '@servora/plateau-utils/crud';

import { isLoopbackHost, validateLogoUri } from '#/utils/cursor-pagination';

export type { CursorPaginationState } from '#/utils/cursor-pagination';
export {
  applyCursorPageResult,
  createInitialCursorState,
  formatSecretPrefixMask,
  isLoopbackHost,
  normalizeSafeHttpImageUrl,
  stepCursorNext,
  stepCursorPrev,
  validateLogoUri,
} from '#/utils/cursor-pagination';

export const IDP_ID_PATTERN = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

export const GOOGLE_OIDC_ISSUER = 'https://accounts.google.com';

export type IdentityProviderPresetKey = 'generic_oidc' | 'github' | 'google';

export type IdentityProviderSortOption =
  | 'create_time_asc'
  | 'create_time_desc'
  | 'update_time_asc'
  | 'update_time_desc';

export interface IdentityProvidersSearchFormValues {
  keyword?: string;
  orderBy?: IdentityProviderSortOption;
  status?: '' | IdentityProviderStatus;
  template?: '' | IdentityProviderTemplate;
}

export interface IdentityProviderPresetDefinition {
  allowAutoSignup: boolean;
  badgeText: string;
  brandIcon: string;
  defaultDisplayNamePlaceholder: string;
  defaultIssuer: string;
  defaultScopes: readonly string[];
  description: string;
  emailLinkingPolicy: EmailLinkingPolicy;
  key: IdentityProviderPresetKey;
  suggestedIdpId: string;
  template: IdentityProviderTemplate;
  title: string;
}

export interface ScopeOptionDefinition {
  description: string;
  label: string;
  required?: boolean;
  value: string;
}

export interface CallbackUrlPreview {
  callbackPath: string;
  canCopy: boolean;
  hint: string;
  previewUrl: string;
  status: 'auto_generated' | 'invalid_id' | 'ready';
}

export interface CreateIdentityProviderFormValues {
  allowAutoSignup: boolean;
  clientId: string;
  clientSecret: string;
  customScopesText: string;
  description: string;
  displayName: string;
  emailLinkingPolicy: EmailLinkingPolicy;
  identityProviderId: string;
  issuer: string;
  logoUri: string;
  preset: IdentityProviderPresetKey;
  scopes: string[];
  template: IdentityProviderTemplate;
}

export interface EditIdentityProviderFormValues {
  allowAutoSignup: boolean;
  clientId: string;
  customScopesText: string;
  description: string;
  displayName: string;
  emailLinkingPolicy: EmailLinkingPolicy;
  issuer: string;
  logoUri: string;
  newClientSecret: string;
  replaceSecretEnabled: boolean;
  scopes: string[];
  template: IdentityProviderTemplate;
}

export type IdentityProviderFormErrors = Partial<
  Record<
    | 'clientId'
    | 'clientSecret'
    | 'displayName'
    | 'identityProviderId'
    | 'issuer'
    | 'logoUri'
    | 'scopes',
    string
  >
>;

export const STANDARD_IDP_OIDC_SCOPES: readonly ScopeOptionDefinition[] = [
  {
    description: '获取唯一外部身份标识（sub）与标准 ID Token',
    label: 'openid（核心身份）',
    required: true,
    value: 'openid',
  },
  {
    description: '获取用户姓名、昵称与头像资料用于首次创建回填',
    label: 'profile（个人资料）',
    value: 'profile',
  },
  {
    description: '获取用户邮箱与已验证状态（自动注册与邮箱关联必需）',
    label: 'email（电子邮箱）',
    value: 'email',
  },
] as const;

export const GITHUB_IDP_OAUTH_SCOPES: readonly ScopeOptionDefinition[] = [
  {
    description: '读取 GitHub 账号数字 ID、登录名、显示名与头像',
    label: 'read:user（基础资料）',
    value: 'read:user',
  },
  {
    description: '读取 GitHub 已验证主邮箱（支持隐藏公开邮箱的账号登录）',
    label: 'user:email（已验证邮箱）',
    value: 'user:email',
  },
] as const;

export const EMAIL_LINKING_POLICY_OPTIONS: ReadonlyArray<{
  description: string;
  label: string;
  value: EmailLinkingPolicy;
}> = [
  {
    description:
      '外部已验证邮箱命中本地已有账号时，要求用户输入一次本地密码确认后再完成绑定（默认推荐，防止外部身份源失守导致账号被接管）。',
    label: '验密关联（PROMPT_PASSWORD · 推荐）',
    value: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
  },
  {
    description:
      '核实上游返回 email_verified = true 后直接关联同名邮箱账号并完成登录（仅建议对受组织严格管控的企业内部身份源开启）。',
    label: '自动关联（AUTO_LINK_VERIFIED_EMAIL）',
    value: 'EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL',
  },
] as const;

const GOOGLE_PRESET: IdentityProviderPresetDefinition = {
  allowAutoSignup: true,
  badgeText: '标准 OIDC · 官方预设',
  brandIcon: 'simple-icons:google',
  defaultDisplayNamePlaceholder: '例如：Google 登录',
  defaultIssuer: GOOGLE_OIDC_ISSUER,
  defaultScopes: ['openid', 'profile', 'email'],
  description:
    '对接 Google Workspace 或个人 Google 账号，自动固定官方 Discovery 签发方并启用 PKCE S256。',
  emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
  key: 'google',
  suggestedIdpId: 'google',
  template: 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
  title: 'Google',
};

export const IDENTITY_PROVIDER_PRESETS: readonly IdentityProviderPresetDefinition[] =
  [
    GOOGLE_PRESET,
    {
      allowAutoSignup: true,
      badgeText: 'OAuth 2.0 · 专用适配',
      brandIcon: 'simple-icons:github',
      defaultDisplayNamePlaceholder: '例如：GitHub 登录',
      defaultIssuer: '',
      defaultScopes: ['read:user', 'user:email'],
      description:
        '对接 GitHub OAuth App，通过官方 REST API 自动提取不可变数字 ID 与已验证主邮箱。',
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
      key: 'github',
      suggestedIdpId: 'github',
      template: 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
      title: 'GitHub',
    },
    {
      allowAutoSignup: true,
      badgeText: 'OpenID Connect 1.0',
      brandIcon: 'lucide:globe-lock',
      defaultDisplayNamePlaceholder: '例如：企业统一身份认证（SSO）',
      defaultIssuer: '',
      defaultScopes: ['openid', 'profile', 'email'],
      description:
        '对接任意符合 OIDC Discovery 1.0 规范的企业身份源（如 Okta、Keycloak、ZITADEL、Entra ID）。',
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
      key: 'generic_oidc',
      suggestedIdpId: 'corp-sso',
      template: 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC',
      title: '通用 OIDC',
    },
  ] as const;

const VALID_FILTER_TEMPLATES: Partial<Record<IdentityProviderTemplate, true>> =
  {
    IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC: true,
    IDENTITY_PROVIDER_TEMPLATE_GITHUB: true,
    IDENTITY_PROVIDER_TEMPLATE_GOOGLE: true,
  };

const VALID_FILTER_STATUSES: Partial<Record<IdentityProviderStatus, true>> = {
  IDENTITY_PROVIDER_STATUS_ACTIVE: true,
  IDENTITY_PROVIDER_STATUS_DISABLED: true,
};

export function getIdentityProviderPreset(
  key: IdentityProviderPresetKey,
): IdentityProviderPresetDefinition {
  const found = IDENTITY_PROVIDER_PRESETS.find((item) => item.key === key);
  return found ?? GOOGLE_PRESET;
}

export function isOidcTemplate(
  template?: IdentityProviderTemplate | null,
): boolean {
  return (
    template === 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE' ||
    template === 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC'
  );
}

export function isEditableIssuerTemplate(
  template?: IdentityProviderTemplate | null,
): boolean {
  return template === 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC';
}

export function getScopeOptionsForTemplate(
  template?: IdentityProviderTemplate | null,
): readonly ScopeOptionDefinition[] {
  if (template === 'IDENTITY_PROVIDER_TEMPLATE_GITHUB') {
    return GITHUB_IDP_OAUTH_SCOPES;
  }
  return STANDARD_IDP_OIDC_SCOPES;
}

export function resolveIdentityProviderResourceName(
  provider: Pick<IdentityProvider, 'idpId' | 'name'>,
): string {
  if (provider.name?.trim()) {
    return provider.name.trim();
  }
  return IdentityProviderName.format({
    identity_provider: provider.idpId ?? '',
  });
}

export function resolveIdentityProviderDisplayName(
  provider?: null | Pick<IdentityProvider, 'displayName' | 'idpId'>,
): string {
  return (
    provider?.displayName?.trim() ||
    provider?.idpId?.trim() ||
    '未命名身份提供商'
  );
}

export function getTemplateBrandIcon(
  template?: IdentityProviderTemplate | null,
): string {
  switch (template) {
    case 'IDENTITY_PROVIDER_TEMPLATE_GITHUB': {
      return 'simple-icons:github';
    }
    case 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE': {
      return 'simple-icons:google';
    }
    default: {
      return 'lucide:globe-lock';
    }
  }
}

export function getTemplateBadge(template?: IdentityProviderTemplate | null): {
  brandIcon: string;
  color: string;
  protocolLabel: string;
  text: string;
} {
  switch (template) {
    case 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC': {
      return {
        brandIcon: 'lucide:globe-lock',
        color: 'cyan',
        protocolLabel: 'OIDC 1.0',
        text: '通用 OIDC',
      };
    }
    case 'IDENTITY_PROVIDER_TEMPLATE_GITHUB': {
      return {
        brandIcon: 'simple-icons:github',
        color: 'geekblue',
        protocolLabel: 'OAuth 2.0',
        text: 'GitHub',
      };
    }
    case 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE': {
      return {
        brandIcon: 'simple-icons:google',
        color: 'blue',
        protocolLabel: 'OIDC',
        text: 'Google',
      };
    }
    default: {
      return {
        brandIcon: 'lucide:globe-lock',
        color: 'default',
        protocolLabel: '未知协议',
        text: '未指定模板',
      };
    }
  }
}

export function getIdentityProviderStatusBadge(
  status?: IdentityProviderStatus | null,
): {
  color: string;
  text: string;
} {
  switch (status) {
    case 'IDENTITY_PROVIDER_STATUS_ACTIVE': {
      return { color: 'success', text: '启用' };
    }
    case 'IDENTITY_PROVIDER_STATUS_DISABLED': {
      return { color: 'error', text: '已停用' };
    }
    default: {
      return { color: 'default', text: '未知' };
    }
  }
}

export function getAutoSignupBadge(allowAutoSignup?: boolean | null): {
  color: string;
  text: string;
} {
  if (allowAutoSignup) {
    return { color: 'green', text: '自动注册' };
  }
  return { color: 'default', text: '禁止自动注册' };
}

export function getEmailLinkingPolicyBadge(
  policy?: EmailLinkingPolicy | null,
): {
  color: string;
  text: string;
} {
  if (policy === 'EMAIL_LINKING_POLICY_AUTO_LINK_VERIFIED_EMAIL') {
    return { color: 'gold', text: '自动关联' };
  }
  return { color: 'blue', text: '验密关联' };
}

export function parseLinkedUserCount(linkedUserCount?: null | string): number {
  const parsed = Number.parseInt(linkedUserCount ?? '0', 10);
  return Number.isFinite(parsed) && parsed >= 0 ? parsed : 0;
}

export function resolveIamPublicOrigin(
  currentOrigin?: null | string,
  configuredIamOrigin?: null | string,
): string {
  const explicit = configuredIamOrigin?.trim();
  if (explicit) {
    return explicit.replace(/\/+$/, '');
  }

  const rawCurrent = currentOrigin?.trim();
  if (!rawCurrent) {
    return '';
  }

  try {
    const parsed = new URL(rawCurrent);
    const lowerHost = parsed.hostname.toLowerCase();
    if (lowerHost.startsWith('admin.')) {
      parsed.hostname = `iam.${parsed.hostname.slice('admin.'.length)}`;
      return parsed.origin;
    }
    if (
      isLoopbackHost(lowerHost) &&
      (parsed.port === '10012' || parsed.port === '10010')
    ) {
      parsed.port = '10000';
      return parsed.origin;
    }
    return parsed.origin;
  } catch {
    return '';
  }
}

export function buildPreviewCallbackUrl(
  rawIdpId: string,
  options?: {
    configuredIamOrigin?: null | string;
    currentOrigin?: null | string;
  },
): CallbackUrlPreview {
  const trimmed = rawIdpId.trim();
  if (!trimmed) {
    return {
      callbackPath: '/v1/iam/authn/idp/<自动生成 ID>/callback',
      canCopy: false,
      hint: '当前未指定自定义标识，创建成功后系统将自动生成唯一短 ID，并自动打开详情页展示权威回调地址供一键复制。',
      previewUrl: '',
      status: 'auto_generated',
    };
  }

  if (!IDP_ID_PATTERN.test(trimmed)) {
    return {
      callbackPath: '',
      canCopy: false,
      hint: '请先修正自定义标识格式（1–63 位小写字母、数字或连字符，且首尾为字母或数字）后再预览回调地址。',
      previewUrl: '',
      status: 'invalid_id',
    };
  }

  const callbackPath = `/v1/iam/authn/idp/${trimmed}/callback`;
  const iamOrigin = resolveIamPublicOrigin(
    options?.currentOrigin,
    options?.configuredIamOrigin,
  );
  const previewUrl = iamOrigin ? `${iamOrigin}${callbackPath}` : callbackPath;

  return {
    callbackPath,
    canCopy: true,
    hint: '预计回调地址（可提前复制填入上游控制台）；创建成功后将在详情页展示服务端返回的权威回调地址。',
    previewUrl,
    status: 'ready',
  };
}

export function parseCustomScopesText(raw?: null | string): string[] {
  if (!raw) {
    return [];
  }
  const seen = new Set<string>();
  const result: string[] = [];
  for (const part of raw.split(/[\s,]+/)) {
    const clean = part.trim();
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      result.push(clean);
    }
  }
  return result;
}

export function resolveEffectiveScopes(
  template: IdentityProviderTemplate,
  selectedScopes: ReadonlyArray<string>,
  customScopesText?: null | string,
): string[] {
  const seen = new Set<string>();
  const ordered: string[] = [];
  const merged = [
    ...selectedScopes,
    ...parseCustomScopesText(customScopesText),
  ];

  if (
    isOidcTemplate(template) &&
    merged.some((item) => item.trim() === 'openid')
  ) {
    seen.add('openid');
    ordered.push('openid');
  }

  for (const item of merged) {
    const clean = item.trim();
    if (clean && !seen.has(clean)) {
      seen.add(clean);
      ordered.push(clean);
    }
  }
  return ordered;
}

export function createInitialCreateIdpFormValues(
  presetKey: IdentityProviderPresetKey = 'google',
): CreateIdentityProviderFormValues {
  const preset = getIdentityProviderPreset(presetKey);
  return {
    allowAutoSignup: preset.allowAutoSignup,
    clientId: '',
    clientSecret: '',
    customScopesText: '',
    description: '',
    displayName: '',
    emailLinkingPolicy: preset.emailLinkingPolicy,
    identityProviderId: '',
    issuer: preset.defaultIssuer,
    logoUri: '',
    preset: preset.key,
    scopes: [...preset.defaultScopes],
    template: preset.template,
  };
}

export function applyPresetToCreateIdpForm(
  current: CreateIdentityProviderFormValues,
  presetKey: IdentityProviderPresetKey,
): CreateIdentityProviderFormValues {
  const preset = getIdentityProviderPreset(presetKey);
  return {
    ...current,
    allowAutoSignup: preset.allowAutoSignup,
    customScopesText: '',
    emailLinkingPolicy: preset.emailLinkingPolicy,
    issuer: preset.defaultIssuer,
    preset: preset.key,
    scopes: [...preset.defaultScopes],
    template: preset.template,
  };
}

export function validateOidcIssuer(rawIssuer: string): null | string {
  const issuer = rawIssuer.trim();
  if (!issuer) {
    return '请输入 OIDC Issuer 签发方地址';
  }
  if (issuer.includes('*') || issuer.includes('?') || issuer.includes('#')) {
    return 'Issuer 地址不能包含通配符 *、查询参数 ? 或 #fragment 片段';
  }

  let parsed: URL;
  try {
    parsed = new URL(issuer);
  } catch {
    return '请输入合法的完整 Issuer URL（例如 https://idp.example.com）';
  }

  const protocol = parsed.protocol.toLowerCase();
  if (protocol === 'https:' && parsed.hostname) {
    return null;
  }
  if (protocol === 'http:' && isLoopbackHost(parsed.hostname)) {
    return null;
  }
  return 'OIDC Issuer 必须使用 https://（仅本地回环地址允许使用 http://）';
}

export function validateIdentityProviderForm(input: {
  clientId: string;
  clientSecret?: string;
  customScopesText?: string;
  displayName: string;
  identityProviderId?: string;
  isCreate: boolean;
  issuer: string;
  logoUri: string;
  newClientSecret?: string;
  replaceSecretEnabled?: boolean;
  scopes: ReadonlyArray<string>;
  template: IdentityProviderTemplate;
}): IdentityProviderFormErrors {
  const errors: IdentityProviderFormErrors = {};

  const trimmedName = input.displayName.trim();
  if (!trimmedName) {
    errors.displayName = '请输入身份提供商显示名称';
  } else if (trimmedName.length > 128) {
    errors.displayName = '显示名称长度不能超过 128 个字符';
  }

  if (input.isCreate) {
    const trimmedId = input.identityProviderId?.trim() ?? '';
    if (trimmedId && !IDP_ID_PATTERN.test(trimmedId)) {
      errors.identityProviderId =
        '仅允许小写字母、数字和连字符，长度 1–63 位，且首尾必须为字母或数字';
    }
  }

  const logoErr = validateLogoUri(input.logoUri);
  if (logoErr) {
    errors.logoUri = logoErr;
  }

  if (isEditableIssuerTemplate(input.template)) {
    const issuerErr = validateOidcIssuer(input.issuer);
    if (issuerErr) {
      errors.issuer = issuerErr;
    }
  }

  if (!input.clientId.trim()) {
    errors.clientId = '请输入上游应用分配的 Client ID';
  }

  if (input.isCreate) {
    if (!input.clientSecret?.trim()) {
      errors.clientSecret = '请输入上游应用分配的 Client Secret';
    }
  } else if (input.replaceSecretEnabled && !input.newClientSecret?.trim()) {
    errors.clientSecret = '请输入新的 Client Secret，或点击取消更换密钥';
  }

  const effectiveScopes = resolveEffectiveScopes(
    input.template,
    input.scopes,
    input.customScopesText,
  );
  if (effectiveScopes.length === 0) {
    errors.scopes = '请至少配置 1 个权限范围（Scope）';
  } else if (
    isOidcTemplate(input.template) &&
    !effectiveScopes.includes('openid')
  ) {
    errors.scopes = 'OIDC 协议连接器的权限范围必须包含 openid';
  }

  return errors;
}

export function buildCreateIdentityProviderRequest(
  values: CreateIdentityProviderFormValues,
): CreateIdentityProviderRequest {
  const trimmedId = values.identityProviderId.trim();
  const trimmedDisplayName = values.displayName.trim();
  const trimmedDescription = values.description.trim();
  const trimmedLogoUri = values.logoUri.trim();
  const trimmedClientId = values.clientId.trim();
  const trimmedClientSecret = values.clientSecret.trim();
  const scopes = resolveEffectiveScopes(
    values.template,
    values.scopes,
    values.customScopesText,
  );

  let issuer: string | undefined;
  if (values.template === 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE') {
    issuer = GOOGLE_OIDC_ISSUER;
  } else if (values.template === 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC') {
    issuer = values.issuer.trim();
  }

  return {
    identityProvider: {
      allowAutoSignup: Boolean(values.allowAutoSignup),
      clientId: trimmedClientId,
      clientSecret: trimmedClientSecret,
      ...(trimmedDescription ? { description: trimmedDescription } : {}),
      displayName: trimmedDisplayName,
      emailLinkingPolicy: values.emailLinkingPolicy,
      ...(issuer ? { issuer } : {}),
      ...(trimmedLogoUri ? { logoUri: trimmedLogoUri } : {}),
      scopes,
      template: values.template,
    },
    ...(trimmedId ? { identityProviderId: trimmedId } : {}),
  };
}

export function extractEditIdentityProviderFormValues(
  provider?: IdentityProvider | null,
): EditIdentityProviderFormValues {
  const template: IdentityProviderTemplate =
    provider?.template &&
    provider.template !== 'IDENTITY_PROVIDER_TEMPLATE_UNSPECIFIED'
      ? provider.template
      : 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC';

  const presetValues = new Set(
    getScopeOptionsForTemplate(template).map((opt) => opt.value),
  );
  const rawScopes = provider?.scopes ?? [];
  const selectedPresetScopes: string[] = [];
  const extraScopes: string[] = [];

  for (const raw of rawScopes) {
    const clean = raw.trim();
    if (!clean) {
      continue;
    }
    if (presetValues.has(clean)) {
      if (!selectedPresetScopes.includes(clean)) {
        selectedPresetScopes.push(clean);
      }
    } else if (!extraScopes.includes(clean)) {
      extraScopes.push(clean);
    }
  }

  const emailLinkingPolicy: EmailLinkingPolicy =
    provider?.emailLinkingPolicy &&
    provider.emailLinkingPolicy !== 'EMAIL_LINKING_POLICY_UNSPECIFIED'
      ? provider.emailLinkingPolicy
      : 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD';

  return {
    allowAutoSignup: provider?.allowAutoSignup ?? true,
    clientId: provider?.clientId ?? '',
    customScopesText: extraScopes.join(' '),
    description: provider?.description ?? '',
    displayName: provider?.displayName ?? '',
    emailLinkingPolicy,
    issuer:
      template === 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE'
        ? GOOGLE_OIDC_ISSUER
        : (provider?.issuer ?? ''),
    logoUri: provider?.logoUri ?? '',
    newClientSecret: '',
    replaceSecretEnabled: false,
    scopes: selectedPresetScopes,
    template,
  };
}

function areStringArraysEqual(
  left: ReadonlyArray<string>,
  right: ReadonlyArray<string>,
): boolean {
  if (left.length !== right.length) {
    return false;
  }
  return left.every((item, idx) => item === right[idx]);
}

export function buildUpdateIdentityProviderRequest(
  resourceName: string,
  etag: string,
  initialValues: EditIdentityProviderFormValues,
  nextValues: EditIdentityProviderFormValues,
): null | UpdateIdentityProviderRequest {
  const maskPatch: Partial<
    Record<keyof typeof IdentityProviderUpdateFields, unknown>
  > = {};
  const nextProvider: IdentityProvider = {
    etag,
    name: resourceName,
  };
  let changedCount = 0;

  const beforeDisplayName = initialValues.displayName.trim();
  const afterDisplayName = nextValues.displayName.trim();
  if (beforeDisplayName !== afterDisplayName) {
    changedCount += 1;
    maskPatch.displayName = afterDisplayName;
    nextProvider.displayName = afterDisplayName;
  }

  const beforeDescription = initialValues.description.trim();
  const afterDescription = nextValues.description.trim();
  if (beforeDescription !== afterDescription) {
    changedCount += 1;
    if (afterDescription === '') {
      maskPatch.description = undefined;
    } else {
      maskPatch.description = afterDescription;
      nextProvider.description = afterDescription;
    }
  }

  const beforeLogo = initialValues.logoUri.trim();
  const afterLogo = nextValues.logoUri.trim();
  if (beforeLogo !== afterLogo) {
    changedCount += 1;
    if (afterLogo === '') {
      maskPatch.logoUri = undefined;
    } else {
      maskPatch.logoUri = afterLogo;
      nextProvider.logoUri = afterLogo;
    }
  }

  if (isEditableIssuerTemplate(nextValues.template)) {
    const beforeIssuer = initialValues.issuer.trim();
    const afterIssuer = nextValues.issuer.trim();
    if (beforeIssuer !== afterIssuer) {
      changedCount += 1;
      maskPatch.issuer = afterIssuer;
      nextProvider.issuer = afterIssuer;
    }
  }

  const beforeClientId = initialValues.clientId.trim();
  const afterClientId = nextValues.clientId.trim();
  if (beforeClientId !== afterClientId) {
    changedCount += 1;
    maskPatch.clientId = afterClientId;
    nextProvider.clientId = afterClientId;
  }

  const trimmedNewSecret = nextValues.newClientSecret.trim();
  if (nextValues.replaceSecretEnabled && trimmedNewSecret.length > 0) {
    changedCount += 1;
    maskPatch.clientSecret = trimmedNewSecret;
    nextProvider.clientSecret = trimmedNewSecret;
  }

  const beforeScopes = resolveEffectiveScopes(
    initialValues.template,
    initialValues.scopes,
    initialValues.customScopesText,
  );
  const afterScopes = resolveEffectiveScopes(
    nextValues.template,
    nextValues.scopes,
    nextValues.customScopesText,
  );
  if (!areStringArraysEqual(beforeScopes, afterScopes)) {
    changedCount += 1;
    maskPatch.scopes = afterScopes;
    nextProvider.scopes = afterScopes;
  }

  const beforeAutoSignup = Boolean(initialValues.allowAutoSignup);
  const afterAutoSignup = Boolean(nextValues.allowAutoSignup);
  if (beforeAutoSignup !== afterAutoSignup) {
    changedCount += 1;
    maskPatch.allowAutoSignup = afterAutoSignup;
    nextProvider.allowAutoSignup = afterAutoSignup;
  }

  if (initialValues.emailLinkingPolicy !== nextValues.emailLinkingPolicy) {
    changedCount += 1;
    maskPatch.emailLinkingPolicy = nextValues.emailLinkingPolicy;
    nextProvider.emailLinkingPolicy = nextValues.emailLinkingPolicy;
  }

  if (changedCount === 0) {
    return null;
  }

  const updateMask = makeUpdateMask(IdentityProviderUpdateFields, maskPatch);
  if (!updateMask) {
    return null;
  }

  return {
    identityProvider: nextProvider,
    updateMask,
  };
}

export function buildIdentityProvidersListRequest(
  formValues: IdentityProvidersSearchFormValues,
  pageSize: number,
  pageToken: string,
): ListIdentityProvidersRequest {
  type IdentityProviderFieldName =
    (typeof IdentityProviderFields)[keyof typeof IdentityProviderFields];
  const clauses: Array<FilterExpression<IdentityProviderFieldName>> = [];

  const trimmedKeyword = formValues.keyword?.trim();
  if (trimmedKeyword) {
    clauses.push({
      or: [
        {
          field: IdentityProviderFields.displayName,
          operator: '=',
          value: filterContains(trimmedKeyword),
        },
        {
          field: IdentityProviderFields.idpId,
          operator: '=',
          value: filterContains(trimmedKeyword),
        },
      ],
    });
  }

  if (formValues.template && VALID_FILTER_TEMPLATES[formValues.template]) {
    clauses.push({
      field: IdentityProviderFields.template,
      operator: '=',
      value: rawFilterValue(formValues.template),
    });
  }

  if (formValues.status && VALID_FILTER_STATUSES[formValues.status]) {
    clauses.push({
      field: IdentityProviderFields.status,
      operator: '=',
      value: rawFilterValue(formValues.status),
    });
  }

  let filter: string | undefined;
  if (clauses.length === 1) {
    filter = buildFilter(IdentityProviderFields, clauses[0]);
  } else if (clauses.length > 1) {
    filter = buildFilter(IdentityProviderFields, { and: clauses });
  }

  const sortOption = formValues.orderBy || 'create_time_desc';
  let orderBy: string | undefined;
  switch (sortOption) {
    case 'create_time_asc': {
      orderBy = buildOrderBy(IdentityProviderFields, [
        { direction: 'asc', field: IdentityProviderFields.createTime },
      ]);
      break;
    }
    case 'update_time_asc': {
      orderBy = buildOrderBy(IdentityProviderFields, [
        { direction: 'asc', field: IdentityProviderFields.updateTime },
      ]);
      break;
    }
    case 'update_time_desc': {
      orderBy = buildOrderBy(IdentityProviderFields, [
        { direction: 'desc', field: IdentityProviderFields.updateTime },
      ]);
      break;
    }
    default: {
      orderBy = buildOrderBy(IdentityProviderFields, [
        { direction: 'desc', field: IdentityProviderFields.createTime },
      ]);
      break;
    }
  }

  return {
    filter,
    includeTotal: true,
    orderBy,
    pageSize,
    pageToken: pageToken || undefined,
  };
}

export function isDeleteIdpIdConfirmed(
  inputIdpId: string,
  targetIdpId?: null | string,
): boolean {
  const expected = targetIdpId?.trim() ?? '';
  if (!expected) {
    return false;
  }
  return inputIdpId.trim() === expected;
}

export function getIdentityProvidersSearchFormSchema(): VbenFormSchema[] {
  return [
    {
      component: 'Input',
      componentProps: {
        allowClear: true,
        placeholder: '搜索提供商名称或标识 ID',
      },
      fieldName: 'keyword',
      label: '关键字',
    },
    {
      component: 'Select',
      componentProps: {
        allowClear: true,
        options: [
          { label: '全部协议模板', value: '' },
          {
            label: 'Google（OIDC）',
            value: 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
          },
          {
            label: 'GitHub（OAuth 2.0）',
            value: 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
          },
          {
            label: '通用 OIDC（GENERIC_OIDC）',
            value: 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC',
          },
        ],
        placeholder: '全部协议模板',
      },
      defaultValue: '',
      fieldName: 'template',
      label: '协议模板',
    },
    {
      component: 'Select',
      componentProps: {
        allowClear: true,
        options: [
          { label: '全部状态', value: '' },
          { label: '启用（ACTIVE）', value: 'IDENTITY_PROVIDER_STATUS_ACTIVE' },
          {
            label: '已停用（DISABLED）',
            value: 'IDENTITY_PROVIDER_STATUS_DISABLED',
          },
        ],
        placeholder: '全部状态',
      },
      defaultValue: '',
      fieldName: 'status',
      label: '状态',
    },
    {
      component: 'Select',
      componentProps: {
        options: [
          { label: '创建时间：最新优先', value: 'create_time_desc' },
          { label: '创建时间：最早优先', value: 'create_time_asc' },
          { label: '更新时间：最新优先', value: 'update_time_desc' },
          { label: '更新时间：最早优先', value: 'update_time_asc' },
        ],
      },
      defaultValue: 'create_time_desc',
      fieldName: 'orderBy',
      label: '排序方式',
    },
  ];
}

export type IdentityProvidersGridColumns =
  VxeTableGridOptions<IdentityProvider>['columns'];

export function getIdentityProvidersGridColumns(): IdentityProvidersGridColumns {
  return [
    {
      align: 'left',
      field: 'displayName',
      minWidth: 250,
      showOverflow: false,
      slots: { default: 'providerIdentity' },
      title: '提供商',
    },
    {
      align: 'left',
      field: 'template',
      minWidth: 155,
      showOverflow: false,
      slots: { default: 'template' },
      title: '协议模板',
    },
    {
      field: 'status',
      minWidth: 105,
      showOverflow: false,
      slots: { default: 'status' },
      title: '状态',
    },
    {
      align: 'left',
      field: 'emailLinkingPolicy',
      minWidth: 210,
      showOverflow: false,
      slots: { default: 'policies' },
      title: '注册与关联策略',
    },
    {
      align: 'right',
      field: 'linkedUserCount',
      minWidth: 120,
      showOverflow: false,
      slots: { default: 'linkedUserCount' },
      title: '已关联用户',
    },
    {
      field: 'updateTime',
      formatter: 'formatDateTime',
      minWidth: 170,
      showOverflow: 'tooltip',
      title: '更新时间',
    },
    {
      align: 'right',
      field: 'actions',
      fixed: 'right',
      minWidth: 240,
      showOverflow: false,
      slots: { default: 'actions' },
      title: '操作',
    },
  ];
}
