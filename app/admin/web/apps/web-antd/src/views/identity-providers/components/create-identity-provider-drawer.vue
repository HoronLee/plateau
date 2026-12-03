<script lang="ts" setup>
import type {
  EmailLinkingPolicy,
  IdentityProvider,
} from '@plateau/api/plateau/identity/v1';

import type {
  CreateIdentityProviderFormValues,
  IdentityProviderFormErrors,
  IdentityProviderPresetKey,
} from '../schemas';

import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenDrawer } from '@vben/common-ui';
import { LOGIN_PATH } from '@vben/constants';
import { IconifyIcon } from '@vben/icons';

import {
  Alert,
  Button,
  Checkbox,
  Divider,
  Input,
  message,
  Select,
  Switch,
  Tag,
} from 'ant-design-vue';

import { createIdentityProvider, resolveAdminApiError } from '#/api';
import { useAuthStore } from '#/store';

import {
  applyPresetToCreateIdpForm,
  buildCreateIdentityProviderRequest,
  buildPreviewCallbackUrl,
  createInitialCreateIdpFormValues,
  EMAIL_LINKING_POLICY_OPTIONS,
  getIdentityProviderPreset,
  getScopeOptionsForTemplate,
  GOOGLE_OIDC_ISSUER,
  IDENTITY_PROVIDER_PRESETS,
  isEditableIssuerTemplate,
  isOidcTemplate,
  resolveEffectiveScopes,
  validateIdentityProviderForm,
} from '../schemas';

const emit = defineEmits<{
  created: [provider: IdentityProvider];
}>();

const InputPassword = Input.Password;

const router = useRouter();
const authStore = useAuthStore();

const form = ref<CreateIdentityProviderFormValues>(
  createInitialCreateIdpFormValues('google'),
);
const errors = ref<IdentityProviderFormErrors>({});

const activePreset = computed(() =>
  getIdentityProviderPreset(form.value.preset),
);

const isGoogleTemplate = computed(
  () => form.value.template === 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
);
const isGithubTemplate = computed(
  () => form.value.template === 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
);
const isGenericOidc = computed(() =>
  isEditableIssuerTemplate(form.value.template),
);

const scopeOptions = computed(() =>
  getScopeOptionsForTemplate(form.value.template),
);

const missingGithubEmailScope = computed(() => {
  if (!isGithubTemplate.value) {
    return false;
  }
  const effective = resolveEffectiveScopes(
    form.value.template,
    form.value.scopes,
    form.value.customScopesText,
  );
  return !effective.includes('user:email');
});

const callbackPreview = computed(() =>
  buildPreviewCallbackUrl(form.value.identityProviderId, {
    configuredIdentityOrigin: import.meta.env.VITE_IDENTITY_PUBLIC_ORIGIN as
      | string
      | undefined,
    currentOrigin:
      typeof window === 'undefined' ? undefined : window.location.origin,
  }),
);

function selectPreset(presetKey: IdentityProviderPresetKey) {
  form.value = applyPresetToCreateIdpForm(form.value, presetKey);
  errors.value = {};
}

function clearFieldError(key: keyof IdentityProviderFormErrors) {
  if (errors.value[key]) {
    errors.value = {
      ...errors.value,
      [key]: undefined,
    };
  }
}

function handleToggleScope(scopeValue: string, checked: boolean) {
  if (scopeValue === 'openid' && isOidcTemplate(form.value.template)) {
    return;
  }
  const nextSet = new Set(form.value.scopes);
  if (checked) {
    nextSet.add(scopeValue);
  } else {
    nextSet.delete(scopeValue);
  }
  if (isOidcTemplate(form.value.template)) {
    nextSet.add('openid');
  }
  form.value = {
    ...form.value,
    scopes: [...nextSet],
  };
  clearFieldError('scopes');
}

function handleEmailLinkingPolicyChange(value: unknown) {
  form.value = {
    ...form.value,
    emailLinkingPolicy: value as EmailLinkingPolicy,
  };
}

async function copyPreviewCallbackUrl() {
  if (!callbackPreview.value.canCopy || !callbackPreview.value.previewUrl) {
    return;
  }
  try {
    await navigator.clipboard.writeText(callbackPreview.value.previewUrl);
    message.success('已复制预计回调地址');
  } catch {
    message.error('复制回调地址失败，请手动选中复制');
  }
}

const [Drawer, drawerApi] = useVbenDrawer({
  confirmText: '创建身份提供商',
  onCancel() {
    drawerApi.close();
  },
  async onConfirm() {
    const nextErrors = validateIdentityProviderForm({
      ...form.value,
      isCreate: true,
    });
    errors.value = nextErrors;
    if (Object.keys(nextErrors).length > 0) {
      message.warning('请先修正表单中标红的配置项');
      return;
    }

    const request = buildCreateIdentityProviderRequest(form.value);
    drawerApi.setState({ confirmLoading: true });
    try {
      const created = await createIdentityProvider(request);
      form.value = createInitialCreateIdpFormValues('google');
      errors.value = {};
      drawerApi.close();
      message.success('外部身份提供商已创建，请复制权威回调地址填入上游控制台');
      emit('created', created);
    } catch (error) {
      const resolved = resolveAdminApiError(error, 'create');
      if (resolved.silent) {
        return;
      }
      if (!resolved.preserveSession) {
        drawerApi.close();
        message.warning(resolved.message);
        authStore.markUnauthenticated();
        await router.replace({
          path: LOGIN_PATH,
          query: { redirect: router.currentRoute.value.fullPath },
        });
        return;
      }
      message.error(resolved.message);
    } finally {
      drawerApi.setState({ confirmLoading: false });
    }
  },
  onOpenChange(isOpen) {
    form.value = createInitialCreateIdpFormValues('google');
    errors.value = {};
    if (!isOpen) {
      drawerApi.setState({ confirmLoading: false });
    }
  },
  title: '新建外部身份提供商',
});
</script>

<template>
  <Drawer class="w-full max-w-[700px]">
    <div class="space-y-5">
      <div class="space-y-2">
        <div class="text-foreground text-sm font-semibold">
          1. 选择身份源协议模板
        </div>
        <p class="text-muted-foreground text-xs">
          选择对应的身份提供商模板后，将自动预填推荐的权限范围（Scopes）与账号关联策略；创建后协议模板不可变更。
        </p>

        <div class="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
          <div
            v-for="item in IDENTITY_PROVIDER_PRESETS"
            :key="item.key"
            class="flex cursor-pointer flex-col rounded-lg border p-3 transition-colors"
            :class="
              form.preset === item.key
                ? 'border-primary bg-primary/5 ring-primary/30 ring-1'
                : 'border-border hover:bg-muted/40'
            "
            :data-preset-key="item.key"
            @click="selectPreset(item.key)"
          >
            <div class="mb-1.5 flex items-center gap-2">
              <IconifyIcon class="size-4 shrink-0" :icon="item.brandIcon" />
              <span
                class="text-foreground whitespace-nowrap text-sm font-semibold leading-5"
              >
                {{ item.title }}
              </span>
            </div>
            <div class="mb-2 flex items-center">
              <Tag
                class="!m-0"
                :color="form.preset === item.key ? 'blue' : 'default'"
              >
                {{ item.badgeText }}
              </Tag>
            </div>
            <p class="text-muted-foreground m-0 text-xs leading-5">
              {{ item.description }}
            </p>
          </div>
        </div>
      </div>

      <Divider class="!my-2" />

      <div class="space-y-4">
        <div class="text-foreground text-sm font-semibold">
          2. 标识、品牌展示与回调地址预览
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              提供商显示名称 <span class="text-red-500">*</span>
            </label>
            <Input
              v-model:value="form.displayName"
              allow-clear
              :maxlength="128"
              :placeholder="activePreset.defaultDisplayNamePlaceholder"
              :status="errors.displayName ? 'error' : undefined"
              @change="clearFieldError('displayName')"
            />
            <p v-if="errors.displayName" class="m-0 text-xs text-red-500">
              {{ errors.displayName }}
            </p>
          </div>

          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              自定义提供商标识 ID（选填）
            </label>
            <Input
              v-model:value="form.identityProviderId"
              allow-clear
              class="font-mono"
              :maxlength="63"
              :placeholder="`例如 ${activePreset.suggestedIdpId}，留空自动生成 idp_...`"
              :status="errors.identityProviderId ? 'error' : undefined"
              @change="clearFieldError('identityProviderId')"
            />
            <p
              v-if="errors.identityProviderId"
              class="m-0 text-xs text-red-500"
            >
              {{ errors.identityProviderId }}
            </p>
            <p v-else class="text-muted-foreground m-0 text-xs">
              支持小写字母、数字与连字符（如
              <code class="font-mono">{{ activePreset.suggestedIdpId }}</code>
              ），创建后永久不可变。
            </p>
          </div>
        </div>

        <div
          class="border-primary/30 bg-primary/5 space-y-2 rounded-lg border px-3.5 py-3"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-foreground text-xs font-semibold">
              上游回调地址预览（Callback URL · 只读）
            </span>
            <Button
              v-if="callbackPreview.canCopy"
              size="small"
              type="link"
              @click="copyPreviewCallbackUrl"
            >
              复制预计地址
            </Button>
          </div>

          <div
            v-if="callbackPreview.status === 'ready'"
            class="bg-background border-border break-all rounded border px-2.5 py-1.5 font-mono text-xs"
          >
            {{ callbackPreview.previewUrl }}
          </div>
          <div
            v-else-if="callbackPreview.status === 'auto_generated'"
            class="text-muted-foreground bg-background/70 border-border rounded border border-dashed px-2.5 py-1.5 font-mono text-xs"
          >
            {{ callbackPreview.callbackPath }}
          </div>
          <p class="text-muted-foreground m-0 text-xs leading-5">
            {{ callbackPreview.hint }}
          </p>
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              自定义品牌图标 URL（选填）
            </label>
            <Input
              v-model:value="form.logoUri"
              allow-clear
              :maxlength="512"
              placeholder="留空默认使用内置品牌图标（https://...）"
              :status="errors.logoUri ? 'error' : undefined"
              @change="clearFieldError('logoUri')"
            />
            <p v-if="errors.logoUri" class="m-0 text-xs text-red-500">
              {{ errors.logoUri }}
            </p>
          </div>

          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              备注说明（选填）
            </label>
            <Input
              v-model:value="form.description"
              allow-clear
              :maxlength="256"
              placeholder="简要说明用途或所属组织"
            />
          </div>
        </div>
      </div>

      <Divider class="!my-2" />

      <div class="space-y-4">
        <div class="text-foreground text-sm font-semibold">
          3. 上游协议凭据与权限范围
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
            v-model:value="form.issuer"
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
          <p v-else class="text-muted-foreground m-0 text-xs">
            系统将按需通过
            <code class="font-mono">/.well-known/openid-configuration</code>
            自动发现授权与令牌端点。
          </p>
        </div>

        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              Client ID <span class="text-red-500">*</span>
            </label>
            <Input
              v-model:value="form.clientId"
              allow-clear
              autocomplete="off"
              class="font-mono"
              :maxlength="256"
              placeholder="上游应用分配的 Client ID"
              :status="errors.clientId ? 'error' : undefined"
              @change="clearFieldError('clientId')"
            />
            <p v-if="errors.clientId" class="m-0 text-xs text-red-500">
              {{ errors.clientId }}
            </p>
          </div>

          <div class="space-y-1.5">
            <label class="text-foreground block text-sm font-medium">
              Client Secret <span class="text-red-500">*</span>
            </label>
            <InputPassword
              v-model:value="form.clientSecret"
              autocomplete="new-password"
              class="font-mono"
              :maxlength="512"
              placeholder="写入后采用 AES-256-GCM 静态加密存储"
              :status="errors.clientSecret ? 'error' : undefined"
              @change="clearFieldError('clientSecret')"
            />
            <p v-if="errors.clientSecret" class="m-0 text-xs text-red-500">
              {{ errors.clientSecret }}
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
                :checked="form.scopes.includes(scope.value)"
                :disabled="Boolean(scope.required)"
                @change="
                  (e) =>
                    handleToggleScope(scope.value, Boolean(e.target.checked))
                "
              >
                <span class="text-sm font-medium">{{ scope.label }}</span>
              </Checkbox>
              <p class="text-muted-foreground mt-0.5 mb-0 pl-6 text-xs">
                {{ scope.description }}
              </p>
            </div>
          </div>

          <div class="space-y-1 pt-1">
            <Input
              v-model:value="form.customScopesText"
              allow-clear
              class="font-mono text-xs"
              placeholder="附加自定义 Scopes（选填，多个以空格或逗号分隔，如 groups, offline_access）"
              @change="clearFieldError('scopes')"
            />
          </div>

          <p v-if="errors.scopes" class="m-0 text-xs text-red-500">
            {{ errors.scopes }}
          </p>

          <Alert
            v-if="missingGithubEmailScope"
            description="许多 GitHub 用户在公开资料中隐藏了邮箱，建议勾选 user:email 以确保能拉取已验证主邮箱完成注册或关联。"
            message="建议保留 user:email 权限范围"
            show-icon
            type="warning"
          />
        </div>
      </div>

      <Divider class="!my-2" />

      <div class="space-y-4">
        <div class="text-foreground text-sm font-semibold">
          4. 自动注册与同邮箱关联策略
        </div>

        <div
          class="border-border bg-muted/30 flex items-center justify-between gap-4 rounded-md border px-3.5 py-3"
        >
          <div class="space-y-0.5">
            <div class="text-foreground text-sm font-medium">
              允许首次登录自动注册（JIT Provisioning）
            </div>
            <div class="text-muted-foreground text-xs">
              开启后，持有已验证外部邮箱的新用户首次通过该提供商登录时将自动创建活跃账号，并在注册页展示快捷入口；关闭则仅允许已绑定或已有账号登录。
            </div>
          </div>
          <Switch v-model:checked="form.allowAutoSignup" />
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
            :value="form.emailLinkingPolicy"
            @change="handleEmailLinkingPolicyChange"
          />
          <p class="text-muted-foreground m-0 text-xs leading-5">
            {{
              EMAIL_LINKING_POLICY_OPTIONS.find(
                (item) => item.value === form.emailLinkingPolicy,
              )?.description
            }}
          </p>
        </div>
      </div>
    </div>
  </Drawer>
</template>
