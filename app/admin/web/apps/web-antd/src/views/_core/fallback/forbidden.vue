<script lang="ts" setup>
import { computed, ref } from 'vue';
import { useRouter } from 'vue-router';

import { Button, Result } from 'ant-design-vue';

import { useAuthStore } from '#/store';

defineOptions({ name: 'AdminForbiddenPage' });

const router = useRouter();
const authStore = useAuthStore();
const checking = ref(false);

const subtitle = computed(
  () =>
    authStore.accessErrorMessage ||
    '当前账号未获授平台管理员访问权限，无法进入管理工作台。',
);

async function handleLogoutAndSwitch() {
  await authStore.logout();
}

async function handleRetryAccess() {
  checking.value = true;
  try {
    const status = await authStore.retryAccess();
    if (status === 'authenticated') {
      await router.replace('/overview');
    } else if (status === 'unauthenticated') {
      authStore.redirectToLogin('/');
    } else if (status === 'unavailable') {
      await router.replace('/service-unavailable');
    }
  } finally {
    checking.value = false;
  }
}
</script>

<template>
  <div class="flex min-h-full items-center justify-center p-6">
    <Result status="403" :sub-title="subtitle" title="无管理访问权限">
      <template #extra>
        <div class="flex flex-wrap justify-center gap-3">
          <Button
            :loading="authStore.logoutLoading"
            type="primary"
            @click="handleLogoutAndSwitch"
          >
            退出当前账号并切换管理员登录
          </Button>
          <Button :loading="checking" @click="handleRetryAccess">
            重新检查权限
          </Button>
        </div>
      </template>
    </Result>
  </div>
</template>
