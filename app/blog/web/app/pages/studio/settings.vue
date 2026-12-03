<script setup lang="ts">
import type { BlogRole } from '@plateau/api/plateau/blog/auth/v1'
import type { SocialLink } from '@plateau/api/plateau/blog/profile/v1'
import type { Site, SiteUser } from '@plateau/api/plateau/blog/site/v1'
import { SiteName, SiteUpdateFields } from '@plateau/api/plateau/blog/site/v1/site.crud'
import { buildUpdatePatch } from '@servora/plateau-utils/crud'
import { TabsContent, TabsList, TabsRoot, TabsTrigger } from 'reka-ui'
import { resolveBlogApiError } from '~/utils/errors'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '站点设置 | 创作工作台',
})

const api = useBlogApi()
const { session, isAuthenticated, isAdmin, loginHref } = useBlogSession()

const activeTab = ref<'site' | 'roles'>('site')
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)

const siteData = ref<Site | null>(null)
const siteForm = reactive({
  title: '',
  subtitle: '',
  description: '',
  logoUri: '',
  faviconUri: '',
  announcement: '',
  footerText: '',
  allowAnonymousComment: true,
  socialLinks: [] as SocialLink[],
})
const siteInitial = ref<{
  title: string
  subtitle: string
  description: string
  logoUri: string
  faviconUri: string
  announcement: string
  footerText: string
  allowAnonymousComment: boolean
  socialLinks: SocialLink[]
} | null>(null)
const rebuildingIndex = ref(false)

const siteUsers = ref<SiteUser[]>([])

function normalizeSocialLinks(links?: SocialLink[]): SocialLink[] {
  return (links ?? [])
    .filter(item => item.uri?.trim())
    .map(item => ({
      platform: item.platform ?? '',
      label: item.label ?? '',
      uri: item.uri?.trim() ?? '',
    }))
}

function syncSiteForm(site: Site) {
  siteData.value = site
  siteForm.title = site.title || ''
  siteForm.subtitle = site.subtitle || ''
  siteForm.description = site.description || ''
  siteForm.logoUri = site.logoUri || ''
  siteForm.faviconUri = site.faviconUri || ''
  siteForm.announcement = site.announcement || ''
  siteForm.footerText = site.footerText || ''
  siteForm.allowAnonymousComment = site.allowAnonymousComment ?? true
  siteForm.socialLinks = normalizeSocialLinks(site.socialLinks)
  siteInitial.value = {
    title: siteForm.title.trim(),
    subtitle: siteForm.subtitle.trim(),
    description: siteForm.description.trim(),
    logoUri: siteForm.logoUri.trim(),
    faviconUri: siteForm.faviconUri.trim(),
    announcement: siteForm.announcement.trim(),
    footerText: siteForm.footerText.trim(),
    allowAnonymousComment: siteForm.allowAnonymousComment,
    socialLinks: normalizeSocialLinks(siteForm.socialLinks),
  }
}

async function loadSiteSettings() {
  if (!isAuthenticated.value || !isAdmin.value) return
  try {
    const [site, usersRes] = await Promise.all([
      api.site.GetSite({ name: SiteName.format({ site: 'default' }) }),
      api.site.ListSiteUsers({}),
    ])
    syncSiteForm(site)
    siteUsers.value = usersRes.users ?? []
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

onMounted(() => {
  loadSiteSettings()
})

async function saveSite() {
  if (!siteData.value?.name) return
  try {
    const current = {
      title: siteForm.title.trim(),
      subtitle: siteForm.subtitle.trim(),
      description: siteForm.description.trim(),
      logoUri: siteForm.logoUri.trim(),
      faviconUri: siteForm.faviconUri.trim(),
      announcement: siteForm.announcement.trim(),
      footerText: siteForm.footerText.trim(),
      allowAnonymousComment: siteForm.allowAnonymousComment,
      socialLinks: normalizeSocialLinks(siteForm.socialLinks),
    }
    const patch = buildUpdatePatch(
      SiteUpdateFields,
      siteInitial.value ?? {},
      current,
      { clearableFields: ['subtitle', 'description', 'logoUri', 'faviconUri', 'announcement', 'footerText'] },
    )
    if (!patch.hasChanges) {
      feedback.value = { type: 'success', text: '站点配置未发生变化。' }
      return
    }
    const updated = await api.site.UpdateSite({
      site: {
        name: siteData.value.name,
        etag: siteData.value.etag,
        ...patch.body,
      },
      updateMask: patch.updateMask,
    })
    syncSiteForm(updated)
    feedback.value = { type: 'success', text: '站点配置已更新。' }
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function triggerRebuildIndex() {
  rebuildingIndex.value = true
  try {
    const res = await api.post.RebuildPostIndex({})
    feedback.value = { type: 'success', text: `全文检索索引重建完成，共索引 ${res.indexedCount ?? '0'} 篇已发布文章。` }
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    rebuildingIndex.value = false
  }
}

async function changeUserRole(user: SiteUser, nextRole: string) {
  const userId = user.profile?.userId
  if (!userId) return
  try {
    await api.site.UpdateSiteUserRole({
      userId,
      role: nextRole as BlogRole,
    })
    const refreshed = await api.site.ListSiteUsers({})
    siteUsers.value = refreshed.users ?? []
    feedback.value = { type: 'success', text: `已更新「${user.profile?.displayName || userId}」的站点角色。` }
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}
</script>

<template>
  <div v-if="!isAuthenticated" class="card" style="max-width: 520px; margin: 3rem auto; padding: 2.5rem; text-align: center;">
    <h1 class="text-creative">请先登录</h1>
    <p class="text-muted" style="margin: 0.5rem 0 1rem;">请使用具备站长权限的账号登录访问站点设置。</p>
    <a :href="loginHref('/studio/settings')" class="btn btn-primary">OIDC 登录</a>
  </div>

  <div v-else-if="!isAdmin" class="card" style="max-width: 520px; margin: 3rem auto; padding: 2.5rem; text-align: center;">
    <h1 class="text-creative">仅站长可配置站点</h1>
    <p class="text-muted" style="margin: 0.5rem 0 1rem;">站点全局配置与成员角色仅开放给博客站长管理；如需修改个人笔名或头像请前往个人画像。</p>
    <NuxtLink to="/studio/profile" class="btn btn-primary">前往个人画像</NuxtLink>
  </div>

  <div v-else class="settings-page">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <TabsRoot v-model="activeTab" class="settings-tabs">
      <TabsList class="settings-tab-list">
        <TabsTrigger value="site" class="settings-tab-trigger">站点全局配置</TabsTrigger>
        <TabsTrigger value="roles" class="settings-tab-trigger">成员角色管理</TabsTrigger>
      </TabsList>

      <TabsContent value="site" class="card settings-card">
        <div class="site-card-header">
          <div>
            <h2 class="text-creative">站点全局配置</h2>
            <p class="field-hint">配置博客标题、副标题、公告横幅、页脚文案、匿名评论开关与全文检索索引。</p>
          </div>
          <button type="button" class="btn btn-sm" :disabled="rebuildingIndex" @click="triggerRebuildIndex">
            <BlogIcon name="tabler:refresh" />
            <span>{{ rebuildingIndex ? '正在重建索引…' : '全量重建搜索索引' }}</span>
          </button>
        </div>

        <form class="settings-form" style="margin-top: 1.2rem;" @submit.prevent="saveSite">
          <div class="form-grid-2">
            <div class="field-group">
              <label class="field-label">站点标题（必填）</label>
              <input v-model="siteForm.title" type="text" class="field-input" required>
            </div>
            <div class="field-group">
              <label class="field-label">站点副标题</label>
              <input v-model="siteForm.subtitle" type="text" class="field-input">
            </div>
          </div>

          <div class="field-group">
            <label class="field-label">SEO 站点描述</label>
            <textarea v-model="siteForm.description" class="field-textarea" />
          </div>

          <div class="form-grid-2">
            <div class="field-group">
              <label class="field-label">Logo 外链 URL</label>
              <input v-model="siteForm.logoUri" type="url" class="field-input">
            </div>
            <div class="field-group">
              <label class="field-label">Favicon 外链 URL</label>
              <input v-model="siteForm.faviconUri" type="url" class="field-input">
            </div>
          </div>

          <div class="form-grid-2">
            <div class="field-group">
              <label class="field-label">侧边栏公告</label>
              <input v-model="siteForm.announcement" type="text" class="field-input" placeholder="留空隐藏公告卡片">
            </div>
            <div class="field-group">
              <label class="field-label">页脚版权文案</label>
              <input v-model="siteForm.footerText" type="text" class="field-input">
            </div>
          </div>

          <label style="display: flex; align-items: center; gap: 0.5rem; font-size: 0.88rem; cursor: pointer;">
            <input v-model="siteForm.allowAnonymousComment" type="checkbox">
            <span>允许未登录访客发表匿名评论（自动受 Redis IP 频率限制保护）</span>
          </label>

          <div class="field-group">
            <div class="social-header">
              <label class="field-label">站点底部与导航社交链接</label>
              <button type="button" class="btn btn-sm" @click="siteForm.socialLinks.push({ platform: 'github', label: 'GitHub', uri: '' })">
                添加链接
              </button>
            </div>
            <div v-for="(link, idx) in siteForm.socialLinks" :key="idx" class="social-row">
              <input v-model="link.label" type="text" class="field-input" style="max-width: 150px;" placeholder="显示名称">
              <input v-model="link.uri" type="url" class="field-input" placeholder="https://github.com/org">
              <button type="button" class="btn btn-danger btn-sm" @click="siteForm.socialLinks.splice(idx, 1)">移除</button>
            </div>
          </div>

          <div>
            <button type="submit" class="btn btn-primary">保存站点设置</button>
          </div>
        </form>
      </TabsContent>

      <TabsContent value="roles" class="card settings-card">
        <h2 class="text-creative">成员角色管理</h2>
        <p class="field-hint" style="margin-bottom: 1rem;">
          已通过 OIDC 登录过博客的用户会自动出现在下方列表。平台运营人员通过 <code>platform:default#operator</code> 自动继承博客站长权限；当前登录账号禁止自降权。
        </p>

        <div class="studio-table-wrap">
          <table class="studio-table">
            <thead>
              <tr>
                <th>用户名称</th>
                <th>主页短链</th>
                <th>已发布文章</th>
                <th>站点角色</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="item in siteUsers" :key="item.profile?.userId">
                <td style="font-weight: 600;">
                  {{ item.profile?.displayName }}
                  <span v-if="item.profile?.userId === session?.user?.userId" class="pill-badge" style="margin-left: 0.4rem;">当前账号</span>
                </td>
                <td class="text-muted">{{ item.profile?.slug || '—' }}</td>
                <td>{{ item.profile?.postCount ?? '0' }}</td>
                <td style="max-width: 260px;">
                  <span v-if="item.inheritedAdmin" class="inherited-admin-badge">
                    站长（平台权限继承）
                  </span>
                  <select
                    v-else
                    class="field-select"
                    :value="item.role || 'BLOG_ROLE_READER'"
                    :disabled="item.profile?.userId === session?.user?.userId && item.role === 'BLOG_ROLE_ADMIN'"
                    @change="changeUserRole(item, ($event.target as HTMLSelectElement).value)"
                  >
                    <option value="BLOG_ROLE_READER">读者（无创作权限）</option>
                    <option value="BLOG_ROLE_AUTHOR">创作者（Author）</option>
                    <option value="BLOG_ROLE_ADMIN">独立博客站长（Admin）</option>
                  </select>
                </td>
              </tr>
              <tr v-if="!siteUsers.length">
                <td colspan="4" class="text-muted" style="text-align: center; padding: 1.75rem;">暂无登录记录</td>
              </tr>
            </tbody>
          </table>
        </div>
      </TabsContent>
    </TabsRoot>
  </div>
</template>

<style scoped>
.settings-page {
  display: grid;
  gap: 1rem;
  max-width: 960px;
  margin-inline: auto;
}

.settings-tab-list {
  display: flex;
  flex-wrap: wrap;
  gap: 0.4rem;
  margin-bottom: 1rem;
}

.settings-tab-trigger {
  padding: 0.48rem 1rem;
  border: 1px solid var(--c-border);
  border-radius: 0.55rem;
  background-color: var(--ld-bg-card);
  font-size: 0.88rem;
  color: var(--c-text-2);
  transition: all 0.16s;
}

.settings-tab-trigger[data-state="active"] {
  border-color: var(--c-primary);
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.settings-card {
  padding: 1.5rem;
}

.settings-card h2 {
  font-size: 1.2rem;
  color: var(--c-text);
  margin-bottom: 0.25rem;
}

.settings-form {
  display: grid;
  gap: 1rem;
}

.form-grid-2 {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0.9rem;
}

@media (max-width: 680px) {
  .form-grid-2 {
    grid-template-columns: 1fr;
  }
}

.social-header,
.site-card-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
}

.social-row {
  display: flex;
  gap: 0.45rem;
  margin-top: 0.35rem;
}

.inherited-admin-badge {
  display: inline-flex;
  align-items: center;
  padding: 0.32rem 0.7rem;
  border: 1px solid var(--c-primary);
  border-radius: 0.5rem;
  background-color: var(--c-primary-soft);
  font-size: 0.82rem;
  font-weight: 600;
  color: var(--c-primary);
}
</style>
