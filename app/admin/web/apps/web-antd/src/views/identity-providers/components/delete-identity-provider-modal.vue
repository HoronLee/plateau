<script lang="ts" setup>
import type { IdentityProvider } from '@plateau/api/plateau/identity/v1';

import { computed, ref, watch } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenModal } from '@vben/common-ui';
import { LOGIN_PATH } from '@vben/constants';

import { Alert, Descriptions, Input, message, Tag } from 'ant-design-vue';

import { deleteIdentityProvider, resolveAdminApiError } from '#/api';
import { useAuthStore } from '#/store';

import {
  getTemplateBadge,
  isDeleteIdpIdConfirmed,
  parseLinkedUserCount,
  resolveIdentityProviderResourceName,
} from '../schemas';

export interface DeleteIdentityProviderModalPayload {
  provider: IdentityProvider;
}

const emit = defineEmits<{
  deleted: [provider: IdentityProvider];
}>();

const router = useRouter();
const authStore = useAuthStore();

const targetProvider = ref<IdentityProvider | null>(null);
const confirmIdpId = ref('');

const linkedCount = computed(() =>
  parseLinkedUserCount(targetProvider.value?.linkedUserCount),
);

const idpIdMatched = computed(() =>
  isDeleteIdpIdConfirmed(confirmIdpId.value, targetProvider.value?.idpId),
);

const impactDescription = computed(() => {
  if (linkedCount.value > 0) {
    return `当前共有 ${linkedCount.value} 位用户已关联此身份提供商。永久删除后将在同一事务内级联解除这 ${linkedCount.value} 位用户的外部身份绑定并清除连接器配置；若无本地密码的用户失去唯一外部登录方式，仍可通过已验证主邮箱使用「忘记密码」流程自助设置密码恢复登录。`;
  }
  return '当前暂无已关联用户（0 人）。永久删除将物理清除该身份提供商配置与加密密钥记录，此操作不可恢复。';
});

const [Modal, modalApi] = useVbenModal<DeleteIdentityProviderModalPayload>({
  confirmText: '确认永久删除',
  onCancel() {
    modalApi.close();
  },
  async onConfirm() {
    if (!targetProvider.value || !idpIdMatched.value) {
      return;
    }
    const snapshot = targetProvider.value;
    const name = resolveIdentityProviderResourceName(snapshot);

    modalApi.setState({ confirmLoading: true });
    try {
      await deleteIdentityProvider({
        ...(snapshot.etag ? { etag: snapshot.etag } : {}),
        name,
      });
      modalApi.close();
      message.success('外部身份提供商已永久删除，关联的用户外部绑定已同步清理');
      emit('deleted', snapshot);
    } catch (error) {
      const resolved = resolveAdminApiError(error, 'delete');
      if (resolved.silent) {
        return;
      }
      if (!resolved.preserveSession) {
        modalApi.close();
        message.warning(resolved.message);
        authStore.markUnauthenticated();
        await router.replace({
          path: LOGIN_PATH,
          query: { redirect: router.currentRoute.value.fullPath },
        });
        return;
      }
      if (resolved.category === 'not_found') {
        modalApi.close();
        message.warning(resolved.message);
        emit('deleted', snapshot);
        return;
      }
      message.error(resolved.message);
    } finally {
      modalApi.setState({ confirmLoading: false });
    }
  },
  onOpenChange(isOpen) {
    if (!isOpen) {
      targetProvider.value = null;
      confirmIdpId.value = '';
      return;
    }
    const payload = modalApi.getData();
    targetProvider.value = payload?.provider ?? null;
    confirmIdpId.value = '';
    modalApi.setState({ confirmDisabled: true });
  },
  title: '永久删除外部身份提供商',
});

watch(idpIdMatched, (matched) => {
  modalApi.setState({ confirmDisabled: !matched });
});
</script>

<template>
  <Modal class="w-full max-w-[560px]">
    <div class="space-y-4">
      <Alert
        :description="impactDescription"
        :message="
          linkedCount > 0
            ? `级联解绑高危警告：将影响 ${linkedCount} 位已关联用户`
            : '不可逆删除操作确认'
        "
        show-icon
        :type="linkedCount > 0 ? 'error' : 'warning'"
      />

      <Descriptions v-if="targetProvider" bordered :column="1" size="small">
        <Descriptions.Item label="提供商名称">
          <span class="font-semibold">{{
            targetProvider.displayName || '—'
          }}</span>
        </Descriptions.Item>
        <Descriptions.Item label="协议模板">
          <Tag :color="getTemplateBadge(targetProvider.template).color">
            {{ getTemplateBadge(targetProvider.template).text }}
          </Tag>
        </Descriptions.Item>
        <Descriptions.Item label="当前已关联用户">
          <Tag :color="linkedCount > 0 ? 'error' : 'default'">
            {{ linkedCount }} 人
          </Tag>
        </Descriptions.Item>
        <Descriptions.Item label="待删除提供商 ID">
          <code class="font-mono text-xs font-semibold">{{
            targetProvider.idpId || '—'
          }}</code>
        </Descriptions.Item>
      </Descriptions>

      <div class="space-y-2">
        <label class="text-foreground block text-sm font-medium">
          请输入上方完整提供商 ID 以解锁确认删除按钮：
        </label>
        <Input
          v-model:value="confirmIdpId"
          allow-clear
          autocomplete="off"
          class="font-mono"
          :placeholder="targetProvider?.idpId || '输入完整提供商 ID 确认'"
        />
      </div>
    </div>
  </Modal>
</template>
