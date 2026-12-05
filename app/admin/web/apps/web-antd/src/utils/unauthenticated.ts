import { message } from 'ant-design-vue';

export interface LoginRedirectStore {
  redirectToLogin: (returnTo?: null | string) => void;
}

export function warnAndRedirectToLogin(
  authStore: LoginRedirectStore,
  warningMessage: string,
) {
  message.warning(warningMessage);
  authStore.redirectToLogin();
}
