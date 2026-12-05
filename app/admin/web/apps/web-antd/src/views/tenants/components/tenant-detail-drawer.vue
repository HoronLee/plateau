<script lang="ts" setup>
import type { User } from '@plateau/api/plateau/identity/v1';
import type {
  Organization,
  OrganizationMember,
  OrganizationRole,
  Project,
  ProjectMember,
  ProjectRole,
} from '@plateau/api/plateau/resourcemanager/v1';

import type { CursorPaginationState } from '../schemas';

import { computed, onUnmounted, ref, watch } from 'vue';
import { useRouter } from 'vue-router';

import { useVbenDrawer } from '@vben/common-ui';
import { formatDateTime } from '@vben/utils';

import {
  Alert,
  Button,
  Card,
  Descriptions,
  Empty,
  message,
  Select,
  Skeleton,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Tooltip,
} from 'ant-design-vue';

import { createAdminApi, resolveAdminApiError } from '#/api';
import { useAuthStore } from '#/store';
import { warnAndRedirectToLogin } from '#/utils/unauthenticated';

import {
  applyCursorPage,
  buildOrganizationMembersListRequest,
  buildProjectMembersListRequest,
  buildProjectsListRequest,
  createCursorPagination,
  currentCursorToken,
  getOrganizationKindBadge,
  getOrganizationRoleBadge,
  getOrganizationStateBadge,
  getProjectMemberActorBadge,
  getProjectRoleBadge,
  getProjectStateBadge,
  nextCursorPage,
  prevCursorPage,
  resolveOrganizationResourceName,
  resolveProjectResourceName,
} from '../schemas';
import { formatUserSummary, lookupUsersIntoCache } from '../user-lookup';

export interface TenantDetailDrawerPayload {
  resourceName: string;
}

const props = defineProps<{
  refreshTarget?: null | { resourceName: string; seq: number };
  syncedOrganization?: null | Organization;
}>();

const emit = defineEmits<{
  requestFreeze: [organization: Organization];
  requestUnfreeze: [organization: Organization];
}>();

const TabPane = Tabs.TabPane;

const router = useRouter();
const authStore = useAuthStore();

const canManageTenants = computed(() =>
  authStore.hasPermission('manage_tenants'),
);
const canManageUsers = computed(() => authStore.hasPermission('manage_users'));
const canReadAudit = computed(() => authStore.hasPermission('read_audit'));

const activeTab = ref<'members' | 'overview' | 'projects'>('overview');
const loading = ref(false);
const loadError = ref('');
const detailOrg = ref<null | Organization>(null);

// 共享的组件级用户反查缓存，跨概览 / 组织成员 / 项目成员复用
const userCache = ref<Record<string, null | User>>({});

// 下属项目 Tab 状态
const projectsLoaded = ref(false);
const projectsLoading = ref(false);
const projectsError = ref('');
const projects = ref<Project[]>([]);
const showDeletedProjects = ref(false);
const projectsCursor = ref<CursorPaginationState>(createCursorPagination(10));

// 项目直属成员子面板状态
const selectedProject = ref<null | Project>(null);
const projectMembersLoading = ref(false);
const projectMembersError = ref('');
const projectMembers = ref<ProjectMember[]>([]);
const projectMemberRoleFilter = ref<'' | ProjectRole>('');
const projectMembersCursor = ref<CursorPaginationState>(
  createCursorPagination(10),
);

// 组织成员 Tab 状态
const orgMembersLoaded = ref(false);
const orgMembersLoading = ref(false);
const orgMembersError = ref('');
const orgMembers = ref<OrganizationMember[]>([]);
const orgMemberRoleFilter = ref<'' | OrganizationRole>('');
const orgMembersCursor = ref<CursorPaginationState>(createCursorPagination(10));

let detailAbortController: AbortController | null = null;
let projectsAbortController: AbortController | null = null;
let orgMembersAbortController: AbortController | null = null;
let projectMembersAbortController: AbortController | null = null;
let userLookupAbortController: AbortController | null = null;

function cancelAllRequests() {
  detailAbortController?.abort();
  detailAbortController = null;
  projectsAbortController?.abort();
  projectsAbortController = null;
  orgMembersAbortController?.abort();
  orgMembersAbortController = null;
  projectMembersAbortController?.abort();
  projectMembersAbortController = null;
  userLookupAbortController?.abort();
  userLookupAbortController = null;
}

onUnmounted(() => {
  cancelAllRequests();
});

const isDeleted = computed(
  () =>
    Boolean(detailOrg.value?.deleteTime) ||
    detailOrg.value?.state === 'ORGANIZATION_STATE_DELETED',
);
const isFrozen = computed(
  () =>
    !isDeleted.value && detailOrg.value?.state === 'ORGANIZATION_STATE_FROZEN',
);
const isActive = computed(
  () =>
    !isDeleted.value && detailOrg.value?.state === 'ORGANIZATION_STATE_ACTIVE',
);
const kindBadge = computed(() =>
  getOrganizationKindBadge(detailOrg.value?.kind),
);
const stateBadge = computed(() =>
  getOrganizationStateBadge(detailOrg.value ?? undefined),
);
const ownerSummary = computed(() =>
  formatUserSummary(detailOrg.value?.ownerUserId, userCache.value),
);

const PROJECT_TABLE_COLUMNS = [
  { dataIndex: 'displayName', key: 'project', title: '项目名称 / Slug' },
  { dataIndex: 'state', key: 'state', title: '状态', width: 100 },
  { dataIndex: 'createTime', key: 'createTime', title: '创建时间', width: 165 },
  { align: 'right' as const, key: 'actions', title: '操作', width: 150 },
];

const MEMBER_TABLE_COLUMNS = [
  { dataIndex: 'userId', key: 'user', title: '成员用户' },
  { dataIndex: 'role', key: 'role', title: '角色', width: 155 },
  { dataIndex: 'createTime', key: 'createTime', title: '加入时间', width: 165 },
];

const PROJECT_MEMBER_TABLE_COLUMNS = [
  { dataIndex: 'actorId', key: 'actor', title: '直属成员主体' },
  { dataIndex: 'roles', key: 'roles', title: '项目角色', width: 220 },
  { dataIndex: 'createTime', key: 'createTime', title: '加入时间', width: 165 },
];

const ORG_ROLE_OPTIONS = [
  { label: '全部角色', value: '' },
  { label: '所有者（Owner）', value: 'ORGANIZATION_ROLE_OWNER' },
  { label: '管理员（Admin）', value: 'ORGANIZATION_ROLE_ADMIN' },
  { label: '成员（Member）', value: 'ORGANIZATION_ROLE_MEMBER' },
];

const PROJECT_ROLE_OPTIONS = [
  { label: '全部角色', value: '' },
  { label: '项目管理员（Admin）', value: 'PROJECT_ROLE_ADMIN' },
  { label: '编辑者（Editor）', value: 'PROJECT_ROLE_EDITOR' },
  { label: '只读成员（Viewer）', value: 'PROJECT_ROLE_VIEWER' },
];

function handleUnauthenticatedRedirect(msg: string) {
  drawerApi.close();
  warnAndRedirectToLogin(authStore, msg);
}

async function copyText(text: string | undefined, label: string) {
  const clean = text?.trim();
  if (!clean) {
    return;
  }
  try {
    await navigator.clipboard.writeText(clean);
    message.success(`已复制${label}`);
  } catch {
    message.warning('当前浏览器环境不支持自动复制，请手动选择复制');
  }
}

async function enrichUsers(ids: Array<null | string | undefined>) {
  if (!canManageUsers.value) {
    return;
  }
  userLookupAbortController?.abort();
  const controller = new AbortController();
  userLookupAbortController = controller;
  const nextCache = await lookupUsersIntoCache({
    cache: userCache.value,
    canManageUsers: canManageUsers.value,
    ids,
    signal: controller.signal,
  });
  if (userLookupAbortController === controller) {
    userCache.value = nextCache;
  }
}

async function fetchOrganizationDetail(resourceName: string) {
  detailAbortController?.abort();
  const controller = new AbortController();
  detailAbortController = controller;
  loading.value = true;
  loadError.value = '';
  try {
    const org = await createAdminApi(controller.signal).tenants.GetOrganization(
      {
        name: resourceName,
      },
    );
    if (detailAbortController !== controller) {
      return;
    }
    detailOrg.value = org;
    if (org.deleteTime || org.state === 'ORGANIZATION_STATE_DELETED') {
      showDeletedProjects.value = true;
    }
    if (org.ownerUserId) {
      void enrichUsers([org.ownerUserId]);
    }
  } catch (error) {
    const resolved = resolveAdminApiError(error);
    if (resolved.silent) {
      return;
    }
    if (!resolved.preserveSession) {
      handleUnauthenticatedRedirect(resolved.message);
      return;
    }
    loadError.value = resolved.message;
  } finally {
    if (detailAbortController === controller) {
      loading.value = false;
    }
  }
}

async function fetchProjects() {
  if (!detailOrg.value) {
    return;
  }
  projectsAbortController?.abort();
  const controller = new AbortController();
  projectsAbortController = controller;
  projectsLoading.value = true;
  projectsError.value = '';
  try {
    const parent = resolveOrganizationResourceName(detailOrg.value);
    // 已软删除组织查询下属项目必须传 showDeleted=true，避免下游父组织校验返回 404
    const effectiveShowDeleted = isDeleted.value || showDeletedProjects.value;
    const token = currentCursorToken(projectsCursor.value) ?? '';
    const response = await createAdminApi(
      controller.signal,
    ).tenants.ListProjects(
      buildProjectsListRequest(
        parent,
        effectiveShowDeleted,
        projectsCursor.value.pageSize,
        token,
      ),
    );
    if (projectsAbortController !== controller) {
      return;
    }
    const items = response.projects ?? [];
    const applied = applyCursorPage(projectsCursor.value, {
      itemCount: items.length,
      nextPageToken: response.nextPageToken,
      totalSize: response.totalSize,
    });
    projectsCursor.value = applied.state;
    if (applied.fallbackToPreviousPage) {
      await fetchProjects();
      return;
    }
    projects.value = items;
    projectsLoaded.value = true;
  } catch (error) {
    const resolved = resolveAdminApiError(error);
    if (resolved.silent) {
      return;
    }
    if (!resolved.preserveSession) {
      handleUnauthenticatedRedirect(resolved.message);
      return;
    }
    projectsError.value = resolved.message;
  } finally {
    if (projectsAbortController === controller) {
      projectsLoading.value = false;
    }
  }
}

async function fetchOrgMembers() {
  if (!detailOrg.value) {
    return;
  }
  orgMembersAbortController?.abort();
  const controller = new AbortController();
  orgMembersAbortController = controller;
  orgMembersLoading.value = true;
  orgMembersError.value = '';
  try {
    const parent = resolveOrganizationResourceName(detailOrg.value);
    const token = currentCursorToken(orgMembersCursor.value) ?? '';
    const response = await createAdminApi(
      controller.signal,
    ).tenants.ListOrganizationMembers(
      buildOrganizationMembersListRequest(
        parent,
        orgMemberRoleFilter.value,
        orgMembersCursor.value.pageSize,
        token,
      ),
    );
    if (orgMembersAbortController !== controller) {
      return;
    }
    const items = response.organizationMembers ?? [];
    const applied = applyCursorPage(orgMembersCursor.value, {
      itemCount: items.length,
      nextPageToken: response.nextPageToken,
      totalSize: response.totalSize,
    });
    orgMembersCursor.value = applied.state;
    if (applied.fallbackToPreviousPage) {
      await fetchOrgMembers();
      return;
    }
    orgMembers.value = items;
    orgMembersLoaded.value = true;
    void enrichUsers(items.map((item) => item.userId));
  } catch (error) {
    const resolved = resolveAdminApiError(error);
    if (resolved.silent) {
      return;
    }
    if (!resolved.preserveSession) {
      handleUnauthenticatedRedirect(resolved.message);
      return;
    }
    orgMembersError.value = resolved.message;
  } finally {
    if (orgMembersAbortController === controller) {
      orgMembersLoading.value = false;
    }
  }
}

async function fetchProjectMembers() {
  if (!selectedProject.value) {
    return;
  }
  projectMembersAbortController?.abort();
  const controller = new AbortController();
  projectMembersAbortController = controller;
  projectMembersLoading.value = true;
  projectMembersError.value = '';
  try {
    const parent = resolveProjectResourceName(selectedProject.value);
    const token = currentCursorToken(projectMembersCursor.value) ?? '';
    const response = await createAdminApi(
      controller.signal,
    ).tenants.ListProjectMembers(
      buildProjectMembersListRequest(
        parent,
        projectMemberRoleFilter.value,
        projectMembersCursor.value.pageSize,
        token,
      ),
    );
    if (projectMembersAbortController !== controller) {
      return;
    }
    const items = response.projectMembers ?? [];
    const applied = applyCursorPage(projectMembersCursor.value, {
      itemCount: items.length,
      nextPageToken: response.nextPageToken,
      totalSize: response.totalSize,
    });
    projectMembersCursor.value = applied.state;
    if (applied.fallbackToPreviousPage) {
      await fetchProjectMembers();
      return;
    }
    projectMembers.value = items;
    void enrichUsers(
      items
        .filter((item) => item.actorType === 'MEMBER_ACTOR_TYPE_HUMAN')
        .map((item) => item.actorId),
    );
  } catch (error) {
    const resolved = resolveAdminApiError(error);
    if (resolved.silent) {
      return;
    }
    if (!resolved.preserveSession) {
      handleUnauthenticatedRedirect(resolved.message);
      return;
    }
    projectMembersError.value = resolved.message;
  } finally {
    if (projectMembersAbortController === controller) {
      projectMembersLoading.value = false;
    }
  }
}

function resetSubState() {
  activeTab.value = 'overview';
  projectsLoaded.value = false;
  projectsError.value = '';
  projects.value = [];
  showDeletedProjects.value = false;
  projectsCursor.value = createCursorPagination(10);

  selectedProject.value = null;
  projectMembersError.value = '';
  projectMembers.value = [];
  projectMemberRoleFilter.value = '';
  projectMembersCursor.value = createCursorPagination(10);

  orgMembersLoaded.value = false;
  orgMembersError.value = '';
  orgMembers.value = [];
  orgMemberRoleFilter.value = '';
  orgMembersCursor.value = createCursorPagination(10);
}

watch(activeTab, (tab) => {
  if (!detailOrg.value) {
    return;
  }
  if (tab === 'projects' && !projectsLoaded.value && !projectsLoading.value) {
    void fetchProjects();
  }
  if (
    tab === 'members' &&
    !orgMembersLoaded.value &&
    !orgMembersLoading.value
  ) {
    void fetchOrgMembers();
  }
});

function handleToggleShowDeletedProjects() {
  projectsCursor.value = createCursorPagination(projectsCursor.value.pageSize);
  selectedProject.value = null;
  projectMembers.value = [];
  void fetchProjects();
}

function handleOrgMemberRoleChange() {
  orgMembersCursor.value = createCursorPagination(
    orgMembersCursor.value.pageSize,
  );
  void fetchOrgMembers();
}

function handleProjectMemberRoleChange() {
  projectMembersCursor.value = createCursorPagination(
    projectMembersCursor.value.pageSize,
  );
  void fetchProjectMembers();
}

function handleInspectProjectMembers(project: Project) {
  selectedProject.value = project;
  projectMemberRoleFilter.value = '';
  projectMembersCursor.value = createCursorPagination(10);
  void fetchProjectMembers();
}

function closeProjectMembers() {
  projectMembersAbortController?.abort();
  selectedProject.value = null;
  projectMembers.value = [];
  projectMembersError.value = '';
}

function stepPage(
  scope: 'orgMembers' | 'projectMembers' | 'projects',
  direction: 'first' | 'next' | 'prev',
) {
  let cursorRef = projectsCursor;
  let reload = fetchProjects;
  if (scope === 'orgMembers') {
    cursorRef = orgMembersCursor;
    reload = fetchOrgMembers;
  } else if (scope === 'projectMembers') {
    cursorRef = projectMembersCursor;
    reload = fetchProjectMembers;
  }

  if (direction === 'first') {
    cursorRef.value = createCursorPagination(cursorRef.value.pageSize);
  } else if (direction === 'prev') {
    const prev = prevCursorPage(cursorRef.value);
    if (!prev) {
      return;
    }
    cursorRef.value = prev;
  } else {
    const next = nextCursorPage(cursorRef.value);
    if (!next) {
      return;
    }
    cursorRef.value = next;
  }
  void reload();
}

async function jumpToUserDetail(userId: string | undefined) {
  const cleanId = userId?.trim();
  if (!cleanId || !canManageUsers.value) {
    return;
  }
  drawerApi.close();
  await router.push({
    path: '/users',
    query: { userId: cleanId },
  });
}

async function jumpToResourceAudit(resourceName: string) {
  if (!resourceName || !canReadAudit.value) {
    return;
  }
  drawerApi.close();
  await router.push({
    path: '/audit',
    query: { resourceName },
  });
}

watch(
  () => props.syncedOrganization,
  (updated) => {
    if (
      updated &&
      detailOrg.value &&
      resolveOrganizationResourceName(detailOrg.value) ===
        resolveOrganizationResourceName(updated)
    ) {
      detailOrg.value = updated;
    }
  },
);

watch(
  () => props.refreshTarget,
  (target) => {
    if (
      target &&
      detailOrg.value &&
      resolveOrganizationResourceName(detailOrg.value) === target.resourceName
    ) {
      void fetchOrganizationDetail(target.resourceName);
    }
  },
);

const [Drawer, drawerApi] = useVbenDrawer<TenantDetailDrawerPayload>({
  onCancel() {
    drawerApi.close();
  },
  async onOpenChange(isOpen) {
    if (!isOpen) {
      cancelAllRequests();
      detailOrg.value = null;
      loadError.value = '';
      resetSubState();
      return;
    }
    const payload = drawerApi.getData();
    if (!payload?.resourceName) {
      return;
    }
    resetSubState();
    await fetchOrganizationDetail(payload.resourceName);
    drawerApi.setState({
      showConfirmButton: false,
      title: isDeleted.value ? '已删除组织详情（只读）' : '租户组织详情与巡检',
    });
  },
  showConfirmButton: false,
});
</script>

<template>
  <Drawer class="w-full max-w-[760px]">
    <Skeleton v-if="loading" active :paragraph="{ rows: 8 }" />

    <Alert v-else-if="loadError" :message="loadError" show-icon type="error" />

    <div v-else-if="detailOrg" class="space-y-4">
      <Alert
        v-if="isDeleted"
        description="该组织处于软删除状态，仅支持只读巡检其历史快照、下属项目与成员记录。"
        message="已软删除组织快照"
        show-icon
        type="warning"
      />
      <Alert
        v-else-if="isFrozen"
        :description="
          detailOrg.freezeReason?.trim()
            ? `冻结原因：${detailOrg.freezeReason}`
            : '管理员冻结时未填写对外展示原因。冻结期间组织及名下项目仅可只读访问，无法执行写操作。'
        "
        message="组织当前已冻结"
        show-icon
        type="error"
      />

      <div class="flex flex-wrap items-start justify-between gap-3">
        <div class="space-y-1">
          <div class="flex flex-wrap items-center gap-2">
            <span class="text-foreground text-base font-semibold">
              {{ detailOrg.displayName || '—' }}
            </span>
            <Tag class="!m-0" :color="kindBadge.color">
              {{ kindBadge.text }}
            </Tag>
            <Tag class="!m-0" :color="stateBadge.color">
              {{ stateBadge.text }}
            </Tag>
          </div>
          <div class="text-muted-foreground font-mono text-xs">
            {{ detailOrg.slug || '—' }} · {{ detailOrg.organizationId || '—' }}
          </div>
        </div>

        <Space size="small" wrap>
          <Button
            v-if="canManageTenants && isActive"
            danger
            size="small"
            @click="emit('requestFreeze', detailOrg)"
          >
            冻结组织
          </Button>
          <Button
            v-if="canManageTenants && isFrozen"
            size="small"
            type="primary"
            @click="emit('requestUnfreeze', detailOrg)"
          >
            解冻组织
          </Button>
          <Button
            v-if="canReadAudit"
            size="small"
            @click="
              jumpToResourceAudit(resolveOrganizationResourceName(detailOrg))
            "
          >
            查看组织变更审计
          </Button>
        </Space>
      </div>

      <Tabs v-model:active-key="activeTab">
        <TabPane key="overview" tab="基本信息">
          <Descriptions bordered :column="1" size="small">
            <Descriptions.Item label="组织 ID">
              <Space size="small">
                <span class="font-mono text-xs">{{
                  detailOrg.organizationId || '—'
                }}</span>
                <Button
                  v-if="detailOrg.organizationId"
                  size="small"
                  type="link"
                  @click="copyText(detailOrg.organizationId, '组织 ID')"
                >
                  复制
                </Button>
              </Space>
            </Descriptions.Item>
            <Descriptions.Item label="规范资源名">
              <span class="font-mono text-xs">{{ detailOrg.name || '—' }}</span>
            </Descriptions.Item>
            <Descriptions.Item label="显示名称">
              {{ detailOrg.displayName || '—' }}
            </Descriptions.Item>
            <Descriptions.Item label="标识（Slug）">
              <span class="font-mono text-xs">{{ detailOrg.slug || '—' }}</span>
            </Descriptions.Item>
            <Descriptions.Item label="组织简介">
              <span class="whitespace-pre-wrap">{{
                detailOrg.description?.trim() || '—'
              }}</span>
            </Descriptions.Item>
            <Descriptions.Item label="组织类型">
              <Tag class="!m-0" :color="kindBadge.color">
                {{ kindBadge.text }}
              </Tag>
            </Descriptions.Item>
            <Descriptions.Item label="生命周期状态">
              <Tag class="!m-0" :color="stateBadge.color">
                {{ stateBadge.text }}
              </Tag>
            </Descriptions.Item>
            <Descriptions.Item v-if="isFrozen" label="冻结原因">
              <span
                v-if="detailOrg.freezeReason?.trim()"
                class="whitespace-pre-wrap text-xs"
              >
                {{ detailOrg.freezeReason }}
              </span>
              <span v-else class="text-muted-foreground text-xs">
                未填写对外展示原因
              </span>
            </Descriptions.Item>
            <Descriptions.Item label="个人空间归属者">
              <template v-if="detailOrg.ownerUserId">
                <div class="flex flex-wrap items-center gap-2">
                  <div>
                    <div class="flex items-center gap-1.5">
                      <Button
                        v-if="canManageUsers"
                        class="!h-auto !p-0"
                        size="small"
                        type="link"
                        @click="jumpToUserDetail(detailOrg.ownerUserId)"
                      >
                        {{ ownerSummary.primary }}
                      </Button>
                      <span v-else class="font-mono text-xs">
                        {{ ownerSummary.primary }}
                      </span>
                      <Tag
                        v-if="ownerSummary.isDeleted"
                        class="!m-0"
                        color="volcano"
                      >
                        账号已删
                      </Tag>
                    </div>
                    <div
                      v-if="ownerSummary.secondary"
                      class="text-muted-foreground font-mono text-xs"
                    >
                      {{ ownerSummary.secondary }}
                    </div>
                  </div>
                  <Button
                    size="small"
                    type="link"
                    @click="copyText(detailOrg.ownerUserId, '归属者用户 ID')"
                  >
                    复制 ID
                  </Button>
                </div>
              </template>
              <span v-else class="text-muted-foreground text-xs">
                团队组织无单一归属者（请在「组织成员」Tab 查看 Owner）
              </span>
            </Descriptions.Item>
            <Descriptions.Item label="ETag">
              <span class="font-mono text-xs">{{ detailOrg.etag || '—' }}</span>
            </Descriptions.Item>
            <Descriptions.Item label="创建时间">
              {{
                detailOrg.createTime
                  ? formatDateTime(detailOrg.createTime)
                  : '—'
              }}
            </Descriptions.Item>
            <Descriptions.Item label="最后更新时间">
              {{
                detailOrg.updateTime
                  ? formatDateTime(detailOrg.updateTime)
                  : '—'
              }}
            </Descriptions.Item>
            <Descriptions.Item v-if="detailOrg.deleteTime" label="软删除时间">
              {{ formatDateTime(detailOrg.deleteTime) }}
            </Descriptions.Item>
          </Descriptions>
        </TabPane>

        <TabPane key="projects" tab="下属项目">
          <div class="space-y-3">
            <Alert
              v-if="isDeleted"
              description="由于当前组织已软删除，系统自动包含已软删除项目以完整展示历史下属项目。"
              message="已自动开启历史项目视图"
              show-icon
              type="info"
            />

            <div class="flex flex-wrap items-center justify-between gap-2">
              <Space size="small">
                <template v-if="!isDeleted">
                  <Switch
                    v-model:checked="showDeletedProjects"
                    size="small"
                    @change="handleToggleShowDeletedProjects"
                  />
                  <span class="text-muted-foreground text-xs">
                    包含已软删除项目
                  </span>
                </template>
                <span class="text-muted-foreground text-xs">
                  共 {{ projectsCursor.totalSize }} 个项目
                </span>
              </Space>
              <Button
                :loading="projectsLoading"
                size="small"
                @click="fetchProjects"
              >
                刷新
              </Button>
            </div>

            <Alert
              v-if="projectsError"
              :message="projectsError"
              show-icon
              type="error"
            />

            <Table
              :columns="PROJECT_TABLE_COLUMNS"
              :data-source="projects"
              :loading="projectsLoading"
              :pagination="false"
              row-key="projectId"
              size="small"
            >
              <template #emptyText>
                <Empty description="暂无下属项目" />
              </template>
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'project'">
                  <div class="flex flex-col gap-0.5">
                    <span class="text-foreground font-medium">
                      {{ record.displayName || '—' }}
                    </span>
                    <span class="text-muted-foreground font-mono text-xs">
                      {{ record.slug || '—' }} · {{ record.projectId || '—' }}
                    </span>
                  </div>
                </template>
                <template v-else-if="column.key === 'state'">
                  <Tag class="!m-0" :color="getProjectStateBadge(record).color">
                    {{ getProjectStateBadge(record).text }}
                  </Tag>
                </template>
                <template v-else-if="column.key === 'createTime'">
                  <span class="text-xs">
                    {{
                      record.createTime
                        ? formatDateTime(record.createTime)
                        : '—'
                    }}
                  </span>
                </template>
                <template v-else-if="column.key === 'actions'">
                  <Space size="small">
                    <Button
                      size="small"
                      type="link"
                      @click="handleInspectProjectMembers(record)"
                    >
                      查看成员
                    </Button>
                    <Button
                      v-if="canReadAudit"
                      size="small"
                      type="link"
                      @click="
                        jumpToResourceAudit(resolveProjectResourceName(record))
                      "
                    >
                      审计
                    </Button>
                  </Space>
                </template>
              </template>
            </Table>

            <div class="flex items-center justify-between text-xs">
              <span class="text-muted-foreground">
                第 {{ projectsCursor.currentPageIndex + 1 }} 页（本页
                {{ projects.length }} 条）
              </span>
              <Space size="small">
                <Button
                  :disabled="
                    projectsLoading || projectsCursor.currentPageIndex === 0
                  "
                  size="small"
                  @click="stepPage('projects', 'first')"
                >
                  首页
                </Button>
                <Button
                  :disabled="
                    projectsLoading || projectsCursor.currentPageIndex === 0
                  "
                  size="small"
                  @click="stepPage('projects', 'prev')"
                >
                  上一页
                </Button>
                <Button
                  :disabled="projectsLoading || !projectsCursor.nextPageToken"
                  size="small"
                  @click="stepPage('projects', 'next')"
                >
                  下一页
                </Button>
              </Space>
            </div>

            <Card
              v-if="selectedProject"
              size="small"
              :title="`项目直属成员：${selectedProject.displayName || selectedProject.projectId}`"
            >
              <template #extra>
                <Button size="small" type="link" @click="closeProjectMembers">
                  收起
                </Button>
              </template>

              <div class="space-y-3">
                <div class="flex flex-wrap items-center justify-between gap-2">
                  <Space size="small">
                    <Select
                      v-model:value="projectMemberRoleFilter"
                      class="w-[180px]"
                      :options="PROJECT_ROLE_OPTIONS"
                      size="small"
                      @change="handleProjectMemberRoleChange"
                    />
                    <span class="text-muted-foreground text-xs">
                      共 {{ projectMembersCursor.totalSize }} 名直属成员
                    </span>
                  </Space>
                  <Button
                    :loading="projectMembersLoading"
                    size="small"
                    @click="fetchProjectMembers"
                  >
                    刷新
                  </Button>
                </div>

                <Alert
                  v-if="projectMembersError"
                  :message="projectMembersError"
                  show-icon
                  type="error"
                />

                <Table
                  :columns="PROJECT_MEMBER_TABLE_COLUMNS"
                  :data-source="projectMembers"
                  :loading="projectMembersLoading"
                  :pagination="false"
                  row-key="name"
                  size="small"
                >
                  <template #emptyText>
                    <Empty
                      description="暂无项目直属成员（组织管理员默认继承项目权限）"
                    />
                  </template>
                  <template #bodyCell="{ column, record }">
                    <template v-if="column.key === 'actor'">
                      <div
                        v-if="
                          record.actorType ===
                          'MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT'
                        "
                        class="flex items-center justify-between gap-2"
                      >
                        <div class="flex min-w-0 items-center gap-1.5">
                          <Tag
                            class="!m-0"
                            :color="
                              getProjectMemberActorBadge(record.actorType).color
                            "
                          >
                            {{
                              getProjectMemberActorBadge(record.actorType).text
                            }}
                          </Tag>
                          <span class="truncate font-mono text-xs">
                            {{ record.actorId || '—' }}
                          </span>
                        </div>
                        <Tooltip title="复制机器账号 ID">
                          <Button
                            size="small"
                            type="link"
                            @click="copyText(record.actorId, '机器账号 ID')"
                          >
                            复制
                          </Button>
                        </Tooltip>
                      </div>
                      <div
                        v-else
                        class="flex items-center justify-between gap-2"
                      >
                        <div class="min-w-0">
                          <div class="flex items-center gap-1.5">
                            <Button
                              v-if="canManageUsers"
                              class="!h-auto !p-0"
                              size="small"
                              type="link"
                              @click="jumpToUserDetail(record.actorId)"
                            >
                              {{
                                formatUserSummary(record.actorId, userCache)
                                  .primary
                              }}
                            </Button>
                            <span v-else class="font-mono text-xs">
                              {{
                                formatUserSummary(record.actorId, userCache)
                                  .primary
                              }}
                            </span>
                            <Tag
                              v-if="
                                formatUserSummary(record.actorId, userCache)
                                  .isDeleted
                              "
                              class="!m-0"
                              color="volcano"
                            >
                              账号已删
                            </Tag>
                          </div>
                          <div
                            v-if="
                              formatUserSummary(record.actorId, userCache)
                                .secondary
                            "
                            class="text-muted-foreground font-mono text-xs"
                          >
                            {{
                              formatUserSummary(record.actorId, userCache)
                                .secondary
                            }}
                          </div>
                        </div>
                        <Tooltip title="复制用户 ID">
                          <Button
                            size="small"
                            type="link"
                            @click="copyText(record.actorId, '用户 ID')"
                          >
                            复制
                          </Button>
                        </Tooltip>
                      </div>
                    </template>
                    <template v-else-if="column.key === 'roles'">
                      <div
                        v-if="record.roles?.length"
                        class="flex flex-wrap gap-1"
                      >
                        <Tag
                          v-for="roleItem in record.roles"
                          :key="roleItem"
                          class="!m-0"
                          :color="getProjectRoleBadge(roleItem).color"
                        >
                          {{ getProjectRoleBadge(roleItem).text }}
                        </Tag>
                      </div>
                      <span v-else class="text-muted-foreground text-xs">
                        —
                      </span>
                    </template>
                    <template v-else-if="column.key === 'createTime'">
                      <span class="text-xs">
                        {{
                          record.createTime
                            ? formatDateTime(record.createTime)
                            : '—'
                        }}
                      </span>
                    </template>
                  </template>
                </Table>

                <div class="flex items-center justify-between text-xs">
                  <span class="text-muted-foreground">
                    第 {{ projectMembersCursor.currentPageIndex + 1 }} 页（本页
                    {{ projectMembers.length }} 条）
                  </span>
                  <Space size="small">
                    <Button
                      :disabled="
                        projectMembersLoading ||
                        projectMembersCursor.currentPageIndex === 0
                      "
                      size="small"
                      @click="stepPage('projectMembers', 'first')"
                    >
                      首页
                    </Button>
                    <Button
                      :disabled="
                        projectMembersLoading ||
                        projectMembersCursor.currentPageIndex === 0
                      "
                      size="small"
                      @click="stepPage('projectMembers', 'prev')"
                    >
                      上一页
                    </Button>
                    <Button
                      :disabled="
                        projectMembersLoading ||
                        !projectMembersCursor.nextPageToken
                      "
                      size="small"
                      @click="stepPage('projectMembers', 'next')"
                    >
                      下一页
                    </Button>
                  </Space>
                </div>
              </div>
            </Card>
          </div>
        </TabPane>

        <TabPane key="members" tab="组织成员">
          <div class="space-y-3">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <Space size="small">
                <Select
                  v-model:value="orgMemberRoleFilter"
                  class="w-[180px]"
                  :options="ORG_ROLE_OPTIONS"
                  size="small"
                  @change="handleOrgMemberRoleChange"
                />
                <span class="text-muted-foreground text-xs">
                  共 {{ orgMembersCursor.totalSize }} 名成员
                </span>
              </Space>
              <Button
                :loading="orgMembersLoading"
                size="small"
                @click="fetchOrgMembers"
              >
                刷新
              </Button>
            </div>

            <Alert
              v-if="orgMembersError"
              :message="orgMembersError"
              show-icon
              type="error"
            />

            <Table
              :columns="MEMBER_TABLE_COLUMNS"
              :data-source="orgMembers"
              :loading="orgMembersLoading"
              :pagination="false"
              row-key="name"
              size="small"
            >
              <template #emptyText>
                <Empty description="暂无组织成员记录" />
              </template>
              <template #bodyCell="{ column, record }">
                <template v-if="column.key === 'user'">
                  <div class="flex items-center justify-between gap-2">
                    <div class="min-w-0">
                      <div class="flex items-center gap-1.5">
                        <Button
                          v-if="canManageUsers"
                          class="!h-auto !p-0"
                          size="small"
                          type="link"
                          @click="jumpToUserDetail(record.userId)"
                        >
                          {{
                            formatUserSummary(record.userId, userCache).primary
                          }}
                        </Button>
                        <span v-else class="font-mono text-xs">
                          {{
                            formatUserSummary(record.userId, userCache).primary
                          }}
                        </span>
                        <Tag
                          v-if="
                            formatUserSummary(record.userId, userCache)
                              .isDeleted
                          "
                          class="!m-0"
                          color="volcano"
                        >
                          账号已删
                        </Tag>
                      </div>
                      <div
                        v-if="
                          formatUserSummary(record.userId, userCache).secondary
                        "
                        class="text-muted-foreground font-mono text-xs"
                      >
                        {{
                          formatUserSummary(record.userId, userCache).secondary
                        }}
                      </div>
                    </div>
                    <Tooltip title="复制用户 ID">
                      <Button
                        size="small"
                        type="link"
                        @click="copyText(record.userId, '用户 ID')"
                      >
                        复制
                      </Button>
                    </Tooltip>
                  </div>
                </template>
                <template v-else-if="column.key === 'role'">
                  <Tag
                    class="!m-0"
                    :color="getOrganizationRoleBadge(record.role).color"
                  >
                    {{ getOrganizationRoleBadge(record.role).text }}
                  </Tag>
                </template>
                <template v-else-if="column.key === 'createTime'">
                  <span class="text-xs">
                    {{
                      record.createTime
                        ? formatDateTime(record.createTime)
                        : '—'
                    }}
                  </span>
                </template>
              </template>
            </Table>

            <div class="flex items-center justify-between text-xs">
              <span class="text-muted-foreground">
                第 {{ orgMembersCursor.currentPageIndex + 1 }} 页（本页
                {{ orgMembers.length }} 条）
              </span>
              <Space size="small">
                <Button
                  :disabled="
                    orgMembersLoading || orgMembersCursor.currentPageIndex === 0
                  "
                  size="small"
                  @click="stepPage('orgMembers', 'first')"
                >
                  首页
                </Button>
                <Button
                  :disabled="
                    orgMembersLoading || orgMembersCursor.currentPageIndex === 0
                  "
                  size="small"
                  @click="stepPage('orgMembers', 'prev')"
                >
                  上一页
                </Button>
                <Button
                  :disabled="
                    orgMembersLoading || !orgMembersCursor.nextPageToken
                  "
                  size="small"
                  @click="stepPage('orgMembers', 'next')"
                >
                  下一页
                </Button>
              </Space>
            </div>
          </div>
        </TabPane>
      </Tabs>
    </div>
  </Drawer>
</template>
