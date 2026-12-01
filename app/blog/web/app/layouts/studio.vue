<script setup lang="ts">
const route = useRoute()
const { session, isAuthenticated, role, isAdmin, canWrite, fetchSession, logout, loginHref } = useBlogSession()
const { preference, cycleTheme } = useBlogTheme()

await useAsyncData('blog:studio-session', async () => {
  await fetchSession(true)
  return true
})

const roleBadgeText = computed(() => {
  if (role.value === 'BLOG_ROLE_ADMIN') return '站长'
  if (role.value === 'BLOG_ROLE_AUTHOR') return '创作者'
  if (role.value === 'BLOG_ROLE_READER') return '读者'
  return '访客'
})

const displayName = computed(() =>
  session.value?.profile?.effectiveAuthor?.displayName
  || session.value?.user?.profile?.name
  || session.value?.user?.email
  || '未登录',
)
</script>

<template>
  <div class="studio-shell">
    <header class="studio-topbar">
      <div class="studio-topbar-left">
        <NuxtLink to="/studio" class="studio-brand text-creative">
          <span class="studio-logo">S</span>
          <span>创作工作台</span>
        </NuxtLink>

        <nav v-if="isAuthenticated" class="studio-nav">
          <NuxtLink v-if="canWrite" to="/studio" class="studio-nav-link" :class="{ active: route.path === '/studio' || route.path.startsWith('/studio/posts') }">
            <BlogIcon name="tabler:article" />
            <span>文章管理</span>
          </NuxtLink>
          <NuxtLink v-if="canWrite" to="/studio/attachments" class="studio-nav-link" :class="{ active: route.path.startsWith('/studio/attachments') }">
            <BlogIcon name="tabler:cloud-upload" />
            <span>附件中心</span>
          </NuxtLink>
          <NuxtLink v-if="canWrite" to="/studio/comments" class="studio-nav-link" :class="{ active: route.path.startsWith('/studio/comments') }">
            <BlogIcon name="tabler:messages" />
            <span>评论管理</span>
          </NuxtLink>
          <NuxtLink v-if="isAdmin" to="/studio/pages" class="studio-nav-link" :class="{ active: route.path.startsWith('/studio/pages') }">
            <BlogIcon name="tabler:files" />
            <span>独立页面</span>
          </NuxtLink>
          <NuxtLink v-if="isAdmin" to="/studio/links" class="studio-nav-link" :class="{ active: route.path.startsWith('/studio/links') }">
            <BlogIcon name="tabler:link" />
            <span>友链管理</span>
          </NuxtLink>
          <NuxtLink v-if="canWrite" to="/studio/taxonomies" class="studio-nav-link" :class="{ active: route.path === '/studio/taxonomies' }">
            <BlogIcon name="tabler:tags" />
            <span>分类与标签</span>
          </NuxtLink>
          <NuxtLink v-if="isAdmin" to="/studio/settings" class="studio-nav-link" :class="{ active: route.path === '/studio/settings' }">
            <BlogIcon name="tabler:settings" />
            <span>站点设置</span>
          </NuxtLink>
          <NuxtLink to="/studio/profile" class="studio-nav-link" :class="{ active: route.path === '/studio/profile' }">
            <BlogIcon name="tabler:user-circle" />
            <span>个人画像</span>
          </NuxtLink>
        </nav>
      </div>

      <div class="studio-topbar-right">
        <NuxtLink to="/" class="btn btn-ghost btn-sm">
          <BlogIcon name="tabler:external-link" />
          <span>公开站点</span>
        </NuxtLink>

        <button type="button" class="btn btn-ghost btn-sm" :title="`主题：${preference}`" @click="cycleTheme">
          <BlogIcon :name="preference === 'dark' ? 'tabler:moon' : preference === 'light' ? 'tabler:sun' : 'tabler:device-desktop'" />
        </button>

        <template v-if="isAuthenticated">
          <div class="studio-user-pill">
            <span class="studio-user-name">{{ displayName }}</span>
            <span class="pill-badge">{{ roleBadgeText }}</span>
          </div>
          <button type="button" class="btn btn-sm" @click="logout('/')">
            退出
          </button>
        </template>
        <a v-else :href="loginHref(route.fullPath)" class="btn btn-primary btn-sm">
          OIDC 登录
        </a>
      </div>
    </header>

    <main class="studio-main">
      <slot />
    </main>
  </div>
</template>

<style scoped>
.studio-shell {
  min-height: 100dvh;
  display: flex;
  flex-direction: column;
  background-color: var(--c-bg-1);
}

.studio-topbar {
  position: sticky;
  top: 0;
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem 1.25rem;
  padding: 0.65rem 1.25rem;
  border-bottom: 1px solid var(--c-border);
  background-color: var(--ld-bg-blur);
  backdrop-filter: blur(12px);
  z-index: 80;
}

.studio-topbar-left,
.studio-topbar-right {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.65rem;
}

.studio-brand {
  display: inline-flex;
  align-items: center;
  gap: 0.55rem;
  margin-inline-end: 0.5rem;
  font-size: 1rem;
  color: var(--c-text);
}

.studio-logo {
  display: grid;
  place-items: center;
  width: 1.85rem;
  height: 1.85rem;
  border-radius: 0.5rem;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-size: 0.92rem;
  font-weight: 700;
  color: #fff;
}

.studio-nav {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem;
}

.studio-nav-link {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.38rem 0.75rem;
  border-radius: 0.5rem;
  font-size: 0.86rem;
  color: var(--c-text-2);
  transition: all 0.16s;
}

.studio-nav-link:hover,
.studio-nav-link.active {
  background-color: var(--c-bg-soft);
  color: var(--c-text);
}

.studio-nav-link.active {
  font-weight: 600;
  color: var(--c-primary);
}

.studio-user-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.84rem;
}

.studio-user-name {
  max-width: 10rem;
  overflow: hidden;
  font-weight: 500;
  color: var(--c-text-1);
  white-space: nowrap;
  text-overflow: ellipsis;
}

.studio-main {
  flex: 1;
  width: 100%;
  max-width: 1440px;
  margin-inline: auto;
  padding: 1.25rem;
}
</style>
