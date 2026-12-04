<script lang="ts" setup>
import type { Organization } from '@plateau/api/plateau/resourcemanager/v1';

import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenModal } from '@vben/common-ui';
import { LOGIN_PATH } from '@vben/constants';

import { Alert, Descriptions, Input, message, Tag } from 'ant-design-vue';

import { createAdminApi, resolveAdminApiError } from '#/api';
import { useAuthStore } from '#/store';

import {
  getOrganizationKindBadge,
  MAX_FREEZE_REASON_LENGTH,
  resolveOrganizationResourceName,
  validateFreezeReason,
} from '../schemas';

export interface FreezeOrganizationModalPayload {
  mode: 'freeze' | 'unfreeze';
  organization: Organization;
}

const emit = defineEmits<{
  completed: [organization: Organization];
  stale: [organization: Organization];
}>();

const Textarea = Input.TextArea;

const router = useRouter();
const authStore = useAuthStore();

const mode = ref<'freeze' | 'unfreeze'>('freeze');
const targetOrg = ref<null | Organization>(null);
const reason = ref('');
const reasonError = ref('');

const isFreeze = computed(() => mode.value === 'freeze');
const isPersonalOrg = computed(
  () => targetOrg.value?.kind === 'ORGANIZATION_KIND_PERSONAL',
);
const kindBadge = computed(() =>
  getOrganizationKindBadge(targetOrg.value?.kind),
);

function handleReasonChange() {
  if (reasonError.value) {
    reasonError.value = validateFreezeReason(reason.value) ?? '';
  }
}

const [Modal, modalApi] = useVbenModal<FreezeOrganizationModalPayload>({
  onCancel() {
    modalApi.close();
  },
  async onConfirm() {
    if (!targetOrg.value) {
      return;
    }
    const orgSnapshot = targetOrg.value;
    const name = resolveOrganizationResourceName(orgSnapshot);
    const etag = orgSnapshot.etag ?? '';

    if (isFreeze.value) {
      const validationErr = validateFreezeReason(reason.value);
      if (validationErr) {
        reasonError.value = validationErr;
        return;
      }
    }

    modalApi.setState({ confirmLoading: true });
    try {
      const updated = isFreeze.value
        ? await createAdminApi().tenants.FreezeOrganization({
            etag,
            name,
            reason: reason.value.trim(),
          })
        : await createAdminApi().tenants.UnfreezeOrganization({
            etag,
            name,
          });
      modalApi.close();
      message.success(
        isFreeze.value
          ? '组织已冻结，下属项目写操作已锁定'
          : '组织已解冻恢复正常',
      );
      emit('completed', updated);
    } catch (error) {
      const resolved = resolveAdminApiError(error, 'update');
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
      message.error(resolved.message);
      if (resolved.shouldRefreshRecord) {
        modalApi.close();
        emit('stale', orgSnapshot);
      }
    } finally {
      modalApi.setState({ confirmLoading: false });
    }
  },
  onOpenChange(isOpen) {
    if (!isOpen) {
      targetOrg.value = null;
      reason.value = '';
      reasonError.value = '';
      return;
    }
    const payload = modalApi.getData();
    mode.value = payload?.mode ?? 'freeze';
    targetOrg.value = payload?.organization ?? null;
    reason.value = '';
    reasonError.value = '';
    modalApi.setState({
      confirmText: isFreeze.value ? '确认冻结组织' : '确认解冻组织',
      title: isFreeze.value ? '冻结租户组织' : '解冻租户组织',
    });
  },
});
</script>

<template>
  <Modal class="w-full max-w-[540px]">
    <div v-if="targetOrg" class="space-y-4">
      <Alert
        v-if="isFreeze"
        :description="
          isPersonalOrg
            ? '冻结后该用户的个人工作区及其下属项目的全部变更、删除与成员操作将被锁定，仅保留元数据只读访问；可随时解冻恢复。'
            : '冻结后该组织及其下属全部项目的创建、编辑、软删除与成员变更操作将被锁定，仅保留元数据只读访问；可随时解冻恢复。'
        "
        :message="isPersonalOrg ? '即将冻结个人空间组织' : '冻结影响范围提示'"
        show-icon
        type="warning"
      />
      <Alert
        v-else
        description="解冻后将立即恢复该组织及下属项目的正常读写与成员管理能力，并清空当前记录的冻结原因。"
        message="恢复活跃状态"
        show-icon
        type="info"
      />

      <Descriptions bordered :column="1" size="small">
        <Descriptions.Item label="组织名称">
          <span class="font-medium">{{ targetOrg.displayName || '—' }}</span>
        </Descriptions.Item>
        <Descriptions.Item label="标识（Slug）">
          <span class="font-mono text-xs">{{ targetOrg.slug || '—' }}</span>
        </Descriptions.Item>
        <Descriptions.Item label="组织类型">
          <Tag class="!m-0" :color="kindBadge.color">{{ kindBadge.text }}</Tag>
        </Descriptions.Item>
        <Descriptions.Item label="组织 ID">
          <span class="font-mono text-xs">{{
            targetOrg.organizationId || '—'
          }}</span>
        </Descriptions.Item>
        <Descriptions.Item v-if="!isFreeze" label="当前冻结原因">
          <span
            v-if="targetOrg.freezeReason"
            class="whitespace-pre-wrap text-xs"
          >
            {{ targetOrg.freezeReason }}
          </span>
          <span v-else class="text-muted-foreground text-xs">
            未填写对外展示原因
          </span>
        </Descriptions.Item>
      </Descriptions>

      <div v-if="isFreeze" class="space-y-1.5">
        <label class="text-foreground block text-sm font-medium">
          冻结原因（选填）
        </label>
        <Textarea
          v-model:value="reason"
          :auto-size="{ maxRows: 5, minRows: 3 }"
          :maxlength="MAX_FREEZE_REASON_LENGTH"
          placeholder="选填；如填写将保存于组织状态中并可能对组织成员可见，留空则不向组织用户展示具体原因"
          show-count
          :status="reasonError ? 'error' : undefined"
          @change="handleReasonChange"
        />
        <p v-if="reasonError" class="m-0 text-xs text-red-500">
          {{ reasonError }}
        </p>
        <p v-else class="text-muted-foreground m-0 text-xs">
          该字段会随组织详情返回；如果不希望向组织成员披露内部风控细节，请留空。
        </p>
      </div>
    </div>
  </Modal>
</template>
