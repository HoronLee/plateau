import { describe, expect, it } from 'vitest';

import {
  buildOrganizationMembersListRequest,
  buildOrganizationsListRequest,
  buildProjectMembersListRequest,
  buildProjectsListRequest,
  createDefaultOrganizationsSearchFormValues,
  getOrganizationKindBadge,
  getOrganizationRoleBadge,
  getOrganizationStateBadge,
  getProjectMemberActorBadge,
  getProjectRoleBadge,
  getProjectStateBadge,
  MAX_FREEZE_REASON_LENGTH,
  resolveOrganizationResourceName,
  resolveProjectResourceName,
  validateFreezeReason,
} from '../schemas';

describe('tenants schemas', () => {
  it('builds active organizations list request with display_name, slug, kind, state, and id filters', () => {
    const req = buildOrganizationsListRequest(
      'active',
      {
        displayName: 'Acme',
        kind: 'ORGANIZATION_KIND_TEAM',
        orderBy: 'update_time_asc',
        organizationId: 'org-123',
        slug: 'acme',
        state: 'ORGANIZATION_STATE_FROZEN',
      },
      20,
      'tok-2',
    );

    expect(req).toEqual({
      filter:
        '(display_name = "*Acme*" AND slug = "*acme*" AND kind = ORGANIZATION_KIND_TEAM AND state = ORGANIZATION_STATE_FROZEN AND organization_id = "org-123")',
      includeTotal: true,
      orderBy: 'update_time',
      pageSize: 20,
      pageToken: 'tok-2',
      showDeleted: false,
    });
  });

  it('builds deleted organizations request using delete_time != null and omits state filter', () => {
    const req = buildOrganizationsListRequest(
      'deleted',
      {
        displayName: 'Old',
        orderBy: 'delete_time_desc',
        state: 'ORGANIZATION_STATE_DELETED',
      },
      10,
      '',
    );

    expect(req.showDeleted).toBe(true);
    expect(req.filter).toBe('(delete_time != null AND display_name = "*Old*")');
    expect(req.filter).not.toContain('state');
    expect(req.orderBy).toBe('delete_time desc');
    expect(req.pageToken).toBeUndefined();
  });

  it('builds projects and member list requests with deterministic filters and order', () => {
    expect(
      buildProjectsListRequest('organizations/org-1', true, 10, 'p2'),
    ).toEqual({
      includeTotal: true,
      orderBy: 'create_time desc',
      pageSize: 10,
      pageToken: 'p2',
      parent: 'organizations/org-1',
      showDeleted: true,
    });

    expect(
      buildOrganizationMembersListRequest(
        'organizations/org-1',
        'ORGANIZATION_ROLE_OWNER',
        10,
        '',
      ),
    ).toEqual({
      filter: 'role = ORGANIZATION_ROLE_OWNER',
      includeTotal: true,
      orderBy: 'create_time',
      pageSize: 10,
      pageToken: undefined,
      parent: 'organizations/org-1',
    });

    expect(
      buildProjectMembersListRequest(
        'projects/proj-1',
        'PROJECT_ROLE_EDITOR',
        10,
        '',
      ),
    ).toEqual({
      filter: 'roles : PROJECT_ROLE_EDITOR',
      includeTotal: true,
      orderBy: 'create_time',
      pageSize: 10,
      pageToken: undefined,
      parent: 'projects/proj-1',
    });

    expect(
      buildProjectMembersListRequest('projects/proj-1', '', 10, '').filter,
    ).toBeUndefined();
  });

  it('allows empty freeze reasons and enforces 500-character ceiling', () => {
    expect(validateFreezeReason('')).toBeNull();
    expect(validateFreezeReason('   ')).toBeNull();
    expect(
      validateFreezeReason('冻'.repeat(MAX_FREEZE_REASON_LENGTH)),
    ).toBeNull();
    expect(
      validateFreezeReason('冻'.repeat(MAX_FREEZE_REASON_LENGTH + 1)),
    ).toContain('500');
  });

  it('resolves resource names, defaults, and display badges accurately', () => {
    expect(resolveOrganizationResourceName({ organizationId: 'org-1' })).toBe(
      'organizations/org-1',
    );
    expect(
      resolveOrganizationResourceName({
        name: ' organizations/org-2 ',
        organizationId: 'org-ignored',
      }),
    ).toBe('organizations/org-2');
    expect(resolveProjectResourceName({ projectId: 'proj-1' })).toBe(
      'projects/proj-1',
    );

    expect(createDefaultOrganizationsSearchFormValues('active').orderBy).toBe(
      'create_time_desc',
    );
    expect(createDefaultOrganizationsSearchFormValues('deleted').orderBy).toBe(
      'delete_time_desc',
    );

    expect(getOrganizationKindBadge('ORGANIZATION_KIND_PERSONAL').text).toBe(
      '个人空间',
    );
    expect(
      getOrganizationStateBadge({
        deleteTime: '2026-12-01T00:00:00Z',
        state: 'ORGANIZATION_STATE_ACTIVE',
      }).text,
    ).toBe('已软删除');
    expect(
      getOrganizationStateBadge({ state: 'ORGANIZATION_STATE_FROZEN' }).text,
    ).toBe('已冻结');
    expect(getProjectStateBadge({ state: 'PROJECT_STATE_ACTIVE' }).text).toBe(
      '正常',
    );
    expect(getOrganizationRoleBadge('ORGANIZATION_ROLE_OWNER').text).toContain(
      'Owner',
    );
    expect(getProjectRoleBadge('PROJECT_ROLE_ADMIN').text).toContain('Admin');
    expect(getProjectMemberActorBadge('MEMBER_ACTOR_TYPE_HUMAN')).toEqual({
      color: 'blue',
      text: '人类用户',
    });
    expect(
      getProjectMemberActorBadge('MEMBER_ACTOR_TYPE_SERVICE_ACCOUNT'),
    ).toEqual({
      color: 'purple',
      text: '机器账号',
    });
  });
});
