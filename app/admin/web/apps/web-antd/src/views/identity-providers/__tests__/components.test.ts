/* eslint-disable vue/one-component-per-file */

import type { IdentityProvider } from '@plateau/api/plateau/identity/v1';

import type { App } from 'vue';

import {
  createApp,
  defineComponent,
  h,
  inject,
  nextTick,
  onMounted,
  provide,
  ref,
} from 'vue';

import { createPinia, setActivePinia } from 'pinia';
import { beforeEach, describe, expect, it, vi } from 'vitest';

import { useAuthStore } from '#/store';

import CreateIdentityProviderDrawer from '../components/create-identity-provider-drawer.vue';
import DeleteIdentityProviderModal from '../components/delete-identity-provider-modal.vue';
import IdentityProviderDetailDrawer from '../components/identity-provider-detail-drawer.vue';
import AdminIdentityProvidersPage from '../index.vue';

const {
  createIdentityProviderMock,
  deleteIdentityProviderMock,
  disableIdentityProviderMock,
  drawerHarnesses,
  enableIdentityProviderMock,
  getIdentityProviderMock,
  listIdentityProvidersMock,
  modalHarnesses,
  routeQuery,
  routerReplaceMock,
  updateIdentityProviderMock,
  vxeHarness,
} = vi.hoisted(() => {
  return {
    createIdentityProviderMock: vi.fn(),
    deleteIdentityProviderMock: vi.fn(),
    disableIdentityProviderMock: vi.fn(),
    drawerHarnesses: [] as Array<{
      close: ReturnType<typeof vi.fn>;
      data: any;
      isOpen: { value: boolean };
      options: any;
      state: Record<string, any>;
    }>,
    enableIdentityProviderMock: vi.fn(),
    getIdentityProviderMock: vi.fn(),
    listIdentityProvidersMock: vi.fn(),
    modalHarnesses: [] as Array<{
      close: ReturnType<typeof vi.fn>;
      data: any;
      isOpen: { value: boolean };
      options: any;
      state: Record<string, any>;
    }>,
    routeQuery: {} as Record<string, unknown>,
    routerReplaceMock: vi.fn().mockResolvedValue(undefined),
    updateIdentityProviderMock: vi.fn(),
    vxeHarness: {
      formValues: {} as Record<string, any>,
      latestSubmissionValues: {} as Record<string, any>,
      proxyQuery: null as
        | ((params: unknown, formValues?: any) => Promise<any>)
        | null,
    },
  };
});

vi.mock('vue-router', () => ({
  useRoute: () => ({ query: routeQuery }),
  useRouter: () => ({
    currentRoute: { value: { fullPath: '/identity-providers' } },
    push: vi.fn(),
    replace: routerReplaceMock,
  }),
}));

vi.mock('@vben/icons', () => ({
  IconifyIcon: defineComponent({
    name: 'IconifyIconStub',
    props: {
      icon: { default: '', type: String },
    },
    setup(props) {
      return () => h('span', { 'data-icon': props.icon });
    },
  }),
}));

vi.mock('@vben/common-ui', () => {
  const PARENT_DRAWER_SYMBOL = Symbol('parentDrawer');

  return {
    Page: defineComponent({
      name: 'PageStub',
      setup(_props, { slots }) {
        return () => h('div', slots.default?.());
      },
    }),
    useVbenDrawer: (options: any = {}) => {
      const isOpen = ref(false);
      const state = ref<Record<string, any>>({});
      const parentEntry = options.connectedComponent
        ? null
        : inject<any>(PARENT_DRAWER_SYMBOL, null);

      const entry = {
        childOpen: null as ((payload: any) => void) | null,
        close: vi.fn(() => {
          isOpen.value = false;
          void options.onOpenChange?.(false);
        }),
        data: undefined as any,
        isOpen,
        options,
        state: state.value,
      };
      drawerHarnesses.push(entry);

      if (parentEntry) {
        parentEntry.childOpen = (payload: any) => {
          entry.data = payload;
          isOpen.value = true;
          void options.onOpenChange?.(true);
        };
      }

      const api = {
        close: entry.close,
        getData: () => entry.data ?? parentEntry?.data,
        open: vi.fn(() => {
          isOpen.value = true;
          if (entry.childOpen) {
            entry.childOpen(entry.data);
          } else {
            void options.onOpenChange?.(true);
          }
        }),
        setData: vi.fn((payload: any) => {
          entry.data = payload;
          return api;
        }),
        setState: vi.fn((patch: Record<string, any>) => {
          Object.assign(entry.state, patch);
        }),
      };

      const Comp = defineComponent({
        name: 'VbenDrawerStub',
        setup(_props, { attrs, slots }) {
          if (options.connectedComponent) {
            provide(PARENT_DRAWER_SYMBOL, entry);
            return () =>
              h(options.connectedComponent, {
                ...attrs,
              });
          }
          return () =>
            isOpen.value
              ? h('div', { 'data-drawer-open': 'true' }, [
                  slots.extra?.(),
                  slots.default?.(),
                ])
              : null;
        },
      });

      return [Comp, api] as const;
    },
    useVbenModal: (options: any = {}) => {
      const isOpen = ref(false);
      const state = ref<Record<string, any>>({});
      const entry = {
        close: vi.fn(() => {
          isOpen.value = false;
          void options.onOpenChange?.(false);
        }),
        data: undefined as any,
        isOpen,
        options,
        state: state.value,
      };
      modalHarnesses.push(entry);

      const api = {
        close: entry.close,
        getData: () => entry.data,
        open: vi.fn(() => {
          isOpen.value = true;
          void options.onOpenChange?.(true);
        }),
        setData: vi.fn((payload: any) => {
          entry.data = payload;
          return api;
        }),
        setState: vi.fn((patch: Record<string, any>) => {
          Object.assign(entry.state, patch);
        }),
      };

      const Comp = defineComponent({
        name: 'VbenModalStub',
        setup(_props, { attrs, slots }) {
          if (options.connectedComponent) {
            return () =>
              h(options.connectedComponent, {
                ...attrs,
              });
          }
          return () =>
            isOpen.value
              ? h('div', { 'data-modal-open': 'true' }, [slots.default?.()])
              : null;
        },
      });

      return [Comp, api] as const;
    },
  };
});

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

    const gridApi = {
      query: async (customValues: Record<string, any> = {}) => {
        return await vxeHarness.proxyQuery?.(
          {},
          { ...vxeHarness.latestSubmissionValues, ...customValues },
        );
      },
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
  buildOidcLoginUrl: vi.fn((v?: null | string) => v || '/'),
  createAdminApi: vi.fn(),
  GATEWAY_LOGOUT_PATH: '/oauth2/logout',
  createIdentityProvider: createIdentityProviderMock,
  deleteIdentityProvider: deleteIdentityProviderMock,
  disableIdentityProvider: disableIdentityProviderMock,
  enableIdentityProvider: enableIdentityProviderMock,
  getIdentityProvider: getIdentityProviderMock,
  listIdentityProviders: listIdentityProvidersMock,
  resolveAdminApiError: vi.fn(() => ({
    category: 'unknown',
    message: 'error',
    preserveSession: true,
    shouldRefreshRecord: false,
    silent: false,
  })),
  sanitizeReturnTo: vi.fn((v: string) => v || '/overview'),
  updateIdentityProvider: updateIdentityProviderMock,
}));

async function flushUi() {
  await Promise.resolve();
  await nextTick();
  await Promise.resolve();
  await nextTick();
}

function setInputValue(input: HTMLInputElement, value: string) {
  input.value = value;
  input.dispatchEvent(new Event('input', { bubbles: true }));
  input.dispatchEvent(new Event('change', { bubbles: true }));
}

describe('identity provider drawers, delete modal, and page interactions', () => {
  beforeEach(() => {
    drawerHarnesses.length = 0;
    modalHarnesses.length = 0;
    createIdentityProviderMock.mockReset();
    deleteIdentityProviderMock.mockReset();
    disableIdentityProviderMock.mockReset();
    enableIdentityProviderMock.mockReset();
    getIdentityProviderMock.mockReset();
    listIdentityProvidersMock.mockReset().mockResolvedValue({
      identityProviders: [],
      nextPageToken: '',
      totalSize: '0',
    });
    updateIdentityProviderMock.mockReset();
    routerReplaceMock.mockClear();
    for (const key of Object.keys(routeQuery)) {
      Reflect.deleteProperty(routeQuery, key);
    }
  });

  it('switches presets, previews callback URL live, and emits created provider in CreateIdentityProviderDrawer', async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const createdCallback = vi.fn();
    const host = document.createElement('div');
    document.body.append(host);
    const app: App = createApp(
      defineComponent({
        setup() {
          return () =>
            h(CreateIdentityProviderDrawer, { onCreated: createdCallback });
        },
      }),
    );
    app.use(pinia);
    app.mount(host);

    try {
      const innerDrawer = drawerHarnesses[0];
      if (!innerDrawer) {
        throw new Error('Expected CreateIdentityProviderDrawer harness');
      }
      innerDrawer.isOpen.value = true;
      await innerDrawer.options.onOpenChange?.(true);
      await flushUi();

      // 默认 Google 预设只读展示 accounts.google.com
      expect(host.textContent).toContain('Google');
      expect(host.querySelector('input[disabled]')?.getAttribute('value')).toBe(
        'https://accounts.google.com',
      );

      // 切换为 GitHub 预设：隐藏 Issuer 输入框，预填 read:user 与 user:email
      const githubCard = host.querySelector(
        '[data-preset-key="github"]',
      ) as HTMLElement;
      githubCard.click();
      await flushUi();
      expect(host.textContent).toContain('read:user（基础资料）');
      expect(host.textContent).toContain('user:email（已验证邮箱）');
      expect(host.textContent).not.toContain('OIDC 签发方地址');

      // 输入自定义 identityProviderId 实时展示预计回调路径
      const inputs = [...host.querySelectorAll('input:not([type="checkbox"])')];
      const nameInput = inputs.find((el) =>
        el.getAttribute('placeholder')?.includes('GitHub 登录'),
      ) as HTMLInputElement;
      const slugInput = inputs.find((el) =>
        el.getAttribute('placeholder')?.includes('留空自动生成'),
      ) as HTMLInputElement;
      const clientIdInput = inputs.find((el) =>
        el.getAttribute('placeholder')?.includes('Client ID'),
      ) as HTMLInputElement;
      const secretInput = host.querySelector(
        'input[type="password"]',
      ) as HTMLInputElement;

      setInputValue(nameInput, 'GitHub 企业组织');
      setInputValue(slugInput, 'github-org');
      setInputValue(clientIdInput, 'Iv1.123456');
      setInputValue(secretInput, 'ghs_super_secret');
      await flushUi();

      expect(host.textContent).toContain(
        '/v1/identity/authn/idp/github-org/callback',
      );

      const createdProvider: IdentityProvider = {
        callbackUrl:
          'http://id.plateau.localhost:8080/v1/identity/authn/idp/github-org/callback',
        clientId: 'Iv1.123456',
        clientSecretPrefix: 'ghs_••••',
        displayName: 'GitHub 企业组织',
        etag: 'W/"1"',
        hasClientSecret: true,
        idpId: 'github-org',
        linkedUserCount: '0',
        name: 'identityProviders/github-org',
        scopes: ['read:user', 'user:email'],
        status: 'IDENTITY_PROVIDER_STATUS_ACTIVE',
        template: 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
      };
      createIdentityProviderMock.mockResolvedValueOnce(createdProvider);

      await innerDrawer.options.onConfirm();
      await flushUi();

      expect(createIdentityProviderMock).toHaveBeenCalledWith({
        identityProvider: {
          allowAutoSignup: true,
          clientId: 'Iv1.123456',
          clientSecret: 'ghs_super_secret',
          displayName: 'GitHub 企业组织',
          emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
          scopes: ['read:user', 'user:email'],
          template: 'IDENTITY_PROVIDER_TEMPLATE_GITHUB',
        },
        identityProviderId: 'github-org',
      });
      expect(createdCallback).toHaveBeenCalledWith(createdProvider);
    } finally {
      app.unmount();
      host.remove();
    }
  });

  it('protects client_secret from accidental overwrite and clears plaintext memory after rotation in IdentityProviderDetailDrawer', async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const authStore = useAuthStore();
    authStore.syncUserSnapshot(
      { email: 'admin@plateau.local', userId: 'u_admin' },
      ['access_admin', 'manage_idps'],
    );

    const existingProvider: IdentityProvider = {
      allowAutoSignup: true,
      callbackUrl:
        'http://id.plateau.localhost:8080/v1/identity/authn/idp/corp-sso/callback',
      clientId: 'corp-client',
      clientSecretPrefix: 'sec_abcd',
      displayName: '企业 OIDC',
      emailLinkingPolicy: 'EMAIL_LINKING_POLICY_PROMPT_PASSWORD',
      etag: 'W/"v1"',
      hasClientSecret: true,
      idpId: 'corp-sso',
      issuer: 'https://sso.example.com',
      linkedUserCount: '18',
      name: 'identityProviders/corp-sso',
      scopes: ['openid', 'profile', 'email'],
      status: 'IDENTITY_PROVIDER_STATUS_ACTIVE',
      template: 'IDENTITY_PROVIDER_TEMPLATE_GENERIC_OIDC',
    };
    getIdentityProviderMock.mockResolvedValue(existingProvider);

    const host = document.createElement('div');
    document.body.append(host);
    const app: App = createApp(IdentityProviderDetailDrawer);
    app.use(pinia);
    app.mount(host);

    try {
      const detailDrawer = drawerHarnesses[0];
      if (!detailDrawer) {
        throw new Error('Expected IdentityProviderDetailDrawer harness');
      }
      detailDrawer.data = {
        highlightCallback: true,
        resourceName: 'identityProviders/corp-sso',
      };
      detailDrawer.isOpen.value = true;
      await detailDrawer.options.onOpenChange?.(true);
      await flushUi();

      expect(host.textContent).toContain('上游回调地址（Callback URL）');
      expect(host.textContent).toContain('已关联 18 人');
      expect(host.textContent).toContain('sec_abcd••••');
      expect(host.querySelector('input[type="password"]')).toBeNull();

      // 1. 仅修改显示名称，不展开「更换密钥」：updateMask 绝不包含 client_secret
      const textInputs = [
        ...host.querySelectorAll(
          'input:not([readonly]):not([type="checkbox"])',
        ),
      ] as HTMLInputElement[];
      const displayNameInput = textInputs.find(
        (el) => el.value === '企业 OIDC',
      );
      if (!displayNameInput) {
        throw new Error('Expected displayName input');
      }
      setInputValue(displayNameInput, '集团统一 OIDC');
      await flushUi();

      updateIdentityProviderMock.mockResolvedValueOnce({
        ...existingProvider,
        displayName: '集团统一 OIDC',
        etag: 'W/"v2"',
      });
      await detailDrawer.options.onConfirm();
      await flushUi();

      expect(updateIdentityProviderMock).toHaveBeenCalledWith({
        identityProvider: {
          displayName: '集团统一 OIDC',
          etag: 'W/"v1"',
          name: 'identityProviders/corp-sso',
        },
        updateMask: 'display_name',
      });

      // 2. 点击「更换密钥」并输入新密钥后保存：包含 client_secret 并在保存后立即收起清空明文输入框
      const rotateBtn = [...host.querySelectorAll('button')].find((btn) =>
        btn.textContent?.includes('更换密钥'),
      );
      if (!rotateBtn) {
        throw new Error('Expected 更换密钥 button');
      }
      rotateBtn.click();
      await flushUi();

      const newSecretInput = host.querySelector(
        'input[type="password"]',
      ) as HTMLInputElement;
      expect(newSecretInput).not.toBeNull();
      setInputValue(newSecretInput, 'new-rotated-secret-999');
      await flushUi();

      updateIdentityProviderMock.mockResolvedValueOnce({
        ...existingProvider,
        clientSecretPrefix: 'new-••••',
        displayName: '集团统一 OIDC',
        etag: 'W/"v3"',
      });
      await detailDrawer.options.onConfirm();
      await flushUi();

      expect(updateIdentityProviderMock).toHaveBeenLastCalledWith({
        identityProvider: {
          clientSecret: 'new-rotated-secret-999',
          etag: 'W/"v2"',
          name: 'identityProviders/corp-sso',
        },
        updateMask: 'client_secret',
      });
      expect(host.querySelector('input[type="password"]')).toBeNull();
    } finally {
      app.unmount();
      host.remove();
    }
  });

  it('warns about linkedUserCount and requires matching idpId in DeleteIdentityProviderModal', async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const deletedSpy = vi.fn();

    const host = document.createElement('div');
    document.body.append(host);
    const app: App = createApp(
      defineComponent({
        setup() {
          return () =>
            h(DeleteIdentityProviderModal, { onDeleted: deletedSpy });
        },
      }),
    );
    app.use(pinia);
    app.mount(host);

    try {
      const modal = modalHarnesses[0];
      if (!modal) {
        throw new Error('Expected DeleteIdentityProviderModal harness');
      }
      modal.data = {
        provider: {
          displayName: 'Google 登录',
          etag: 'W/"del-1"',
          idpId: 'google',
          linkedUserCount: '12',
          name: 'identityProviders/google',
          template: 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
        },
      };
      modal.isOpen.value = true;
      await modal.options.onOpenChange?.(true);
      await flushUi();

      expect(host.textContent).toContain('12 位已关联用户');
      expect(modal.state.confirmDisabled).toBe(true);

      const confirmInput = host.querySelector('input') as HTMLInputElement;
      setInputValue(confirmInput, 'wrong-id');
      await flushUi();
      expect(modal.state.confirmDisabled).toBe(true);

      setInputValue(confirmInput, 'google');
      await flushUi();
      expect(modal.state.confirmDisabled).toBe(false);

      deleteIdentityProviderMock.mockResolvedValueOnce({});
      await modal.options.onConfirm();
      await flushUi();

      expect(deleteIdentityProviderMock).toHaveBeenCalledWith({
        etag: 'W/"del-1"',
        name: 'identityProviders/google',
      });
      expect(deletedSpy).toHaveBeenCalledTimes(1);
    } finally {
      app.unmount();
      host.remove();
    }
  });

  it('auto-opens detail drawer with authoritative callbackUrl after creating a provider on AdminIdentityProvidersPage', async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const authStore = useAuthStore();
    authStore.syncUserSnapshot(
      { email: 'admin@plateau.local', userId: 'u_admin' },
      ['access_admin', 'manage_idps'],
    );

    const createdProvider: IdentityProvider = {
      callbackUrl:
        'http://id.plateau.localhost:8080/v1/identity/authn/idp/idp_auto123/callback',
      clientId: 'cli_1',
      displayName: 'Auto IdP',
      etag: 'W/"1"',
      hasClientSecret: true,
      idpId: 'idp_auto123',
      linkedUserCount: '0',
      name: 'identityProviders/idp_auto123',
      scopes: ['openid', 'profile', 'email'],
      status: 'IDENTITY_PROVIDER_STATUS_ACTIVE',
      template: 'IDENTITY_PROVIDER_TEMPLATE_GOOGLE',
    };
    getIdentityProviderMock.mockResolvedValue(createdProvider);

    const host = document.createElement('div');
    document.body.append(host);
    const app: App = createApp(AdminIdentityProvidersPage);
    app.use(pinia);
    app.mount(host);

    try {
      await flushUi();
      expect(listIdentityProvidersMock).toHaveBeenCalledTimes(1);
      expect(host.textContent).toContain('+ 新建身份提供商');

      // 触发新建抽屉成功回调（模拟创建完成），验证详情抽屉自动以 highlightCallback=true 打开并展示权威回调地址
      const createInnerDrawer = drawerHarnesses.find(
        (item) => item.options.confirmText === '创建身份提供商',
      );
      const detailInnerDrawer = drawerHarnesses.find(
        (item) => item.options.confirmText === '保存配置修改',
      );
      if (!createInnerDrawer || !detailInnerDrawer) {
        throw new Error('Expected both create and detail drawer harnesses');
      }

      createInnerDrawer.isOpen.value = true;
      await createInnerDrawer.options.onOpenChange?.(true);
      await flushUi();

      const inputs = [...host.querySelectorAll('input:not([type="checkbox"])')];
      const nameInput = inputs.find((el) =>
        el.getAttribute('placeholder')?.includes('Google 登录'),
      ) as HTMLInputElement;
      const clientIdInput = inputs.find((el) =>
        el.getAttribute('placeholder')?.includes('Client ID'),
      ) as HTMLInputElement;
      const secretInput = host.querySelector(
        'input[type="password"]',
      ) as HTMLInputElement;

      setInputValue(nameInput, 'Auto IdP');
      setInputValue(clientIdInput, 'cli_1');
      setInputValue(secretInput, 'sec_1');
      await flushUi();

      createIdentityProviderMock.mockResolvedValueOnce(createdProvider);
      await createInnerDrawer.options.onConfirm();
      await flushUi();

      expect(detailInnerDrawer.isOpen.value).toBe(true);
      expect(detailInnerDrawer.data).toMatchObject({
        highlightCallback: true,
        resourceName: 'identityProviders/idp_auto123',
      });
      expect(host.textContent).toContain('新建完成 · 请配置到上游');
      const readonlyValues = [
        ...host.querySelectorAll<HTMLInputElement>('input[readonly]'),
      ].map((el) => el.value);
      expect(readonlyValues).toContain(
        'http://id.plateau.localhost:8080/v1/identity/authn/idp/idp_auto123/callback',
      );
    } finally {
      app.unmount();
      host.remove();
    }
  });
});
