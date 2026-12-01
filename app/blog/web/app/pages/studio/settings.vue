<script setup lang="ts">
import type { BlogRole } from '@plateau/api/plateau/blog/auth/v1'
import type { Profile, SocialLink } from '@plateau/api/plateau/blog/profile/v1'
import { ProfileUpdateFields } from '@plateau/api/plateau/blog/profile/v1/profile.crud'
import type { Site, SiteUser } from '@plateau/api/plateau/blog/site/v1'
import { SiteName, SiteUpdateFields } from '@plateau/api/plateau/blog/site/v1/site.crud'
import { buildUpdatePatch } from '@servora/plateau-utils/crud'
import { TabsContent, TabsList, TabsRoot, TabsTrigger } from 'reka-ui'
import { resolveBlogApiError } from '~/utils/errors'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '个人与站点设置 | 创作工作台',
})

const api = useBlogApi()
const { session, isAuthenticated, isAdmin, fetchSession, loginHref } = useBlogSession()

const activeTab = ref('profile')
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)

const myProfile = ref<Profile | null>(null)
const profileForm = reactive({
  slug: '',
  displayNameOverride: '',
  avatarOverride: '',
  bio: '',
  socialLinks: [] as SocialLink[],
})
const profileInitial = ref<{
  slug: string
  displayNameOverride: string
  avatarOverride: string
  bio: string
  socialLinks: SocialLink[]
} | null>(null)

const siteData = ref<Site | null>(null)
const siteForm = reactive({
  title: '',
  subtitle: '',
  description: '',
  logoUri: '',
  faviconUri: '',
  announcement: '',
  footerText: '',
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

function syncProfileForm(prof: Profile) {
  myProfile.value = prof
  profileForm.slug = prof.slug || ''
  profileForm.displayNameOverride = prof.displayNameOverride || ''
  profileForm.avatarOverride = prof.avatarOverride || ''
  profileForm.bio = prof.bio || ''
  profileForm.socialLinks = normalizeSocialLinks(prof.socialLinks)
  profileInitial.value = {
    slug: profileForm.slug.trim(),
    displayNameOverride: profileForm.displayNameOverride.trim(),
    avatarOverride: profileForm.avatarOverride.trim(),
    bio: profileForm.bio.trim(),
    socialLinks: normalizeSocialLinks(profileForm.socialLinks),
  }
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
  siteForm.socialLinks = normalizeSocialLinks(site.socialLinks)
  siteInitial.value = {
    title: siteForm.title.trim(),
    subtitle: siteForm.subtitle.trim(),
    description: siteForm.description.trim(),
    logoUri: siteForm.logoUri.trim(),
    faviconUri: siteForm.faviconUri.trim(),
    announcement: siteForm.announcement.trim(),
    footerText: siteForm.footerText.trim(),
    socialLinks: normalizeSocialLinks(siteForm.socialLinks),
  }
}

async function loadSettings() {
  if (!isAuthenticated.value) return
  try {
    const prof = await api.profile.GetMyProfile({})
    syncProfileForm(prof)
    if (isAdmin.value) {
      const [site, usersRes] = await Promise.all([
        api.site.GetSite({ name: SiteName.format({ site: 'default' }) }),
        api.site.ListSiteUsers({}),
      ])
      syncSiteForm(site)
      siteUsers.value = usersRes.users ?? []
    }
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

onMounted(() => {
  loadSettings()
})

async function saveProfile() {
  if (!myProfile.value?.name) return
  try {
    const current = {
      slug: profileForm.slug.trim(),
      displayNameOverride: profileForm.displayNameOverride.trim(),
      avatarOverride: profileForm.avatarOverride.trim(),
      bio: profileForm.bio.trim(),
      socialLinks: normalizeSocialLinks(profileForm.socialLinks),
    }
    const patch = buildUpdatePatch(
      ProfileUpdateFields,
      profileInitial.value ?? {},
      current,
      { clearableFields: ['displayNameOverride', 'avatarOverride', 'bio'] },
    )
    if (!patch.hasChanges) {
      feedback.value = { type: 'success', text: '个人画像未发生变化。' }
      return
    }
    const updated = await api.profile.UpdateProfile({
      profile: {
        name: myProfile.value.name,
        etag: myProfile.value.etag,
        ...patch.body,
      },
      updateMask: patch.updateMask,
    })
    syncProfileForm(updated)
    await fetchSession(true)
    feedback.value = { type: 'success', text: '个人博客画像已保存。' }
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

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
    <p class="text-muted" style="margin: 0.5rem 0 1rem;">登录后可自定义个人博客昵称、头像与简介。</p>
    <a :href="loginHref('/studio/settings')" class="btn btn-primary">OIDC 登录</a>
  </div>

  <div v-else class="settings-page">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <TabsRoot v-model="activeTab" class="settings-tabs">
      <TabsList class="settings-tab-list">
        <TabsTrigger value="profile" class="settings-tab-trigger">个人画像</TabsTrigger>
        <TabsTrigger v-if="isAdmin" value="site" class="settings-tab-trigger">站点全局配置</TabsTrigger>
        <TabsTrigger v-if="isAdmin" value="roles" class="settings-tab-trigger">成员角色管理</TabsTrigger>
      </TabsList>

      <TabsContent value="profile" class="card settings-card">
        <h2 class="text-creative">个人博客画像</h2>
        <p class="field-hint" style="margin-bottom: 1.2rem;">
          留空笔名或头像覆盖字段时，自动回退展示 IAM OIDC 资料（当前上游默认名称：{{ myProfile?.oidcProfile?.name || myProfile?.oidcProfile?.preferredUsername || '未设置' }}）。
        </p>

        <form class="settings-form" @submit.prevent="saveProfile">
          <div class="form-grid-2">
            <div class="field-group">
              <label class="field-label">作者主页短链（Slug）</label>
              <input v-model="profileForm.slug" type="text" class="field-input" placeholder="例如 zhangsan">
            </div>
            <div class="field-group">
              <label class="field-label">博客笔名覆盖（留空回退 OIDC 姓名）</label>
              <input v-model="profileForm.displayNameOverride" type="text" class="field-input" placeholder="自定义公开展示笔名">
            </div>
          </div>

          <div class="field-group">
            <label class="field-label">头像外链覆盖（留空回退 OIDC 头像）</label>
            <input v-model="profileForm.avatarOverride" type="url" class="field-input" placeholder="https://example.com/avatar.png">
          </div>

          <div class="field-group">
            <label class="field-label">个人简介（Bio）</label>
            <textarea v-model="profileForm.bio" class="field-textarea" placeholder="一句话介绍你的研究方向或技术领域…" />
          </div>

          <div class="field-group">
            <div class="social-header">
              <label class="field-label">公开社交链接</label>
              <button type="button" class="btn btn-sm" @click="profileForm.socialLinks.push({ platform: 'github', label: 'GitHub', uri: '' })">
                添加链接
              </button>
            </div>
            <div v-for="(link, idx) in profileForm.socialLinks" :key="idx" class="social-row">
              <input v-model="link.label" type="text" class="field-input" style="max-width: 150px;" placeholder="显示名称">
              <input v-model="link.uri" type="url" class="field-input" placeholder="https://github.com/username">
              <button type="button" class="btn btn-danger btn-sm" @click="profileForm.socialLinks.splice(idx, 1)">移除</button>
            </div>
          </div>

          <div>
            <button type="submit" class="btn btn-primary">保存个人画像</button>
          </div>
        </form>
      </TabsContent>

      <TabsContent v-if="isAdmin" value="site" class="card settings-card">
        <div class="site-card-header">
          <div>
            <h2 class="text-creative">站点全局配置</h2>
            <p class="field-hint">配置博客标题、副标题、公告横幅、页脚文案与全文检索索引。</p>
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

          <div>
            <button type="submit" class="btn btn-primary">保存站点设置</button>
          </div>
        </form>
      </TabsContent>

      <TabsContent v-if="isAdmin" value="roles" class="card settings-card">
        <h2 class="text-creative">成员角色管理</h2>
        <p class="field-hint" style="margin-bottom: 1rem;">
          已通过 OIDC 登录过博客的用户会自动出现在下方列表。平台全局管理员天然具备站长权限；当前登录账号禁止自降权。
        </p>

        <div class="studio-table-wrap">
          <table class="studio-table">
            <thead>
              <tr>
                <th>用户名称</th>
                <th>主页短链</th>
                <th>已发布文章</th>
                <th>直接站点角色</th>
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
                <td style="max-width: 220px;">
                  <select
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
</style>
