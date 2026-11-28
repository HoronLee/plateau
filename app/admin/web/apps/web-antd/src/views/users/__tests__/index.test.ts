/* eslint-disable vue/one-component-per-file */

import type { ListUsersRequest } from '@plateau/api/plateau/admin/user/v1';

import type { App } from 'vue';

import { createApp, defineComponent, h, nextTick, onMounted } from 'vue';

import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import AdminUsersPage from '../index.vue';

const { listUsersMock, routeQuery, routerReplaceMock, vxeHarness } = vi.hoisted(
  () => {
    const harness: {
      formValues: Record<string, any>;
      latestSubmissionValues: Record<string, any>;
      proxyQuery: ((params: unknown, formValues?: any) => Promise<any>) | null;
    } = {
      formValues: {},
      latestSubmissionValues: {},
      proxyQuery: null,
    };
    return {
      listUsersMock: vi.fn(),
      routeQuery: {} as Record<string, unknown>,
      routerReplaceMock: vi.fn().mockResolvedValue(undefined),
      vxeHarness: harness,
    };
  },
);

vi.mock('vue-router', () => ({
  useRoute: () => ({ query: routeQuery }),
  useRouter: () => ({
    currentRoute: { value: { fullPath: '/users' } },
    push: vi.fn(),
    replace: routerReplaceMock,
  }),
}));

vi.mock('@vben/common-ui', () => ({
  Page: defineComponent({
    name: 'PageStub',
    setup(_props, { slots }) {
      return () => h('div', slots.default?.());
    },
  }),
  useVbenDrawer: () => [
    defineComponent({
      name: 'DrawerStub',
      setup() {
        return () => null;
      },
    }),
    {
      open: vi.fn(),
      setData: vi.fn().mockReturnThis(),
    },
  ],
  useVbenModal: () => [
    defineComponent({
      name: 'ModalStub',
      setup() {
        return () => null;
      },
    }),
    {
      open: vi.fn(),
      setData: vi.fn().mockReturnThis(),
    },
  ],
}));

vi.mock('#/adapter/vxe-table', () => ({
  useVbenVxeGrid: (options: any) => {
    vxeHarness.formValues = {};
    for (const field of options.formOptions?.schema ?? []) {
      if (field.defaultValue !== undefined) {
        vxeHarness.formValues[field.fieldName] = field.defaultValue;
      }
    }
    vxeHarness.latestSubmissionValues = { ...vxeHarness.formValues };
    vxeHarness.proxyQuery = options.gridOptions?.proxyConfig?.ajax?.query;

    const formApi = {
      getLatestSubmissionValues: () => ({
        ...vxeHarness.latestSubmissionValues,
      }),
      getValues: async () => ({ ...vxeHarness.formValues }),
      setLatestSubmissionValues: (values: Record<string, any>) => {
        vxeHarness.latestSubmissionValues = { ...values };
      },
      setValues: async (values: Record<string, any>) => {
        vxeHarness.formValues = { ...vxeHarness.formValues, ...values };
      },
    };

    const gridApi = {
      formApi,
      query: async (customValues: Record<string, any> = {}) => {
        return await vxeHarness.proxyQuery?.(
          {},
          { ...customValues, ...vxeHarness.latestSubmissionValues },
        );
      },
      setGridOptions: vi.fn(),
      setState: vi.fn(),
    };

    const Grid = defineComponent({
      name: 'VxeGridStub',
      setup(_props, { slots }) {
        onMounted(() => {
          void gridApi.query(vxeHarness.formValues);
        });
        return () => h('div', [slots['toolbar-actions']?.()]);
      },
    });

    return [Grid, gridApi] as const;
  },
}));

vi.mock('#/api', () => ({
  createAdminApi: () => ({
    users: {
      ListUsers: listUsersMock,
    },
  }),
  resolveAdminApiError: vi.fn(() => ({
    category: 'unknown',
    message: 'error',
    preserveSession: true,
    shouldRefreshRecord: false,
    silent: false,
  })),
}));

async function flushUi() {
  await Promise.resolve();
  await nextTick();
  await Promise.resolve();
  await nextTick();
}

describe('admin users page view switch form synchronization', () => {
  beforeEach(() => {
    listUsersMock.mockReset().mockResolvedValue({
      nextPageToken: '',
      totalSize: '0',
      users: [],
    });
    routerReplaceMock.mockClear();
    for (const key of Object.keys(routeQuery)) {
      Reflect.deleteProperty(routeQuery, key);
    }
  });

  it('clears stale latestSubmissionValues and switches default sort when toggling recycle bin view', async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const host = document.createElement('div');
    document.body.append(host);
    const app: App = createApp(AdminUsersPage);
    app.use(pinia);
    app.mount(host);

    try {
      await flushUi();

      // 模拟在正常用户视图下刚按邮箱检索过
      vxeHarness.latestSubmissionValues = {
        email: 'alice@example.com',
        orderBy: 'create_time_asc',
        status: 'USER_STATUS_ACTIVE',
        userId: 'u_01',
      };

      const deletedLabel = [
        ...host.querySelectorAll('.ant-segmented-item'),
      ].find((item) => item.textContent?.includes('已删除用户'));
      const deletedInput = deletedLabel?.querySelector(
        'input',
      ) as HTMLInputElement | null;
      if (!deletedInput) {
        throw new Error('Expected segmented input for 已删除用户');
      }
      deletedInput.click();
      await flushUi();

      const deletedReq = listUsersMock.mock.calls.at(
        -1,
      )?.[0] as ListUsersRequest;
      expect(deletedReq.showDeleted).toBe(true);
      expect(deletedReq.orderBy).toBe('delete_time desc');
      expect(deletedReq.filter).toBe('delete_time != null');
      expect(vxeHarness.latestSubmissionValues).toEqual({
        email: '',
        orderBy: 'delete_time_desc',
        userId: '',
      });
    } finally {
      app.unmount();
      host.remove();
    }
  });
});
