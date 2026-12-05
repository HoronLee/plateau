import type {
  ListOrganizationMembersRequest,
  ListOrganizationsRequest,
  ListProjectMembersRequest,
  ListProjectsRequest,
} from '@plateau/api/plateau/admin/v1';
import type {
  MemberActorType,
  Organization,
  OrganizationKind,
  OrganizationRole,
  OrganizationState,
  ProjectRole,
  ProjectState,
} from '@plateau/api/plateau/resourcemanager/v1';
import type { FilterExpression } from '@servora/plateau-utils/crud';

import type { VbenFormSchema } from '#/adapter/form';
import type { VxeTableGridOptions } from '#/adapter/vxe-table';

import {
  OrganizationMemberFields,
  ProjectMemberFields,
} from '@plateau/api/plateau/resourcemanager/v1/membership.crud';
import {
  OrganizationFields,
  OrganizationName,
} from '@plateau/api/plateau/resourcemanager/v1/organization.crud';
import {
  ProjectFields,
  ProjectName,
} from '@plateau/api/plateau/resourcemanager/v1/project.crud';
import {
  applyCursorPage,
  buildFilter,
  buildOrderBy,
  createCursorPagination,
  currentCursorToken,
  enumFilterValue,
  filterContains,
  nextCursorPage,
  prevCursorPage,
} from '@servora/plateau-utils/crud';

export type { CursorPaginationState } from '@servora/plateau-utils/crud';
export {
  applyCursorPage,
  createCursorPagination,
  currentCursorToken,
  nextCursorPage,
  prevCursorPage,
};

export const MAX_FREEZE_REASON_LENGTH = 500;

export type TenantsViewMode = 'active' | 'deleted';

export type ActiveOrgSortOption =
  | 'create_time_asc'
  | 'create_time_desc'
  | 'update_time_asc'
  | 'update_time_desc';

export type DeletedOrgSortOption =
  | 'create_time_desc'
  | 'delete_time_asc'
  | 'delete_time_desc';

export interface OrganizationsSearchFormValues {
  displayName?: string;
  kind?: '' | OrganizationKind;
  orderBy?: ActiveOrgSortOption | DeletedOrgSortOption;
  organizationId?: string;
  slug?: string;
  state?: '' | OrganizationState;
}

const VALID_FILTER_KINDS: Partial<Record<OrganizationKind, true>> = {
  ORGANIZATION_KIND_PERSONAL: true,
  ORGANIZATION_KIND_TEAM: true,
};

// resourcemanager 存储层 state 仅存 ACTIVE / FROZEN，DELETED 由 delete_time != null 派生。
const VALID_FILTER_STATES: Partial<Record<OrganizationState, true>> = {
  ORGANIZATION_STATE_ACTIVE: true,
  ORGANIZATION_STATE_FROZEN: true,
};

const VALID_ORG_ROLES: Partial<Record<OrganizationRole, true>> = {
  ORGANIZATION_ROLE_ADMIN: true,
  ORGANIZATION_ROLE_MEMBER: true,
  ORGANIZATION_ROLE_OWNER: true,
};

const VALID_PROJECT_ROLES: Partial<Record<ProjectRole, true>> = {
  PROJECT_ROLE_ADMIN: true,
  PROJECT_ROLE_EDITOR: true,
  PROJECT_ROLE_VIEWER: true,
};

export function resolveOrganizationResourceName(
  org: Pick<Organization, 'name' | 'organizationId'>,
): string {
  if (org.name?.trim()) {
    return org.name.trim();
  }
  return OrganizationName.format({ organization: org.organizationId ?? '' });
}

export function resolveProjectResourceName(project: {
  name?: string;
  projectId?: string;
}): string {
  if (project.name?.trim()) {
    return project.name.trim();
  }
  return ProjectName.format({ project: project.projectId ?? '' });
}

export function buildOrganizationsListRequest(
  viewMode: TenantsViewMode,
  formValues: OrganizationsSearchFormValues,
  pageSize: number,
  pageToken: string,
): ListOrganizationsRequest {
  type OrgFieldName =
    (typeof OrganizationFields)[keyof typeof OrganizationFields];
  const clauses: Array<FilterExpression<OrgFieldName>> = [];

  if (viewMode === 'deleted') {
    clauses.push({
      field: OrganizationFields.deleteTime,
      operator: '!=',
      value: null,
    });
  }

  const trimmedDisplayName = formValues.displayName?.trim();
  if (trimmedDisplayName) {
    clauses.push({
      field: OrganizationFields.displayName,
      operator: '=',
      value: filterContains(trimmedDisplayName),
    });
  }

  const trimmedSlug = formValues.slug?.trim();
  if (trimmedSlug) {
    clauses.push({
      field: OrganizationFields.slug,
      operator: '=',
      value: filterContains(trimmedSlug),
    });
  }

  if (formValues.kind && VALID_FILTER_KINDS[formValues.kind]) {
    clauses.push({
      field: OrganizationFields.kind,
      operator: '=',
      value: enumFilterValue<OrganizationKind>(formValues.kind),
    });
  }

  if (
    viewMode === 'active' &&
    formValues.state &&
    VALID_FILTER_STATES[formValues.state]
  ) {
    clauses.push({
      field: OrganizationFields.state,
      operator: '=',
      value: enumFilterValue<OrganizationState>(formValues.state),
    });
  }

  const trimmedOrgId = formValues.organizationId?.trim();
  if (trimmedOrgId) {
    clauses.push({
      field: OrganizationFields.organizationId,
      operator: '=',
      value: trimmedOrgId,
    });
  }

  let filter: string | undefined;
  if (clauses.length === 1) {
    filter = buildFilter(OrganizationFields, clauses[0]);
  } else if (clauses.length > 1) {
    filter = buildFilter(OrganizationFields, { and: clauses });
  }

  const sortOption =
    formValues.orderBy ||
    (viewMode === 'deleted' ? 'delete_time_desc' : 'create_time_desc');

  let orderBy: string | undefined;
  switch (sortOption) {
    case 'create_time_asc': {
      orderBy = buildOrderBy(OrganizationFields, [
        { direction: 'asc', field: OrganizationFields.createTime },
      ]);
      break;
    }
    case 'delete_time_asc': {
      orderBy = buildOrderBy(OrganizationFields, [
        { direction: 'asc', field: OrganizationFields.deleteTime },
      ]);
      break;
    }
    case 'delete_time_desc': {
      orderBy = buildOrderBy(OrganizationFields, [
        { direction: 'desc', field: OrganizationFields.deleteTime },
      ]);
      break;
    }
    case 'update_time_asc': {
      orderBy = buildOrderBy(OrganizationFields, [
        { direction: 'asc', field: OrganizationFields.updateTime },
      ]);
      break;
    }
    case 'update_time_desc': {
      orderBy = buildOrderBy(OrganizationFields, [
        { direction: 'desc', field: OrganizationFields.updateTime },
      ]);
      break;
    }
    default: {
      orderBy = buildOrderBy(OrganizationFields, [
        { direction: 'desc', field: OrganizationFields.createTime },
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
    showDeleted: viewMode === 'deleted',
  };
}

export function buildProjectsListRequest(
  parent: string,
  showDeleted: boolean,
  pageSize: number,
  pageToken: string,
): ListProjectsRequest {
  return {
    includeTotal: true,
    orderBy: buildOrderBy(ProjectFields, [
      { direction: 'desc', field: ProjectFields.createTime },
    ]),
    pageSize,
    pageToken: pageToken || undefined,
    parent,
    showDeleted,
  };
}

export function buildOrganizationMembersListRequest(
  parent: string,
  role: '' | OrganizationRole,
  pageSize: number,
  pageToken: string,
): ListOrganizationMembersRequest {
  const filter =
    role && VALID_ORG_ROLES[role]
      ? buildFilter(OrganizationMemberFields, {
          field: OrganizationMemberFields.role,
          operator: '=',
          value: enumFilterValue<OrganizationRole>(role),
        })
      : undefined;

  return {
    filter,
    includeTotal: true,
    orderBy: buildOrderBy(OrganizationMemberFields, [
      { direction: 'asc', field: OrganizationMemberFields.createTime },
    ]),
    pageSize,
    pageToken: pageToken || undefined,
    parent,
  };
}

export function buildProjectMembersListRequest(
  parent: string,
  role: '' | ProjectRole,
  pageSize: number,
  pageToken: string,
): ListProjectMembersRequest {
  const filter =
    role && VALID_PROJECT_ROLES[role]
      ? buildFilter(ProjectMemberFields, {
          field: ProjectMemberFields.roles,
          operator: ':',
          value: enumFilterValue<ProjectRole>(role),
        })
      : undefined;

  return {
    filter,
    includeTotal: true,
    orderBy: buildOrderBy(ProjectMemberFields, [
      { direction: 'asc', field: ProjectMemberFields.createTime },
    ]),
    pageSize,
    pageToken: pageToken || undefined,
    parent,
  };
}

export function createDefaultOrganizationsSearchFormValues(
  viewMode: TenantsViewMode,
): OrganizationsSearchFormValues {
  if (viewMode === 'deleted') {
    return {
      displayName: '',
      kind: '',
      orderBy: 'delete_time_desc',
      organizationId: '',
      slug: '',
    };
  }
  return {
    displayName: '',
    kind: '',
    orderBy: 'create_time_desc',
    organizationId: '',
    slug: '',
    state: '',
  };
}

export function validateFreezeReason(raw: string): null | string {
  const trimmed = raw.trim();
  if ([...trimmed].length > MAX_FREEZE_REASON_LENGTH) {
    return `冻结原因长度不能超过 ${MAX_FREEZE_REASON_LENGTH} 个字符`;
  }
  return null;
}

export function getOrganizationKindBadge(kind?: OrganizationKind): {
  color: string;
  text: string;
} {
  switch (kind) {
    case 'ORGANIZATION_KIND_PERSONAL': {
      return { color: 'cyan', text: '个人空间' };
    }
    case 'ORGANIZATION_KIND_TEAM': {
      return { color: 'blue', text: '团队组织' };
    }
    default: {
      return { color: 'default', text: '未知类型' };
    }
  }
}

export function getOrganizationStateBadge(
  org?: Pick<Organization, 'deleteTime' | 'state'>,
): {
  color: string;
  text: string;
} {
  if (org?.deleteTime || org?.state === 'ORGANIZATION_STATE_DELETED') {
    return { color: 'volcano', text: '已软删除' };
  }
  switch (org?.state) {
    case 'ORGANIZATION_STATE_ACTIVE': {
      return { color: 'success', text: '正常' };
    }
    case 'ORGANIZATION_STATE_FROZEN': {
      return { color: 'warning', text: '已冻结' };
    }
    default: {
      return { color: 'default', text: '未知' };
    }
  }
}

export function getProjectStateBadge(project?: {
  deleteTime?: string;
  state?: ProjectState;
}): {
  color: string;
  text: string;
} {
  if (project?.deleteTime || project?.state === 'PROJECT_STATE_DELETED') {
    return { color: 'volcano', text: '已软删除' };
  }
  if (project?.state === 'PROJECT_STATE_ACTIVE') {
    return { color: 'success', text: '正常' };
  }
  return { color: 'default', text: '未知' };
}

export function getOrganizationRoleBadge(role?: OrganizationRole): {
  color: string;
  text: string;
} {
  switch (role) {
    case 'ORGANIZATION_ROLE_ADMIN': {
      return { color: 'blue', text: '管理员（Admin）' };
    }
    case 'ORGANIZATION_ROLE_MEMBER': {
      return { color: 'default', text: '成员（Member）' };
    }
    case 'ORGANIZATION_ROLE_OWNER': {
      return { color: 'gold', text: '所有者（Owner）' };
    }
    default: {
      return { color: 'default', text: '未知角色' };
    }
  }
}

export function getProjectMemberActorBadge(actorType?: MemberActorType): {
  color: string;
  text: string;
} {
  switch (actorType) {
    case 'MEMBER_ACTOR_TYPE_HUMAN': {
      return { color: 'blue', text: '人类用户' };
    }
    case 'MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT': {
      return { color: 'purple', text: '机器账号' };
    }
    default: {
      return { color: 'default', text: '未知主体' };
    }
  }
}

export function getProjectRoleBadge(role?: ProjectRole): {
  color: string;
  text: string;
} {
  switch (role) {
    case 'PROJECT_ROLE_ADMIN': {
      return { color: 'blue', text: '项目管理员（Admin）' };
    }
    case 'PROJECT_ROLE_EDITOR': {
      return { color: 'geekblue', text: '编辑者（Editor）' };
    }
    case 'PROJECT_ROLE_VIEWER': {
      return { color: 'default', text: '只读成员（Viewer）' };
    }
    default: {
      return { color: 'default', text: '未知角色' };
    }
  }
}

export function getOrganizationsSearchFormSchema(
  viewMode: TenantsViewMode,
): VbenFormSchema[] {
  const fields: VbenFormSchema[] = [
    {
      component: 'Input',
      componentProps: {
        allowClear: true,
        placeholder: '输入组织名称关键字模糊查询',
      },
      fieldName: 'displayName',
      label: '组织名称',
    },
    {
      component: 'Input',
      componentProps: {
        allowClear: true,
        placeholder: '输入 Slug 关键字模糊查询',
      },
      fieldName: 'slug',
      label: '标识（Slug）',
    },
    {
      component: 'Select',
      componentProps: {
        allowClear: true,
        options: [
          { label: '全部类型', value: '' },
          { label: '团队组织（TEAM）', value: 'ORGANIZATION_KIND_TEAM' },
          {
            label: '个人空间（PERSONAL）',
            value: 'ORGANIZATION_KIND_PERSONAL',
          },
        ],
        placeholder: '选择组织类型',
      },
      defaultValue: '',
      fieldName: 'kind',
      label: '类型',
    },
  ];

  if (viewMode === 'active') {
    fields.push({
      component: 'Select',
      componentProps: {
        allowClear: true,
        options: [
          { label: '全部状态', value: '' },
          { label: '正常（ACTIVE）', value: 'ORGANIZATION_STATE_ACTIVE' },
          { label: '已冻结（FROZEN）', value: 'ORGANIZATION_STATE_FROZEN' },
        ],
        placeholder: '选择组织状态',
      },
      defaultValue: '',
      fieldName: 'state',
      label: '状态',
    });
  }

  fields.push(
    {
      component: 'Input',
      componentProps: {
        allowClear: true,
        placeholder: '输入精确的组织 ID',
      },
      fieldName: 'organizationId',
      label: '组织 ID',
    },
    {
      component: 'Select',
      componentProps: {
        options:
          viewMode === 'deleted'
            ? [
                { label: '删除时间：最新优先', value: 'delete_time_desc' },
                { label: '删除时间：最早优先', value: 'delete_time_asc' },
                { label: '创建时间：最新优先', value: 'create_time_desc' },
              ]
            : [
                { label: '创建时间：最新优先', value: 'create_time_desc' },
                { label: '创建时间：最早优先', value: 'create_time_asc' },
                { label: '更新时间：最新优先', value: 'update_time_desc' },
                { label: '更新时间：最早优先', value: 'update_time_asc' },
              ],
      },
      defaultValue:
        viewMode === 'deleted' ? 'delete_time_desc' : 'create_time_desc',
      fieldName: 'orderBy',
      label: '排序方式',
    },
  );

  return fields;
}

export function getOrganizationsGridColumns(
  viewMode: TenantsViewMode,
): VxeTableGridOptions<Organization>['columns'] {
  const columns: VxeTableGridOptions<Organization>['columns'] = [
    {
      align: 'left',
      field: 'displayName',
      minWidth: 230,
      showOverflow: false,
      slots: { default: 'orgIdentity' },
      title: '组织名称 / Slug',
    },
    {
      align: 'left',
      field: 'organizationId',
      minWidth: 185,
      showOverflow: 'tooltip',
      slots: { default: 'organizationId' },
      title: '组织 ID',
    },
    {
      field: 'kind',
      minWidth: 110,
      showOverflow: false,
      slots: { default: 'kind' },
      title: '类型',
    },
    {
      field: 'state',
      minWidth: 140,
      showOverflow: false,
      slots: { default: 'state' },
      title: '状态',
    },
    {
      align: 'left',
      field: 'ownerUserId',
      minWidth: 200,
      showOverflow: false,
      slots: { default: 'owner' },
      title: '个人归属者',
    },
    {
      field: 'createTime',
      formatter: 'formatDateTime',
      minWidth: 165,
      showOverflow: 'tooltip',
      title: '创建时间',
    },
  ];

  if (viewMode === 'deleted') {
    columns.push({
      field: 'deleteTime',
      formatter: 'formatDateTime',
      minWidth: 165,
      showOverflow: 'tooltip',
      title: '软删除时间',
    });
  } else {
    columns.push({
      field: 'updateTime',
      formatter: 'formatDateTime',
      minWidth: 165,
      showOverflow: 'tooltip',
      title: '更新时间',
    });
  }

  columns.push({
    align: 'right',
    field: 'actions',
    fixed: 'right',
    minWidth: viewMode === 'deleted' ? 120 : 190,
    showOverflow: false,
    slots: { default: 'actions' },
    title: '操作',
  });

  return columns;
}
