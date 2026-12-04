import type { RouteRecordRaw } from 'vue-router';

import { $t } from '#/locales';

const routes: RouteRecordRaw[] = [
  {
    component: () => import('#/views/tenants/index.vue'),
    meta: {
      authority: ['view_tenants'],
      fullPathKey: false,
      icon: 'lucide:building-2',
      order: 3,
      title: $t('page.tenants.title'),
    },
    name: 'Tenants',
    path: '/tenants',
  },
];

export default routes;
