<script lang="ts" setup>
import type {
  EmailLinkingPolicy,
  IdentityProvider,
} from '@plateau/api/plateau/iam/idp/v1';

import type {
  EditIdentityProviderFormValues,
  IdentityProviderFormErrors,
} from '../schemas';

import { computed, onUnmounted, ref } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenDrawer } from '@vben/common-ui';
import { LOGIN_PATH } from '@vben/constants';
import { IconifyIcon } from '@vben/icons';
import { formatDateTime } from '@vben/utils';

import {
  Alert,
  Avatar,
  Button,
  Card,
  Checkbox,
  Descriptions,
  Divider,
  Input,
  message,
  Popconfirm,
  Select,
  Skeleton,
  Space,
  Switch,
  Tag,
} from 'ant-design-vue';

import {
  disableIdentityProvider,
  enableIdentityProvider,
  getIdentityProvider,
  resolveAdminApiError,
  updateIdentityProvider,
} from '#/api';
import { useAuthStore } from '#/store';

import {
  buildUpdateIdentityProviderRequest,
  EMAIL_LINKING_POLICY_OPTIONS,
  extractEditIdentityProviderFormValues,
  formatSecretPrefixMask,
  getAutoSignupBadge,
  getEmailLinkingPolicyBadge,
  getIdentityProviderStatusBadge,
  getScopeOptionsForTemplate,
  getTemplateBadge,
  GOOGLE_OIDC_ISSUER,
  isEditableIssuerTemplate,
  isOidcTemplate,
  normalizeSafeHttpImageUrl,
  parseLinkedUserCount,
  resolveIdentityProviderDisplayName,
  resolveIdentityProviderResourceName,
  validateIdentityProviderForm,
} from '../schemas';

export interface IdentityProviderDetailDrawerPayload {
  highlightCallback?: boolean;
  initialProvider?: IdentityProvider;
  resourceName: string;
}

const emit = defineEmits<{
  requestDelete: [provider: IdentityProvider];
  updated: [provider: IdentityProvider];
}>();

const InputPassword = Input.Password;

const router = useRouter();
const authStore = useAuthStore();

const loading = ref(false);
const saving = ref(false);
const statusChanging = ref(false);
const loadError = ref('');
const highlightCallbackBanner = ref(false);

const detailProvider = ref<IdentityProvider | null>(null);
const initialForm = ref<EditIdentityProviderFormValues>(
  extractEditIdentityProviderFormValues(),
);
const editForm = ref<EditIdentityProviderFormValues>(
  extractEditIdentityProviderFormValues(),
);
const errors = ref<IdentityProviderFormErrors>({});

let activeAbortController: AbortController | null = null;

function cancelActiveRequest() {
  activeAbortController?.abort();
  activeAbortController = null;
}

function clearPlaintextSecretState() {
  editForm.value = {
    ...editForm.value,
    newClientSecret: '',
    replaceSecretEnabled: false,
  };
  if (errors.value.clientSecret) {
    errors.value = {
      ...errors.value,
      clientSecret: undefined,
    };
  }
}

onUnmounted(() => {
  cancelActiveRequest();
  clearPlaintextSecretState();
});

const canManageIdps = computed(() => authStore.hasPermission('manage_idps'));
const canReadAudit = computed(() => authStore.hasPermission('read_audit'));

const canEditProvider = computed(
  () => Boolean(detailProvider.value) && canManageIdps.value,
);

const displayName = computed(() =>
  resolveIdentityProviderDisplayName(detailProvider.value),
);
const logoUrl = computed(() =>
  normalizeSafeHttpImageUrl(detailProvider.value?.logoUri),
);
const templateBadge = computed(() =>
  getTemplateBadge(detailProvider.value?.template),
);
const statusBadge = computed(() =>
  getIdentityProviderStatusBadge(detailProvider.value?.status),
);
const autoSignupBadge = computed(() =>
  getAutoSignupBadge(detailProvider.value?.allowAutoSignup),
);
const linkingPolicyBadge = computed(() =>
  getEmailLinkingPolicyBadge(detailProvider.value?.emailLinkingPolicy),
);
const linkedUsersCount = computed(() =>
  parseLinkedUserCount(detailProvider.value?.linkedUserCount),
);

const isGoogleTemplate = computed(
  () => editForm.value.template === 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
);
const isGenericOidc = computed(() =>
  isEditableIssuerTemplate(editForm.value.template),
);
const scopeOptions = computed(() =>
  getScopeOptionsForTemplate(editForm.value.template),
);

const savedSecretSummary = computed(() => {
  if (!detailProvider.value?.hasClientSecret) {
    return '未配置密钥';
  }
  return formatSecretPrefixMask(detailProvider.value.clientSecretPrefix);
});

async function handleUnauthenticatedRedirect(msg: string) {
  clearPlaintextSecretState();
  message.warning(msg);
  authStore.markUnauthenticated();
  await router.replace({
    path: LOGIN_PATH,
    query: { redirect: router.currentRoute.value.fullPath },
  });
}

async function copyText(text: string | undefined, label: string) {
  if (!text) {
    return;
  }
  try {
    await navigator.clipboard.writeText(text);
    message.success(`已复制${label}`);
  } catch {
    message.error(`复制${label}失败，请手动选中复制`);
  }
}

function syncFormFromProvider(provider: IdentityProvider) {
  const extracted = extractEditIdentityProviderFormValues(provider);
  initialForm.value = extracted;
  editForm.value = {
    ...extracted,
    newClientSecret: '',
    replaceSecretEnabled: false,
    scopes: [...extracted.scopes],
  };
  errors.value = {};
}

async function fetchProviderDetail(resourceName: string) {
  cancelActiveRequest();
  const controller = new AbortController();
  activeAbortController = controller;
  loading.value = true;
  loadError.value = '';
  try {
    const provider = await getIdentityProvider(
      { name: resourceName },
      controller.signal,
    );
    if (activeAbortController !== controller) {
      return;
    }
    detailProvider.value = provider;
    syncFormFromProvider(provider);
    drawerApi.setState({
      showConfirmButton: canManageIdps.value,
      title: canManageIdps.value
        ? '身份提供商详情与配置'
        : '身份提供商详情（只读）',
    });
  } catch (error) {
    const resolved = resolveAdminApiError(error);
    if (resolved.silent) {
      return;
    }
    if (!resolved.preserveSession) {
      await handleUnauthenticatedRedirect(resolved.message);
      return;
    }
    loadError.value = resolved.message;
  } finally {
    if (activeAbortController === controller) {
      loading.value = false;
    }
  }
}

function clearFieldError(key: keyof IdentityProviderFormErrors) {
  if (errors.value[key]) {
    errors.value = {
      ...errors.value,
      [key]: undefined,
    };
  }
}

function toggleReplaceSecret() {
  if (editForm.value.replaceSecretEnabled) {
    clearPlaintextSecretState();
    return;
  }
  editForm.value = {
    ...editForm.value,
    newClientSecret: '',
    replaceSecretEnabled: true,
  };
}

function handleToggleScope(scopeValue: string, checked: boolean) {
  if (scopeValue === 'openid' && isOidcTemplate(editForm.value.template)) {
    return;
  }
  const nextSet = new Set(editForm.value.scopes);
  if (checked) {
    nextSet.add(scopeValue);
  } else {
    nextSet.delete(scopeValue);
  }
  if (isOidcTemplate(editForm.value.template)) {
    nextSet.add('openid');
  }
  editForm.value = {
    ...editForm.value,
    scopes: [...nextSet],
  };
  clearFieldError('scopes');
}

function handleEmailLinkingPolicyChange(value: unknown) {
  editForm.value = {
    ...editForm.value,
    emailLinkingPolicy: value as EmailLinkingPolicy,
  };
}

async function handleToggleProviderStatus() {
  if (!detailProvider.value) {
    return;
  }
  const resourceName = resolveIdentityProviderResourceName(
    detailProvider.value,
  );
  const etag = detailProvider.value.etag ?? '';
  const isDisabling =
    detailProvider.value.status === 'IDENTITY_PROVIDER_STATUS_ACTIVE';

  statusChanging.value = true;
  try {
    const updated = isDisabling
      ? await disableIdentityProvider({ etag, name: resourceName })
      : await enableIdentityProvider({ etag, name: resourceName });
    detailProvider.value = updated;
    syncFormFromProvider(updated);
    message.success(
      isDisabling
        ? '身份提供商已停用，新登录入口已隐藏（既有用户绑定保持不变）'
        : '身份提供商已重新启用',
    );
    emit('updated', updated);
  } catch (error) {
    const resolved = resolveAdminApiError(error, 'update');
    if (resolved.silent) {
      return;
    }
    if (!resolved.preserveSession) {
      drawerApi.close();
      await handleUnauthenticatedRedirect(resolved.message);
      return;
    }
    message.error(resolved.message);
    if (resolved.shouldRefreshRecord) {
      await fetchProviderDetail(resourceName);
    }
  } finally {
    statusChanging.value = false;
  }
}

function handleRequestDelete() {
  if (!detailProvider.value) {
    return;
  }
  const snapshot = detailProvider.value;
  clearPlaintextSecretState();
  drawerApi.close();
  emit('requestDelete', snapshot);
}

async function jumpToResourceAudit() {
  if (!detailProvider.value) {
    return;
  }
  const resourceName = resolveIdentityProviderResourceName(
    detailProvider.value,
  );
  clearPlaintextSecretState();
  drawerApi.close();
  await router.push({
    path: '/audit',
    query: { resourceName },
  });
}

const [Drawer, drawerApi] = useVbenDrawer<IdentityProviderDetailDrawerPayload>({
  confirmText: '保存配置修改',
  onCancel() {
    clearPlaintextSecretState();
    drawerApi.close();
  },
  async onConfirm() {
    if (!canEditProvider.value || !detailProvider.value) {
      drawerApi.close();
      return;
    }

    const nextErrors = validateIdentityProviderForm({
      ...editForm.value,
      isCreate: false,
    });
    errors.value = nextErrors;
    if (Object.keys(nextErrors).length > 0) {
      message.warning('请先修正表单中标红的配置项');
      return;
    }

    const resourceName = resolveIdentityProviderResourceName(
      detailProvider.value,
    );
    const etag = detailProvider.value.etag ?? '';
    const request = buildUpdateIdentityProviderRequest(
      resourceName,
      etag,
      initialForm.value,
      editForm.value,
    );
    if (!request) {
      message.info('配置字段未发生变更');
      return;
    }

    saving.value = true;
    drawerApi.setState({ confirmLoading: true });
    try {
      const updated = await updateIdentityProvider(request);
      clearPlaintextSecretState();
      detailProvider.value = updated;
      syncFormFromProvider(updated);
      message.success('身份提供商配置已保存');
      emit('updated', updated);
    } catch (error) {
      clearPlaintextSecretState();
      const resolved = resolveAdminApiError(error, 'update');
      if (resolved.silent) {
        return;
      }
      if (!resolved.preserveSession) {
        drawerApi.close();
        await handleUnauthenticatedRedirect(resolved.message);
        return;
      }
      message.error(resolved.message);
      if (resolved.shouldRefreshRecord) {
        await fetchProviderDetail(resourceName);
      }
    } finally {
      saving.value = false;
      drawerApi.setState({ confirmLoading: false });
    }
  },
  async onOpenChange(isOpen) {
    if (!isOpen) {
      cancelActiveRequest();
      clearPlaintextSecretState();
      detailProvider.value = null;
      highlightCallbackBanner.value = false;
      loadError.value = '';
      errors.value = {};
      return;
    }
    const payload = drawerApi.getData();
    highlightCallbackBanner.value = Boolean(payload?.highlightCallback);
    if (payload?.initialProvider) {
      detailProvider.value = payload.initialProvider;
      syncFormFromProvider(payload.initialProvider);
      drawerApi.setState({
        showConfirmButton: canManageIdps.value,
        title: canManageIdps.value
          ? '身份提供商详情与配置'
          : '身份提供商详情（只读）',
      });
    }
    if (!payload?.resourceName) {
      return;
    }
    await fetchProviderDetail(payload.resourceName);
  },
  title: '身份提供商详情与配置',
});
</script>

<template>
  <Drawer class="w-full max-w-[700px]">
    <template #extra>
      <Button
        v-if="detailProvider"
        :disabled="loading || saving"
        :loading="loading"
        size="small"
        @click="
          fetchProviderDetail(
            resolveIdentityProviderResourceName(detailProvider),
          )
        "
      >
        刷新详情
      </Button>
    </template>

    <Skeleton
      v-if="loading && !detailProvider"
      active
      :paragraph="{ rows: 9 }"
    />

    <Alert v-else-if="loadError" :message="loadError" show-icon type="error" />

    <div v-else-if="detailProvider" class="space-y-5">
      <div
        class="rounded-lg border p-3.5"
        :class="
          highlightCallbackBanner
            ? 'border-primary bg-primary/10 ring-primary/30 ring-1'
            : 'border-primary/30 bg-primary/5'
        "
      >
        <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <span class="text-foreground text-sm font-semibold">
              上游回调地址（Callback URL）
            </span>
            <Tag v-if="highlightCallbackBanner" class="!m-0" color="success">
              新建完成 · 请配置到上游
            </Tag>
          </div>
          <Button
            :disabled="!detailProvider.callbackUrl"
            size="small"
            type="primary"
            @click="copyText(detailProvider.callbackUrl, '上游回调地址')"
          >
            复制回调地址
          </Button>
        </div>

        <Input
          class="font-mono text-xs"
          readonly
          :value="detailProvider.callbackUrl || '—'"
        />
        <p class="text-muted-foreground mt-1.5 mb-0 text-xs">
          请将此只读回调地址完整添加到上游身份源控制台的允许重定向地址（Authorized
          Redirect URI / Callback URL）中。
        </p>
      </div>

      <div class="flex flex-wrap items-center justify-between gap-3">
        <div class="flex items-center gap-3">
          <Avatar v-if="logoUrl" shape="square" :size="48" :src="logoUrl" />
          <div
            v-else
            class="bg-muted border-border flex size-12 shrink-0 items-center justify-center rounded-lg border"
          >
            <IconifyIcon class="size-6" :icon="templateBadge.brandIcon" />
          </div>

          <div class="space-y-1">
            <div class="flex flex-wrap items-center gap-1.5">
              <span class="text-foreground text-base font-semibold">
                {{ displayName }}
              </span>
              <Tag class="!m-0" :color="templateBadge.color">
                {{ templateBadge.text }} · {{ templateBadge.protocolLabel }}
              </Tag>
              <Tag class="!m-0" :color="statusBadge.color">
                {{ statusBadge.text }}
              </Tag>
              <Tag class="!m-0" color="processing">
                已关联 {{ linkedUsersCount }} 人
              </Tag>
            </div>
            <div class="flex flex-wrap items-center gap-2 text-xs">
              <code class="text-muted-foreground font-mono">
                {{ detailProvider.idpId || '—' }}
              </code>
              <Button
                v-if="detailProvider.idpId"
                size="small"
                type="link"
                @click="copyText(detailProvider.idpId, '提供商 ID')"
              >
                复制 ID
              </Button>
            </div>
          </div>
        </div>

        <Space v-if="canReadAudit" size="small" wrap>
          <Button size="small" @click="jumpToResourceAudit">
            查看变更审计
          </Button>
        </Space>
      </div>

      <Descriptions bordered :column="2" size="small" title="连接器运行概览">
        <Descriptions.Item label="提供商 ID">
          <span class="font-mono text-xs">{{
            detailProvider.idpId || '—'
          }}</span>
        </Descriptions.Item>
        <Descriptions.Item label="资源名称">
          <span class="font-mono text-xs">{{
            detailProvider.name || '—'
          }}</span>
        </Descriptions.Item>
        <Descriptions.Item label="注册与关联策略">
          <Space :size="4" wrap>
            <Tag class="!m-0" :color="autoSignupBadge.color">
              {{ autoSignupBadge.text }}
            </Tag>
            <Tag class="!m-0" :color="linkingPolicyBadge.color">
              {{ linkingPolicyBadge.text }}
            </Tag>
          </Space>
        </Descriptions.Item>
        <Descriptions.Item label="已关联用户数">
          <span class="font-medium">{{ linkedUsersCount }}</span>
        </Descriptions.Item>
        <Descriptions.Item label="创建时间">
          {{
            detailProvider.createTime
              ? formatDateTime(detailProvider.createTime)
              : '—'
          }}
        </Descriptions.Item>
        <Descriptions.Item label="最后更新时间">
          {{
            detailProvider.updateTime
              ? formatDateTime(detailProvider.updateTime)
              : '—'
          }}
        </Descriptions.Item>
      </Descriptions>

      <Divider class="!my-2" />

      <template v-if="canEditProvider">
        <div class="space-y-4">
          <div>
            <h4 class="text-foreground m-0 text-sm font-semibold">
              编辑连接器配置（仅提交变更字段 FieldMask 与最新 ETag）
            </h4>
            <p class="text-muted-foreground mt-0.5 mb-0 text-xs">
              提供商 ID
              与协议模板创建后不可变；未展开更换密钥时不会修改已加密保存的
              Client Secret。
            </p>
          </div>

          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div class="space-y-1.5">
              <label class="text-foreground block text-sm font-medium">
                提供商显示名称 <span class="text-red-500">*</span>
              </label>
              <Input
                v-model:value="editForm.displayName"
                allow-clear
                :maxlength="128"
                :status="errors.displayName ? 'error' : undefined"
                @change="clearFieldError('displayName')"
              />
              <p v-if="errors.displayName" class="m-0 text-xs text-red-500">
                {{ errors.displayName }}
              </p>
            </div>

            <div class="space-y-1.5">
              <label class="text-foreground block text-sm font-medium">
                自定义品牌图标 URL
              </label>
              <Input
                v-model:value="editForm.logoUri"
                allow-clear
                :maxlength="512"
                placeholder="https://example.com/logo.png"
                :status="errors.logoUri ? 'error' : undefined"
                @change="clearFieldError('logoUri')"
              />
              <p v-if="errors.logoUri" class="m-0 text-xs text-red-500">
                {{ errors.logoUri }}
              </p>
            </div>
          </div>

          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              备注说明
            </label>
            <Input
              v-model:value="editForm.description"
              allow-clear
              :maxlength="256"
              placeholder="选填，清空后保存将移除原备注说明"
            />
          </div>

          <div v-if="isGoogleTemplate" class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              OIDC 签发方地址（Issuer · 官方固定只读）
            </label>
            <Input
              class="font-mono"
              disabled
              readonly
              :value="GOOGLE_OIDC_ISSUER"
            />
          </div>

          <div v-else-if="isGenericOidc" class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              OIDC 签发方地址（Issuer） <span class="text-red-500">*</span>
            </label>
            <Input
              v-model:value="editForm.issuer"
              allow-clear
              class="font-mono"
              :maxlength="512"
              placeholder="https://idp.example.com"
              :status="errors.issuer ? 'error' : undefined"
              @change="clearFieldError('issuer')"
            />
            <p v-if="errors.issuer" class="m-0 text-xs text-red-500">
              {{ errors.issuer }}
            </p>
          </div>

          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              Client ID <span class="text-red-500">*</span>
            </label>
            <Input
              v-model:value="editForm.clientId"
              allow-clear
              autocomplete="off"
              class="font-mono"
              :maxlength="256"
              :status="errors.clientId ? 'error' : undefined"
              @change="clearFieldError('clientId')"
            />
            <p v-if="errors.clientId" class="m-0 text-xs text-red-500">
              {{ errors.clientId }}
            </p>
          </div>

          <div
            class="border-border bg-muted/20 space-y-2.5 rounded-md border p-3"
          >
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="space-y-0.5">
                <div class="text-foreground text-sm font-medium">
                  Client Secret（上游客户端密钥）
                </div>
                <div
                  class="text-muted-foreground flex flex-wrap items-center gap-1 text-xs"
                >
                  <span>已保存密钥：</span>
                  <code class="bg-muted rounded px-1.5 py-0.5 font-mono">
                    {{ savedSecretSummary }}
                  </code>
                </div>
              </div>
              <Button size="small" @click="toggleReplaceSecret">
                {{ editForm.replaceSecretEnabled ? '取消更换' : '更换密钥' }}
              </Button>
            </div>

            <div v-if="editForm.replaceSecretEnabled" class="space-y-1.5 pt-1">
              <InputPassword
                v-model:value="editForm.newClientSecret"
                autocomplete="new-password"
                class="font-mono"
                :maxlength="512"
                placeholder="输入新的上游 Client Secret（保存后立即加密覆盖原密钥）"
                :status="errors.clientSecret ? 'error' : undefined"
                @change="clearFieldError('clientSecret')"
              />
              <p v-if="errors.clientSecret" class="m-0 text-xs text-red-500">
                {{ errors.clientSecret }}
              </p>
              <p v-else class="text-muted-foreground m-0 text-xs">
                仅当填写非空新密钥并点击保存时才会更新密钥；保存或关闭后将立即清空页面内存中的明文输入。
              </p>
            </div>
          </div>

          <div class="space-y-2">
            <label class="text-foreground block text-sm font-medium">
              请求的权限范围（Scopes） <span class="text-red-500">*</span>
            </label>
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <div
                v-for="scope in scopeOptions"
                :key="scope.value"
                class="border-border rounded-md border px-3 py-2"
              >
                <Checkbox
                  :checked="editForm.scopes.includes(scope.value)"
                  :disabled="Boolean(scope.required)"
                  @change="
                    (e) =>
                      handleToggleScope(scope.value, Boolean(e.target.checked))
                  "
                >
                  <span class="text-sm font-medium">{{ scope.label }}</span>
                </Checkbox>
              </div>
            </div>

            <Input
              v-model:value="editForm.customScopesText"
              allow-clear
              class="font-mono text-xs"
              placeholder="附加自定义 Scopes（选填，多个以空格或逗号分隔）"
              @change="clearFieldError('scopes')"
            />
            <p v-if="errors.scopes" class="m-0 text-xs text-red-500">
              {{ errors.scopes }}
            </p>
          </div>

          <div
            class="border-border bg-muted/30 flex items-center justify-between gap-4 rounded-md border px-3.5 py-3"
          >
            <div class="space-y-0.5">
              <div class="text-foreground text-sm font-medium">
                允许首次登录自动注册（JIT Provisioning）
              </div>
              <div class="text-muted-foreground text-xs">
                控制新外部邮箱用户首次认证时是否自动创建活跃账号。
              </div>
            </div>
            <Switch v-model:checked="editForm.allowAutoSignup" />
          </div>

          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              同邮箱已有账号关联策略 <span class="text-red-500">*</span>
            </label>
            <Select
              class="w-full"
              :options="
                EMAIL_LINKING_POLICY_OPTIONS.map((item) => ({
                  label: item.label,
                  value: item.value,
                }))
              "
              :value="editForm.emailLinkingPolicy"
              @change="handleEmailLinkingPolicyChange"
            />
          </div>

          <Divider class="!my-3" />

          <Card size="small" title="危险操作区">
            <div class="space-y-3 text-xs">
              <div class="flex flex-wrap items-center justify-between gap-3">
                <div class="space-y-0.5">
                  <div class="text-foreground font-medium">
                    {{
                      detailProvider.status ===
                      'IDENTITY_PROVIDER_STATUS_ACTIVE'
                        ? '停用该身份提供商'
                        : '重新启用该身份提供商'
                    }}
                  </div>
                  <div class="text-muted-foreground">
                    {{
                      detailProvider.status ===
                      'IDENTITY_PROVIDER_STATUS_ACTIVE'
                        ? '停用后将立即隐藏登录与注册入口并拒绝新的外部跳转与回调，既有用户关联记录将保留。'
                        : '重新开放登录页、注册页与个人中心对该身份提供商的联邦认证接入。'
                    }}
                  </div>
                </div>

                <Popconfirm
                  v-if="
                    detailProvider.status === 'IDENTITY_PROVIDER_STATUS_ACTIVE'
                  "
                  cancel-text="取消"
                  ok-text="确认停用"
                  title="停用后将立即隐藏入口并阻断新发起的联邦登录与回调，既有绑定记录将保留，确认停用？"
                  @confirm="handleToggleProviderStatus"
                >
                  <Button danger :loading="statusChanging" size="small">
                    停用提供商
                  </Button>
                </Popconfirm>
                <Popconfirm
                  v-else
                  cancel-text="取消"
                  ok-text="确认启用"
                  title="确认重新启用该身份提供商？"
                  @confirm="handleToggleProviderStatus"
                >
                  <Button :loading="statusChanging" size="small" type="primary">
                    启用提供商
                  </Button>
                </Popconfirm>
              </div>

              <Divider class="!my-2" />

              <div class="flex flex-wrap items-center justify-between gap-3">
                <div class="space-y-0.5">
                  <div class="text-foreground font-medium">
                    永久删除身份提供商
                  </div>
                  <div class="text-muted-foreground">
                    物理移除该身份提供商配置，并级联解绑当前全部已关联用户（共
                    {{ linkedUsersCount }} 人），操作不可恢复。
                  </div>
                </div>
                <Button danger size="small" @click="handleRequestDelete">
                  永久删除...
                </Button>
              </div>
            </div>
          </Card>
        </div>
      </template>

      <template v-else>
        <Descriptions
          bordered
          :column="1"
          size="small"
          title="连接器协议配置（只读）"
        >
          <Descriptions.Item label="备注说明">
            {{ detailProvider.description || '—' }}
          </Descriptions.Item>
          <Descriptions.Item
            v-if="detailProvider.issuer"
            label="OIDC Issuer 地址"
          >
            <span class="break-all font-mono text-xs">{{
              detailProvider.issuer
            }}</span>
          </Descriptions.Item>
          <Descriptions.Item label="Client ID">
            <span class="break-all font-mono text-xs">{{
              detailProvider.clientId || '—'
            }}</span>
          </Descriptions.Item>
          <Descriptions.Item label="已保存密钥">
            <code class="font-mono text-xs">{{ savedSecretSummary }}</code>
          </Descriptions.Item>
          <Descriptions.Item label="权限范围（Scopes）">
            <Space v-if="detailProvider.scopes?.length" wrap>
              <Tag
                v-for="scope in detailProvider.scopes"
                :key="scope"
                color="blue"
              >
                {{ scope }}
              </Tag>
            </Space>
            <span v-else>—</span>
          </Descriptions.Item>
        </Descriptions>
      </template>
    </div>
  </Drawer>
</template>
