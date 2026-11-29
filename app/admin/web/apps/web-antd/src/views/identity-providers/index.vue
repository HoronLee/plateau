<script lang="ts" setup>
import type { IdentityProvider } from '@plateau/api/plateau/iam/idp/v1';

import type {
  CursorPaginationState,
  IdentityProvidersSearchFormValues,
} from './schemas';

import { computed, nextTick, onUnmounted, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page, useVbenDrawer, useVbenModal } from '@vben/common-ui';
import { LOGIN_PATH } from '@vben/constants';
import { IconifyIcon } from '@vben/icons';

import {
  Avatar,
  Button,
  message,
  Popconfirm,
  Select,
  Space,
  Tag,
  Tooltip,
} from 'ant-design-vue';

import { useVbenVxeGrid } from '#/adapter/vxe-table';
import {
  disableIdentityProvider,
  enableIdentityProvider,
  listIdentityProviders,
  resolveAdminApiError,
} from '#/api';
import { useAuthStore } from '#/store';

import CreateIdentityProviderDrawerComp from './components/create-identity-provider-drawer.vue';
import DeleteIdentityProviderModalComp from './components/delete-identity-provider-modal.vue';
import IdentityProviderDetailDrawerComp from './components/identity-provider-detail-drawer.vue';
import {
  applyCursorPageResult,
  buildIdentityProvidersListRequest,
  createInitialCursorState,
  getAutoSignupBadge,
  getEmailLinkingPolicyBadge,
  getIdentityProvidersGridColumns,
  getIdentityProvidersSearchFormSchema,
  getIdentityProviderStatusBadge,
  getTemplateBadge,
  normalizeSafeHttpImageUrl,
  parseLinkedUserCount,
  resolveIdentityProviderDisplayName,
  resolveIdentityProviderResourceName,
  stepCursorNext,
  stepCursorPrev,
} from './schemas';

defineOptions({ name: 'AdminIdentityProvidersPage' });

const route = useRoute();
const router = useRouter();
const authStore = useAuthStore();

const cursorState = ref<CursorPaginationState>(createInitialCursorState(20));
const listLoading = ref(false);
const lastQuerySignature = ref('');
const preserveCursorOnce = ref(false);
const busyProviderMap = ref<Record<string, boolean>>({});

let listAbortController: AbortController | null = null;

function cancelListRequest() {
  listAbortController?.abort();
  listAbortController = null;
}

onUnmounted(() => {
  cancelListRequest();
});

const canManageIdps = computed(() => authStore.hasPermission('manage_idps'));

function isRowBusy(row: IdentityProvider): boolean {
  const key = row.idpId || row.name || '';
  return Boolean(key && busyProviderMap.value[key]);
}

function setRowBusy(row: IdentityProvider, busy: boolean) {
  const key = row.idpId || row.name || '';
  if (!key) {
    return;
  }
  busyProviderMap.value = {
    ...busyProviderMap.value,
    [key]: busy,
  };
}

async function handleUnauthenticatedRedirect(msg: string) {
  message.warning(msg);
  authStore.markUnauthenticated();
  await router.replace({
    path: LOGIN_PATH,
    query: { redirect: router.currentRoute.value.fullPath },
  });
}

async function copyIdpId(idpId?: string) {
  if (!idpId) {
    return;
  }
  try {
    await navigator.clipboard.writeText(idpId);
    message.success('已复制提供商 ID');
  } catch {
    message.error('复制提供商 ID 失败，请手动选中复制');
  }
}

const [CreateDrawer, createDrawerApi] = useVbenDrawer({
  connectedComponent: CreateIdentityProviderDrawerComp,
});

const [DetailDrawer, detailDrawerApi] = useVbenDrawer({
  connectedComponent: IdentityProviderDetailDrawerComp,
});

const [DeleteProviderModal, deleteProviderModalApi] = useVbenModal({
  connectedComponent: DeleteIdentityProviderModalComp,
});

const [Grid, gridApi] = useVbenVxeGrid<
  IdentityProvider,
  IdentityProvidersSearchFormValues
>({
  formOptions: {
    collapsed: false,
    schema: getIdentityProvidersSearchFormSchema(),
    showCollapseButton: false,
    submitOnChange: false,
    submitOnEnter: true,
    wrapperClass: 'grid-cols-1 md:grid-cols-2 lg:grid-cols-4',
  },
  gridOptions: {
    columns: getIdentityProvidersGridColumns(),
    height: 'auto',
    keepSource: false,
    pagerConfig: {
      enabled: false,
    },
    proxyConfig: {
      ajax: {
        query: async (
          _params: unknown,
          rawFormValues?: IdentityProvidersSearchFormValues,
        ) => {
          const formValues: IdentityProvidersSearchFormValues =
            rawFormValues ?? {};
          const signaturePayload = buildIdentityProvidersListRequest(
            formValues,
            cursorState.value.pageSize,
            '',
          );
          const nextSignature = JSON.stringify({
            filter: signaturePayload.filter ?? '',
            orderBy: signaturePayload.orderBy ?? '',
            pageSize: cursorState.value.pageSize,
          });

          if (
            !preserveCursorOnce.value &&
            nextSignature !== lastQuerySignature.value
          ) {
            cursorState.value = {
              ...createInitialCursorState(cursorState.value.pageSize),
            };
          }
          preserveCursorOnce.value = false;
          lastQuerySignature.value = nextSignature;

          return await executeListQuery(formValues);
        },
      },
      autoLoad: true,
      enabled: true,
    },
    rowConfig: {
      isHover: true,
      keyField: 'idpId',
    },
    showHeaderOverflow: 'tooltip',
    showOverflow: false,
    toolbarConfig: {
      custom: false,
      refresh: false,
      search: true,
      zoom: false,
    },
  },
});

async function executeListQuery(
  formValues: IdentityProvidersSearchFormValues,
  retriedInvalidToken = false,
): Promise<{ items: IdentityProvider[]; total: number }> {
  cancelListRequest();
  const controller = new AbortController();
  listAbortController = controller;
  listLoading.value = true;

  try {
    const activeToken =
      cursorState.value.cursorStack[cursorState.value.currentPageIndex] ?? '';
    const request = buildIdentityProvidersListRequest(
      formValues,
      cursorState.value.pageSize,
      activeToken,
    );
    const response = await listIdentityProviders(request, controller.signal);
    const providers = response.identityProviders ?? [];
    const applied = applyCursorPageResult(
      cursorState.value,
      providers.length,
      response.nextPageToken,
      response.totalSize,
    );
    cursorState.value = applied.state;

    if (applied.fallbackToPreviousPage) {
      return await executeListQuery(formValues, retriedInvalidToken);
    }

    return {
      items: providers,
      total: cursorState.value.totalSize,
    };
  } catch (error) {
    const resolved = resolveAdminApiError(error);
    if (!resolved.silent) {
      if (!resolved.preserveSession) {
        await handleUnauthenticatedRedirect(resolved.message);
      } else if (
        resolved.category === 'invalid_argument' &&
        cursorState.value.currentPageIndex > 0 &&
        !retriedInvalidToken
      ) {
        cursorState.value = createInitialCursorState(
          cursorState.value.pageSize,
        );
        return await executeListQuery(formValues, true);
      } else {
        message.error(resolved.message);
      }
    }
    return {
      items: [],
      total: cursorState.value.totalSize,
    };
  } finally {
    if (listAbortController === controller) {
      listLoading.value = false;
    }
  }
}

async function reloadKeepingCurrentCursor() {
  preserveCursorOnce.value = true;
  await gridApi.query();
}

async function handleFirstPage() {
  if (cursorState.value.currentPageIndex === 0) {
    return;
  }
  cursorState.value = createInitialCursorState(cursorState.value.pageSize);
  await reloadKeepingCurrentCursor();
}

async function handlePrevPage() {
  const prev = stepCursorPrev(cursorState.value);
  if (!prev) {
    return;
  }
  cursorState.value = prev;
  await reloadKeepingCurrentCursor();
}

async function handleNextPage() {
  const next = stepCursorNext(cursorState.value);
  if (!next) {
    return;
  }
  cursorState.value = next;
  await reloadKeepingCurrentCursor();
}

async function handlePageSizeChange(nextSize: unknown) {
  const parsed = Number(nextSize) || 20;
  cursorState.value = createInitialCursorState(parsed);
  lastQuerySignature.value = '';
  await gridApi.query();
}

function openCreateDrawer() {
  if (!canManageIdps.value) {
    return;
  }
  createDrawerApi.open();
}

function openDetailDrawer(row: IdentityProvider, highlightCallback = false) {
  detailDrawerApi
    .setData({
      highlightCallback,
      initialProvider: row,
      resourceName: resolveIdentityProviderResourceName(row),
    })
    .open();
}

function openDeleteModal(row: IdentityProvider) {
  if (!canManageIdps.value) {
    return;
  }
  deleteProviderModalApi.setData({ provider: row }).open();
}

async function handleProviderCreated(created: IdentityProvider) {
  cursorState.value = createInitialCursorState(cursorState.value.pageSize);
  lastQuerySignature.value = '';
  await gridApi.query();
  openDetailDrawer(created, true);
}

async function handleDisableProvider(row: IdentityProvider) {
  const name = resolveIdentityProviderResourceName(row);
  setRowBusy(row, true);
  try {
    await disableIdentityProvider({
      etag: row.etag ?? '',
      name,
    });
    message.success('身份提供商已停用，新登录入口已隐藏（既有绑定保持不变）');
    await reloadKeepingCurrentCursor();
  } catch (error) {
    const resolved = resolveAdminApiError(error, 'update');
    if (!resolved.silent) {
      if (resolved.preserveSession) {
        message.error(resolved.message);
        if (resolved.shouldRefreshRecord) {
          await reloadKeepingCurrentCursor();
        }
      } else {
        await handleUnauthenticatedRedirect(resolved.message);
      }
    }
  } finally {
    setRowBusy(row, false);
  }
}

async function handleEnableProvider(row: IdentityProvider) {
  const name = resolveIdentityProviderResourceName(row);
  setRowBusy(row, true);
  try {
    await enableIdentityProvider({
      etag: row.etag ?? '',
      name,
    });
    message.success('身份提供商已重新启用');
    await reloadKeepingCurrentCursor();
  } catch (error) {
    const resolved = resolveAdminApiError(error, 'update');
    if (!resolved.silent) {
      if (resolved.preserveSession) {
        message.error(resolved.message);
        if (resolved.shouldRefreshRecord) {
          await reloadKeepingCurrentCursor();
        }
      } else {
        await handleUnauthenticatedRedirect(resolved.message);
      }
    }
  } finally {
    setRowBusy(row, false);
  }
}

watch(
  () => route.query.action,
  async (action) => {
    if (action !== 'create') {
      return;
    }
    const nextQuery = { ...route.query };
    delete nextQuery.action;
    await router.replace({ path: '/identity-providers', query: nextQuery });
    await nextTick();
    if (canManageIdps.value) {
      createDrawerApi.open();
    }
  },
  { flush: 'post', immediate: true },
);

watch(
  () => route.query.idpId,
  async (rawIdpId) => {
    const cleanIdpId = Array.isArray(rawIdpId)
      ? rawIdpId[0]?.trim()
      : rawIdpId?.trim();
    if (!cleanIdpId) {
      return;
    }
    const nextQuery = { ...route.query };
    delete nextQuery.idpId;
    await router.replace({ path: '/identity-providers', query: nextQuery });
    await nextTick();
    detailDrawerApi
      .setData({
        resourceName: resolveIdentityProviderResourceName({
          idpId: cleanIdpId,
        }),
      })
      .open();
  },
  { flush: 'post', immediate: true },
);
</script>

<template>
  <Page auto-content-height title="外部身份提供商管理">
    <div class="flex h-full flex-col gap-3">
      <div class="min-h-0 flex-1">
        <Grid>
          <template #toolbar-actions>
            <Space wrap>
              <Tooltip
                :title="
                  canManageIdps ? undefined : '当前账号缺少 manage_idps 权限'
                "
              >
                <Button
                  :disabled="!canManageIdps"
                  type="primary"
                  @click="openCreateDrawer"
                >
                  + 新建身份提供商
                </Button>
              </Tooltip>
              <Button
                :loading="listLoading"
                @click="reloadKeepingCurrentCursor"
              >
                刷新列表
              </Button>
            </Space>
          </template>

          <template #providerIdentity="{ row }">
            <div class="flex items-center gap-2.5 py-1 text-left">
              <Avatar
                v-if="normalizeSafeHttpImageUrl(row.logoUri)"
                class="shrink-0"
                shape="square"
                :size="32"
                :src="normalizeSafeHttpImageUrl(row.logoUri)"
              />
              <div
                v-else
                class="bg-muted border-border flex size-8 shrink-0 items-center justify-center rounded-md border"
              >
                <IconifyIcon
                  class="size-4"
                  :icon="getTemplateBadge(row.template).brandIcon"
                />
              </div>

              <div class="flex min-w-0 flex-1 flex-col gap-0.5">
                <span
                  class="text-foreground truncate font-medium leading-5"
                  :title="resolveIdentityProviderDisplayName(row)"
                >
                  {{ resolveIdentityProviderDisplayName(row) }}
                </span>
                <div class="flex items-center gap-1">
                  <code
                    class="text-muted-foreground truncate font-mono text-xs leading-4"
                    :title="row.idpId || undefined"
                  >
                    {{ row.idpId || '—' }}
                  </code>
                  <Button
                    v-if="row.idpId"
                    size="small"
                    type="link"
                    @click.stop="copyIdpId(row.idpId)"
                  >
                    复制
                  </Button>
                </div>
              </div>
            </div>
          </template>

          <template #template="{ row }">
            <Space :size="4" wrap>
              <Tag class="!m-0" :color="getTemplateBadge(row.template).color">
                <span class="inline-flex items-center gap-1">
                  <IconifyIcon
                    class="size-3"
                    :icon="getTemplateBadge(row.template).brandIcon"
                  />
                  <span>{{ getTemplateBadge(row.template).text }}</span>
                </span>
              </Tag>
              <span class="text-muted-foreground text-xs">
                {{ getTemplateBadge(row.template).protocolLabel }}
              </span>
            </Space>
          </template>

          <template #status="{ row }">
            <Tag
              class="!m-0"
              :color="getIdentityProviderStatusBadge(row.status).color"
            >
              {{ getIdentityProviderStatusBadge(row.status).text }}
            </Tag>
          </template>

          <template #policies="{ row }">
            <Space :size="4" wrap>
              <Tag
                class="!m-0"
                :color="getAutoSignupBadge(row.allowAutoSignup).color"
              >
                {{ getAutoSignupBadge(row.allowAutoSignup).text }}
              </Tag>
              <Tag
                class="!m-0"
                :color="
                  getEmailLinkingPolicyBadge(row.emailLinkingPolicy).color
                "
              >
                {{ getEmailLinkingPolicyBadge(row.emailLinkingPolicy).text }}
              </Tag>
            </Space>
          </template>

          <template #linkedUserCount="{ row }">
            <span class="font-mono text-sm font-medium">
              {{ parseLinkedUserCount(row.linkedUserCount) }}
            </span>
          </template>

          <template #actions="{ row }">
            <Space class="idp-row-actions justify-end" :size="4" wrap>
              <Button size="small" type="link" @click="openDetailDrawer(row)">
                {{ canManageIdps ? '详情与配置' : '查看详情' }}
              </Button>

              <template v-if="canManageIdps">
                <Popconfirm
                  v-if="row.status !== 'IDENTITY_PROVIDER_STATUS_DISABLED'"
                  cancel-text="取消"
                  ok-text="确认停用"
                  title="停用后将立即隐藏入口并阻断新发起的联邦登录与回调，既有已关联用户将保留，确认停用？"
                  @confirm="handleDisableProvider(row)"
                >
                  <Button
                    danger
                    :loading="isRowBusy(row)"
                    size="small"
                    type="link"
                  >
                    停用
                  </Button>
                </Popconfirm>
                <Popconfirm
                  v-else
                  cancel-text="取消"
                  ok-text="确认启用"
                  title="确认重新启用该身份提供商？"
                  @confirm="handleEnableProvider(row)"
                >
                  <Button :loading="isRowBusy(row)" size="small" type="link">
                    启用
                  </Button>
                </Popconfirm>

                <Button
                  danger
                  :disabled="isRowBusy(row)"
                  size="small"
                  type="link"
                  @click="openDeleteModal(row)"
                >
                  删除
                </Button>
              </template>
            </Space>
          </template>
        </Grid>
      </div>

      <div
        class="bg-card border-border flex flex-wrap items-center justify-between gap-3 rounded-md border px-4 py-2.5 text-sm"
      >
        <div class="text-muted-foreground">
          共
          <span class="text-foreground font-medium">{{
            cursorState.totalSize
          }}</span>
          条记录 · 当前第
          <span class="text-foreground font-medium">{{
            cursorState.currentPageIndex + 1
          }}</span>
          页
        </div>

        <Space wrap>
          <Select
            :disabled="listLoading"
            :options="[
              { label: '10 条 / 页', value: 10 },
              { label: '20 条 / 页', value: 20 },
              { label: '50 条 / 页', value: 50 },
            ]"
            size="small"
            style="width: 112px"
            :value="cursorState.pageSize"
            @change="handlePageSizeChange"
          />
          <Button
            :disabled="cursorState.currentPageIndex === 0 || listLoading"
            size="small"
            @click="handleFirstPage"
          >
            首页
          </Button>
          <Button
            :disabled="cursorState.currentPageIndex === 0 || listLoading"
            size="small"
            @click="handlePrevPage"
          >
            上一页
          </Button>
          <Button
            :disabled="!cursorState.nextPageToken || listLoading"
            size="small"
            type="primary"
            @click="handleNextPage"
          >
            下一页
          </Button>
        </Space>
      </div>
    </div>

    <CreateDrawer @created="handleProviderCreated" />
    <DetailDrawer
      @request-delete="openDeleteModal"
      @updated="reloadKeepingCurrentCursor"
    />
    <DeleteProviderModal @deleted="reloadKeepingCurrentCursor" />
  </Page>
</template>

<style scoped>
:deep(.vxe-body--column > .vxe-cell > .vxe-cell--wrapper) {
  min-width: 0;
  max-width: 100%;
}

:deep(.idp-row-actions .ant-btn-link) {
  padding-inline: 4px;
}
</style>
