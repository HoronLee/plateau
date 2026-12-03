<script setup lang="ts">
import type { Profile, SocialLink } from '@plateau/api/plateau/blog/profile/v1'
import { ProfileUpdateFields } from '@plateau/api/plateau/blog/profile/v1/profile.crud'
import { buildUpdatePatch } from '@servora/plateau-utils/crud'
import { resolveBlogApiError } from '~/utils/errors'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '个人画像 | 创作工作台',
})

const api = useBlogApi()
const { isAuthenticated, fetchSession, loginHref } = useBlogSession()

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

async function loadProfile() {
  if (!isAuthenticated.value) return
  try {
    const prof = await api.profile.GetMyProfile({})
    syncProfileForm(prof)
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

onMounted(() => {
  loadProfile()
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
</script>

<template>
  <div v-if="!isAuthenticated" class="card" style="max-width: 520px; margin: 3rem auto; padding: 2.5rem; text-align: center;">
    <h1 class="text-creative">请先登录</h1>
    <p class="text-muted" style="margin: 0.5rem 0 1rem;">登录后可自定义个人博客昵称、头像与公开简介。</p>
    <a :href="loginHref('/studio/profile')" class="btn btn-primary">OIDC 登录</a>
  </div>

  <div v-else class="profile-page">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <div class="card profile-card">
      <h1 class="text-creative">个人博客画像</h1>
      <p class="field-hint" style="margin-bottom: 1.2rem;">
        留空笔名或头像覆盖字段时，自动回退展示 Plateau Account Center OIDC 资料（当前上游默认名称：{{ myProfile?.oidcProfile?.nickname || myProfile?.oidcProfile?.name || myProfile?.oidcProfile?.preferredUsername || '未设置' }}）。
      </p>

      <form class="profile-form" @submit.prevent="saveProfile">
        <div class="form-grid-2">
          <div class="field-group">
            <label class="field-label">公开短链（Slug）</label>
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
    </div>
  </div>
</template>

<style scoped>
.profile-page {
  display: grid;
  gap: 1rem;
  max-width: 860px;
  margin-inline: auto;
}

.profile-card {
  padding: 1.5rem;
}

.profile-card h1 {
  font-size: 1.25rem;
  color: var(--c-text);
  margin-bottom: 0.25rem;
}

.profile-form {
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

.social-header {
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
