/* cspell:ignore idps */
import type { RouteRecordRaw } from 'vue-router';

import { $t } from '#/locales';

const routes: RouteRecordRaw[] = [
  {
    component: () => import('#/views/identity-providers/index.vue'),
    meta: {
      authority: ['manage_idps'],
      fullPathKey: false,
      icon: 'lucide:globe-lock',
      order: 4,
      title: $t('page.identityProviders.title'),
    },
    name: 'IdentityProviders',
    path: '/identity-providers',
  },
];

export default routes;
