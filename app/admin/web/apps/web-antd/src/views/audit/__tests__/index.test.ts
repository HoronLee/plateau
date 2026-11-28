/* eslint-disable vue/one-component-per-file */

import type { ListEventsRequest } from '@plateau/api/plateau/admin/audit/v1';
import type { Event } from '@plateau/api/plateau/audit/event/v1';
import type { Dayjs } from 'dayjs';

import type { App } from 'vue';

import { createApp, defineComponent, h, nextTick, onMounted } from 'vue';

import dayjs from 'dayjs';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import AdminAuditLogsPage from '../index.vue';

const {
  listEventsMock,
  listServicesMock,
  routeQuery,
  routerReplaceMock,
  vxeHarness,
} = vi.hoisted(() => {
  const harness: {
    formOptions: any;
    formValues: Record<string, any>;
    latestSubmissionValues: Record<string, any>;
    proxyQuery: ((params: unknown, formValues?: any) => Promise<any>) | null;
  } = {
    formOptions: null,
    formValues: {},
    latestSubmissionValues: {},
    proxyQuery: null,
  };
  return {
    listEventsMock: vi.fn(),
    listServicesMock: vi.fn(),
    routeQuery: {} as Record<string, unknown>,
    routerReplaceMock: vi.fn().mockResolvedValue(undefined),
    vxeHarness: harness,
  };
});

vi.mock('vue-router', () => ({
  useRoute: () => ({ query: routeQuery }),
  useRouter: () => ({
    currentRoute: { value: { fullPath: '/audit' } },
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
}));

vi.mock('#/adapter/vxe-table', () => ({
  useVbenVxeGrid: (options: any) => {
    vxeHarness.formOptions = options.formOptions;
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
      setFieldValue: async (field: string, value: unknown) => {
        vxeHarness.formValues[field] = value;
      },
      setLatestSubmissionValues: (values: Record<string, any>) => {
        vxeHarness.latestSubmissionValues = { ...values };
      },
      setValues: async (values: Record<string, any>) => {
        vxeHarness.formValues = { ...vxeHarness.formValues, ...values };
      },
      updateSchema: vi.fn(),
    };

    const gridApi = {
      formApi,
      query: async (customValues: Record<string, any> = {}) => {
        return await vxeHarness.proxyQuery?.(
          {},
          { ...customValues, ...vxeHarness.latestSubmissionValues },
        );
      },
      reload: async (customValues: Record<string, any> = {}) => {
        return await vxeHarness.proxyQuery?.(
          {},
          { ...customValues, ...vxeHarness.latestSubmissionValues },
        );
      },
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
    audit: {
      GetEvent: vi.fn(),
      ListEvents: listEventsMock,
      ListServices: listServicesMock,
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

function createEvent(id: string, occurredTime: string): Event {
  return {
    actorId: 'u_admin',
    actorType: 'human',
    category: 'AUDIT_CATEGORY_RESOURCE',
    eventId: id,
    name: `events/${id}`,
    occurredTime,
    operation: '/plateau.admin.user.v1.UserService/DisableUser',
    service: '//admin.service',
    success: true,
  };
}

async function flushUi() {
  await Promise.resolve();
  await nextTick();
  await Promise.resolve();
  await nextTick();
}

function mountAuditPage() {
  const pinia = createPinia();
  setActivePinia(pinia);
  const host = document.createElement('div');
  document.body.append(host);
  const app: App = createApp(AdminAuditLogsPage);
  app.use(pinia);
  app.mount(host);
  return {
    cleanup() {
      app.unmount();
      host.remove();
    },
    host,
  };
}

function findButton(host: HTMLElement, label: string): HTMLButtonElement {
  const match = [...host.querySelectorAll('button')].find((btn) =>
    btn.textContent?.includes(label),
  );
  if (!match) {
    throw new Error(`Expected button containing "${label}"`);
  }
  return match;
}

describe('admin audit logs page refresh and relative time window behavior', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date('2026-11-28T09:00:00.000Z'));
    listEventsMock.mockReset();
    listServicesMock.mockReset().mockResolvedValue({ services: [] });
    routerReplaceMock.mockClear();
    for (const key of Object.keys(routeQuery)) {
      Reflect.deleteProperty(routeQuery, key);
    }
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it('advances default relative window and resets cursor to page 1 on refresh while keeping pagination frozen', async () => {
    const events: Event[] = [createEvent('ev-1', '2026-11-28T08:59:00.000Z')];
    listEventsMock.mockImplementation(async (req: ListEventsRequest) => {
      const endMs = req.endTime ? Date.parse(req.endTime) : Infinity;
      const filtered = events.filter(
        (ev) => Date.parse(ev.occurredTime ?? '') <= endMs,
      );
      return {
        events: filtered,
        nextPageToken: req.pageToken ? '' : 'tok-page-2',
      };
    });

    const { cleanup, host } = mountAuditPage();
    try {
      await flushUi();

      // 首屏请求锁定在 T0
      expect(listEventsMock).toHaveBeenCalledTimes(1);
      const initialReq = listEventsMock.mock.calls[0]?.[0] as ListEventsRequest;
      expect(initialReq.endTime).toBe('2026-11-28T09:00:00.000Z');
      expect(initialReq.pageToken).toBeUndefined();

      // 推进时间并翻至第 2 页：翻页必须保持时间戳冻结不变，确保 pageToken 指纹一致
      vi.setSystemTime(new Date('2026-11-28T09:01:00.000Z'));
      events.unshift(createEvent('ev-new', '2026-11-28T09:00:30.000Z'));

      findButton(host, '下一页').click();
      await flushUi();

      expect(listEventsMock).toHaveBeenCalledTimes(2);
      const page2Req = listEventsMock.mock.calls[1]?.[0] as ListEventsRequest;
      expect(page2Req.startTime).toBe(initialReq.startTime);
      expect(page2Req.endTime).toBe('2026-11-28T09:00:00.000Z');
      expect(page2Req.pageToken).toBe('tok-page-2');

      // 在第 2 页点击「刷新列表」：推进时间窗口到 T1 并回到第 1 页，拿到新审计记录
      findButton(host, '刷新列表').click();
      await flushUi();

      expect(listEventsMock).toHaveBeenCalledTimes(3);
      const refreshReq = listEventsMock.mock.calls[2]?.[0] as ListEventsRequest;
      expect(refreshReq.endTime).toBe('2026-11-28T09:01:00.000Z');
      expect(refreshReq.startTime).toBe('2026-11-21T09:01:00.000Z');
      expect(refreshReq.pageToken).toBeUndefined();

      // 表单输入框同步更新为最新时间范围，且已返回包含 ev-new 的 2 条记录
      expect(
        (vxeHarness.formValues.timeRange as [Dayjs, Dayjs])[1]
          .toDate()
          .toISOString(),
      ).toBe('2026-11-28T09:01:00.000Z');
      expect(host.textContent).toContain('当前第 1 页');
      expect(host.textContent).toContain('本页 2 条记录');
    } finally {
      cleanup();
    }
  });

  it('tracks selected quick presets and advances them on refresh without overwriting custom fixed ranges', async () => {
    listEventsMock.mockResolvedValue({ events: [], nextPageToken: '' });

    const { cleanup, host } = mountAuditPage();
    try {
      await flushUi();

      // 选定「近 1 小时」预设并提交查询
      const rangeSchema = vxeHarness.formOptions.schema.find(
        (item: any) => item.fieldName === 'timeRange',
      );
      const oneHourRange = rangeSchema.componentProps.presets[0].value();
      vxeHarness.formValues.timeRange = oneHourRange;

      vi.setSystemTime(new Date('2026-11-28T09:00:30.000Z'));
      await vxeHarness.formOptions.handleSubmit();
      await flushUi();

      const submitReq = listEventsMock.mock.calls.at(
        -1,
      )?.[0] as ListEventsRequest;
      expect(submitReq.startTime).toBe('2026-11-28T08:00:30.000Z');
      expect(submitReq.endTime).toBe('2026-11-28T09:00:30.000Z');

      // 再过 2 分钟点「刷新列表」，应按 1 小时跨度推进到最新
      vi.setSystemTime(new Date('2026-11-28T09:02:30.000Z'));
      findButton(host, '刷新列表').click();
      await flushUi();

      const presetRefreshReq = listEventsMock.mock.calls.at(
        -1,
      )?.[0] as ListEventsRequest;
      expect(presetRefreshReq.startTime).toBe('2026-11-28T08:02:30.000Z');
      expect(presetRefreshReq.endTime).toBe('2026-11-28T09:02:30.000Z');

      // 用户手动设定固定历史区间并提交后，点「刷新列表」不得篡改用户的历史区间
      const fixedRange: [Dayjs, Dayjs] = [
        dayjs('2026-11-20T01:00:00.000Z'),
        dayjs('2026-11-20T03:00:00.000Z'),
      ];
      vxeHarness.formValues.timeRange = fixedRange;
      await vxeHarness.formOptions.handleSubmit();
      await flushUi();

      vi.setSystemTime(new Date('2026-11-28T09:10:00.000Z'));
      findButton(host, '刷新列表').click();
      await flushUi();

      const customRefreshReq = listEventsMock.mock.calls.at(
        -1,
      )?.[0] as ListEventsRequest;
      expect(customRefreshReq.startTime).toBe('2026-11-20T01:00:00.000Z');
      expect(customRefreshReq.endTime).toBe('2026-11-20T03:00:00.000Z');
    } finally {
      cleanup();
    }
  });

  it('advances active relative window when switching category tabs', async () => {
    listEventsMock.mockResolvedValue({ events: [], nextPageToken: '' });

    const { cleanup, host } = mountAuditPage();
    try {
      await flushUi();

      vi.setSystemTime(new Date('2026-11-28T09:05:00.000Z'));
      const resourceLabel = [
        ...host.querySelectorAll('.ant-segmented-item'),
      ].find((item) => item.textContent?.includes('资源变更'));
      const resourceInput = resourceLabel?.querySelector(
        'input',
      ) as HTMLInputElement | null;
      if (!resourceInput) {
        throw new Error('Expected segmented input for 资源变更');
      }
      resourceInput.click();
      await flushUi();

      const tabReq = listEventsMock.mock.calls.at(-1)?.[0] as ListEventsRequest;
      expect(tabReq.category).toBe('AUDIT_CATEGORY_RESOURCE');
      expect(tabReq.endTime).toBe('2026-11-28T09:05:00.000Z');
      expect(tabReq.startTime).toBe('2026-11-21T09:05:00.000Z');
    } finally {
      cleanup();
    }
  });
});
