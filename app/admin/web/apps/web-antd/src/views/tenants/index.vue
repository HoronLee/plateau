<script lang="ts" setup>
import type { User } from '@plateau/api/plateau/identity/v1';
import type { Organization } from '@plateau/api/plateau/resourcemanager/v1';

import type {
  CursorPaginationState,
  OrganizationsSearchFormValues,
  TenantsViewMode,
} from './schemas';

import { computed, nextTick, onUnmounted, ref, toRaw, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';

import { Page, useVbenDrawer, useVbenModal } from '@vben/common-ui';
import { LOGIN_PATH } from '@vben/constants';

import {
  Alert,
  Button,
  message,
  Segmented,
  Select,
  Space,
  Tag,
  Tooltip,
} from 'ant-design-vue';

import { useVbenVxeGrid } from '#/adapter/vxe-table';
import { createAdminApi, resolveAdminApiError } from '#/api';
import { useAuthStore } from '#/store';

import FreezeOrganizationModalComp from './components/freeze-organization-modal.vue';
import TenantDetailDrawerComp from './components/tenant-detail-drawer.vue';
import {
  applyCursorPage,
  buildOrganizationsListRequest,
  createCursorPagination,
  createDefaultOrganizationsSearchFormValues,
  currentCursorToken,
  getOrganizationKindBadge,
  getOrganizationsGridColumns,
  getOrganizationsSearchFormSchema,
  getOrganizationStateBadge,
  nextCursorPage,
  prevCursorPage,
  resolveOrganizationResourceName,
} from './schemas';
import { formatUserSummary, lookupUsersIntoCache } from './user-lookup';

defineOptions({ name: 'AdminTenantsPage' });

const route = useRoute();
const router = useRouter();
const authStore = useAuthStore();

const initialView: TenantsViewMode =
  route.query.view === 'deleted' ? 'deleted' : 'active';
const viewMode = ref<TenantsViewMode>(initialView);

const cursorState = ref<CursorPaginationState>(createCursorPagination(20));
const listLoading = ref(false);
const bannerError = ref('');
const lastQuerySignature = ref('');
const preserveCursorOnce = ref(false);
const ownerUserCache = ref<Record<string, null | User>>({});
const syncedOrganization = ref<null | Organization>(null);
const detailRefreshTarget = ref<null | { resourceName: string; seq: number }>(
  null,
);
let detailRefreshSeq = 0;

let listAbortController: AbortController | null = null;
let ownerLookupAbortController: AbortController | null = null;

function cancelListRequest() {
  listAbortController?.abort();
  listAbortController = null;
}

function cancelOwnerLookup() {
  ownerLookupAbortController?.abort();
  ownerLookupAbortController = null;
}

onUnmounted(() => {
  cancelListRequest();
  cancelOwnerLookup();
});

const canManageTenants = computed(() =>
  authStore.hasPermission('manage_tenants'),
);
const canManageUsers = computed(() => authStore.hasPermission('manage_users'));

async function handleUnauthenticatedRedirect(msg: string) {
  message.warning(msg);
  authStore.markUnauthenticated();
  await router.replace({
    path: LOGIN_PATH,
    query: { redirect: router.currentRoute.value.fullPath },
  });
}

const [DetailDrawer, detailDrawerApi] = useVbenDrawer({
  connectedComponent: TenantDetailDrawerComp,
});

const [FreezeModal, freezeModalApi] = useVbenModal({
  connectedComponent: FreezeOrganizationModalComp,
});

async function syncSearchFormValues(nextValues: OrganizationsSearchFormValues) {
  await gridApi.formApi.setValues(nextValues);
  gridApi.formApi.setLatestSubmissionValues(toRaw({ ...nextValues }));
}

const [Grid, gridApi] = useVbenVxeGrid<
  Organization,
  OrganizationsSearchFormValues
>({
  formOptions: {
    collapsed: false,
    handleReset: async () => {
      await syncSearchFormValues(
        createDefaultOrganizationsSearchFormValues(viewMode.value),
      );
      cursorState.value = createCursorPagination(cursorState.value.pageSize);
      lastQuerySignature.value = '';
      await gridApi.query();
    },
    schema: getOrganizationsSearchFormSchema(initialView),
    showCollapseButton: false,
    submitOnChange: false,
    submitOnEnter: true,
    wrapperClass: 'grid-cols-1 md:grid-cols-2 lg:grid-cols-3',
  },
  gridOptions: {
    columns: getOrganizationsGridColumns(initialView),
    height: 'auto',
    keepSource: false,
    pagerConfig: {
      enabled: false,
    },
    proxyConfig: {
      ajax: {
        query: async (
          _params: unknown,
          rawFormValues?: OrganizationsSearchFormValues,
        ) => {
          const formValues: OrganizationsSearchFormValues = rawFormValues ?? {};
          const signaturePayload = buildOrganizationsListRequest(
            viewMode.value,
            formValues,
            cursorState.value.pageSize,
            '',
          );
          const nextSignature = JSON.stringify({
            filter: signaturePayload.filter ?? '',
            orderBy: signaturePayload.orderBy ?? '',
            pageSize: cursorState.value.pageSize,
            viewMode: viewMode.value,
          });

          if (
            !preserveCursorOnce.value &&
            nextSignature !== lastQuerySignature.value
          ) {
            cursorState.value = createCursorPagination(
              cursorState.value.pageSize,
            );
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
      keyField: 'organizationId',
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

async function enrichOwnerUsers(orgs: Organization[]) {
  if (!canManageUsers.value) {
    return;
  }
  cancelOwnerLookup();
  const controller = new AbortController();
  ownerLookupAbortController = controller;
  const nextCache = await lookupUsersIntoCache({
    cache: ownerUserCache.value,
    canManageUsers: canManageUsers.value,
    ids: orgs.map((item) => item.ownerUserId),
    signal: controller.signal,
  });
  if (ownerLookupAbortController === controller) {
    ownerUserCache.value = nextCache;
  }
}

async function executeListQuery(
  formValues: OrganizationsSearchFormValues,
): Promise<{ items: Organization[]; total: number }> {
  cancelListRequest();
  const controller = new AbortController();
  listAbortController = controller;
  listLoading.value = true;

  try {
    const activeToken = currentCursorToken(cursorState.value) ?? '';
    const request = buildOrganizationsListRequest(
      viewMode.value,
      formValues,
      cursorState.value.pageSize,
      activeToken,
    );
    const response = await createAdminApi(
      controller.signal,
    ).tenants.ListOrganizations(request);
    bannerError.value = '';

    const organizations = response.organizations ?? [];
    const applied = applyCursorPage(cursorState.value, {
      itemCount: organizations.length,
      nextPageToken: response.nextPageToken,
      totalSize: response.totalSize,
    });
    cursorState.value = applied.state;

    if (applied.fallbackToPreviousPage) {
      return await executeListQuery(formValues);
    }

    void enrichOwnerUsers(organizations);

    return {
      items: organizations,
      total: cursorState.value.totalSize,
    };
  } catch (error) {
    const resolved = resolveAdminApiError(error);
    if (!resolved.silent) {
      if (!resolved.preserveSession) {
        await handleUnauthenticatedRedirect(resolved.message);
      } else if (
        resolved.category === 'unavailable' ||
        resolved.category === 'network' ||
        resolved.category === 'timeout' ||
        resolved.category === 'forbidden'
      ) {
        bannerError.value = resolved.message;
        if (resolved.category === 'forbidden') {
          await authStore.ensureSession(true);
        }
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

async function handleSwitchView(nextValue: number | string) {
  const nextMode: TenantsViewMode =
    nextValue === 'deleted' ? 'deleted' : 'active';
  if (nextMode === viewMode.value) {
    return;
  }
  cancelListRequest();
  viewMode.value = nextMode;
  cursorState.value = createCursorPagination(cursorState.value.pageSize);
  lastQuerySignature.value = '';

  await router.replace({
    path: '/tenants',
    query: nextMode === 'deleted' ? { view: 'deleted' } : {},
  });

  gridApi.setState({
    formOptions: {
      collapsed: false,
      schema: getOrganizationsSearchFormSchema(nextMode),
      showCollapseButton: false,
      submitOnChange: false,
      submitOnEnter: true,
      wrapperClass: 'grid-cols-1 md:grid-cols-2 lg:grid-cols-3',
    },
  });
  gridApi.setGridOptions({
    columns: getOrganizationsGridColumns(nextMode),
    data: [],
  });
  await nextTick();
  await syncSearchFormValues(
    createDefaultOrganizationsSearchFormValues(nextMode),
  );
  await gridApi.query();
}

async function handleFirstPage() {
  if (cursorState.value.currentPageIndex === 0) {
    return;
  }
  cursorState.value = createCursorPagination(cursorState.value.pageSize);
  await reloadKeepingCurrentCursor();
}

async function handlePrevPage() {
  const prev = prevCursorPage(cursorState.value);
  if (!prev) {
    return;
  }
  cursorState.value = prev;
  await reloadKeepingCurrentCursor();
}

async function handleNextPage() {
  const next = nextCursorPage(cursorState.value);
  if (!next) {
    return;
  }
  cursorState.value = next;
  await reloadKeepingCurrentCursor();
}

async function handlePageSizeChange(nextSize: unknown) {
  const parsed = Number(nextSize) || 20;
  cursorState.value = createCursorPagination(parsed);
  lastQuerySignature.value = '';
  await gridApi.query();
}

function openDetailDrawer(row: Organization) {
  detailDrawerApi
    .setData({ resourceName: resolveOrganizationResourceName(row) })
    .open();
}

function openFreezeModal(row: Organization, mode: 'freeze' | 'unfreeze') {
  if (!canManageTenants.value) {
    return;
  }
  freezeModalApi.setData({ mode, organization: row }).open();
}

function handleRequestFreeze(row: Organization) {
  openFreezeModal(row, 'freeze');
}

function handleRequestUnfreeze(row: Organization) {
  openFreezeModal(row, 'unfreeze');
}

async function handleGovernanceCompleted(updated: Organization) {
  syncedOrganization.value = updated;
  await reloadKeepingCurrentCursor();
}

async function handleGovernanceStale(staleOrg: Organization) {
  detailRefreshSeq += 1;
  detailRefreshTarget.value = {
    resourceName: resolveOrganizationResourceName(staleOrg),
    seq: detailRefreshSeq,
  };
  await reloadKeepingCurrentCursor();
}

async function jumpToUser(userId: string | undefined) {
  const cleanId = userId?.trim();
  if (!cleanId || !canManageUsers.value) {
    return;
  }
  await router.push({
    path: '/users',
    query: { userId: cleanId },
  });
}

watch(
  () => route.query.view,
  async (nextQueryView) => {
    const desired: TenantsViewMode =
      nextQueryView === 'deleted' ? 'deleted' : 'active';
    if (desired !== viewMode.value) {
      await handleSwitchView(desired);
    }
  },
);

watch(
  () => route.query.organizationId,
  async (rawOrgId) => {
    const cleanOrgId = Array.isArray(rawOrgId)
      ? rawOrgId[0]?.trim()
      : rawOrgId?.trim();
    if (!cleanOrgId) {
      return;
    }
    const nextQuery = { ...route.query };
    delete nextQuery.organizationId;
    await router.replace({ path: '/tenants', query: nextQuery });
    await nextTick();
    detailDrawerApi
      .setData({
        resourceName: resolveOrganizationResourceName({
          organizationId: cleanOrgId,
        }),
      })
      .open();
  },
  { flush: 'post', immediate: true },
);
</script>

<template>
  <Page auto-content-height title="SaaS 租户组织管理">
    <div class="flex h-full flex-col gap-3">
      <Alert
        v-if="bannerError"
        :description="bannerError"
        message="租户管理服务暂时不可用"
        show-icon
        type="error"
      >
        <template #action>
          <Button
            :loading="listLoading"
            size="small"
            type="primary"
            @click="reloadKeepingCurrentCursor"
          >
            立即重试
          </Button>
        </template>
      </Alert>

      <Alert
        v-if="viewMode === 'deleted'"
        description="已软删除组织仅保留历史只读巡检视图（含下属项目与成员记录），不再支持冻结或解冻操作。"
        message="已删除组织只读快照"
        show-icon
        type="info"
      />

      <div class="min-h-0 flex-1">
        <Grid>
          <template #toolbar-actions>
            <Space wrap>
              <Segmented
                :options="[
                  { label: '正常与冻结组织', value: 'active' },
                  { label: '已删除组织（回收站）', value: 'deleted' },
                ]"
                :value="viewMode"
                @change="handleSwitchView"
              />
              <Button
                :loading="listLoading"
                @click="reloadKeepingCurrentCursor"
              >
                刷新列表
              </Button>
            </Space>
          </template>

          <template #orgIdentity="{ row }">
            <div class="flex min-w-0 flex-col gap-0.5 py-1 text-left">
              <span
                class="text-foreground truncate font-medium"
                :title="row.displayName || undefined"
              >
                {{ row.displayName || '—' }}
              </span>
              <span
                class="text-muted-foreground truncate font-mono text-xs"
                :title="row.slug || undefined"
              >
                {{ row.slug || '—' }}
              </span>
            </div>
          </template>

          <template #organizationId="{ row }">
            <span class="font-mono text-xs">{{
              row.organizationId || '—'
            }}</span>
          </template>

          <template #kind="{ row }">
            <Tag class="!m-0" :color="getOrganizationKindBadge(row.kind).color">
              {{ getOrganizationKindBadge(row.kind).text }}
            </Tag>
          </template>

          <template #state="{ row }">
            <Space size="small" wrap>
              <Tooltip
                v-if="
                  row.state === 'ORGANIZATION_STATE_FROZEN' && row.freezeReason
                "
                :title="`冻结原因：${row.freezeReason}`"
              >
                <Tag class="!m-0" :color="getOrganizationStateBadge(row).color">
                  {{ getOrganizationStateBadge(row).text }}
                </Tag>
              </Tooltip>
              <Tag
                v-else
                class="!m-0"
                :color="getOrganizationStateBadge(row).color"
              >
                {{ getOrganizationStateBadge(row).text }}
              </Tag>
            </Space>
          </template>

          <template #owner="{ row }">
            <template v-if="row.ownerUserId">
              <div class="flex min-w-0 flex-col gap-0.5 py-0.5 text-left">
                <div class="flex items-center gap-1">
                  <Button
                    v-if="canManageUsers"
                    class="!h-auto !p-0 truncate"
                    size="small"
                    type="link"
                    @click="jumpToUser(row.ownerUserId)"
                  >
                    {{
                      formatUserSummary(row.ownerUserId, ownerUserCache).primary
                    }}
                  </Button>
                  <span v-else class="truncate font-mono text-xs">
                    {{
                      formatUserSummary(row.ownerUserId, ownerUserCache).primary
                    }}
                  </span>
                  <Tag
                    v-if="
                      formatUserSummary(row.ownerUserId, ownerUserCache)
                        .isDeleted
                    "
                    class="!m-0 shrink-0"
                    color="volcano"
                  >
                    已删
                  </Tag>
                </div>
                <span
                  v-if="
                    formatUserSummary(row.ownerUserId, ownerUserCache).secondary
                  "
                  class="text-muted-foreground truncate font-mono text-xs"
                >
                  {{
                    formatUserSummary(row.ownerUserId, ownerUserCache).secondary
                  }}
                </span>
              </div>
            </template>
            <span v-else class="text-muted-foreground text-xs">—</span>
          </template>

          <template #actions="{ row }">
            <Space class="justify-end" :size="4" wrap>
              <Button size="small" type="link" @click="openDetailDrawer(row)">
                查看详情
              </Button>
              <template v-if="viewMode === 'active' && canManageTenants">
                <Button
                  v-if="row.state === 'ORGANIZATION_STATE_ACTIVE'"
                  danger
                  size="small"
                  type="link"
                  @click="openFreezeModal(row, 'freeze')"
                >
                  冻结
                </Button>
                <Button
                  v-else-if="row.state === 'ORGANIZATION_STATE_FROZEN'"
                  size="small"
                  type="link"
                  @click="openFreezeModal(row, 'unfreeze')"
                >
                  解冻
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
          个组织 · 当前第
          <span class="text-foreground font-medium">{{
            cursorState.currentPageIndex + 1
          }}</span>
          页
        </div>
        <Space wrap>
          <span class="text-muted-foreground text-xs">每页条数</span>
          <Select
            :disabled="listLoading"
            :options="[
              { label: '10 条/页', value: 10 },
              { label: '20 条/页', value: 20 },
              { label: '50 条/页', value: 50 },
            ]"
            size="small"
            :value="cursorState.pageSize"
            @change="handlePageSizeChange"
          />
          <Button
            :disabled="listLoading || cursorState.currentPageIndex === 0"
            size="small"
            @click="handleFirstPage"
          >
            首页
          </Button>
          <Button
            :disabled="listLoading || cursorState.currentPageIndex === 0"
            size="small"
            @click="handlePrevPage"
          >
            上一页
          </Button>
          <Button
            :disabled="listLoading || !cursorState.nextPageToken"
            size="small"
            @click="handleNextPage"
          >
            下一页
          </Button>
        </Space>
      </div>
    </div>

    <DetailDrawer
      :refresh-target="detailRefreshTarget"
      :synced-organization="syncedOrganization"
      @request-freeze="handleRequestFreeze"
      @request-unfreeze="handleRequestUnfreeze"
    />

    <FreezeModal
      @completed="handleGovernanceCompleted"
      @stale="handleGovernanceStale"
    />
  </Page>
</template>
