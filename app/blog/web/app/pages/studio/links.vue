<script setup lang="ts">
import type { FriendLink, LinkGroup } from '@plateau/api/plateau/blog/link/v1'
import {
  FriendLinkFields,
  FriendLinkUpdateFields,
  LinkGroupUpdateFields,
} from '@plateau/api/plateau/blog/link/v1/link.crud'
import { buildFilter, buildOrderBy, buildUpdatePatch } from '@servora/plateau-utils/crud'
import { DialogContent, DialogDescription, DialogOverlay, DialogPortal, DialogRoot, DialogTitle } from 'reka-ui'
import { resolveBlogApiError } from '~/utils/errors'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '友链管理 | 创作工作台',
})

const api = useBlogApi()
const { isAdmin } = useBlogSession()

const groups = ref<LinkGroup[]>([])
const links = ref<FriendLink[]>([])
const activeGroupName = ref('')
const loading = ref(false)
const saving = ref(false)
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)

// Group modal state
const groupModalOpen = ref(false)
const editingGroup = ref<LinkGroup | null>(null)
const groupForm = reactive({
  title: '',
  description: '',
  sortOrder: 0,
  randomInGroup: false,
})
const initialGroupSnapshot = ref<Record<string, unknown>>({})

// Link modal state
const linkModalOpen = ref(false)
const editingLink = ref<FriendLink | null>(null)
const linkForm = reactive({
  group: '',
  title: '',
  author: '',
  sitenick: '',
  siteUri: '',
  feedUri: '',
  avatarUri: '',
  iconUri: '',
  description: '',
  archsInput: '',
  establishedDate: '',
  comment: '',
  errorNote: '',
  sortOrder: 0,
})
const initialLinkSnapshot = ref<Record<string, unknown>>({})

async function loadAll() {
  if (!isAdmin.value) return
  loading.value = true
  try {
    const groupRes = await api.link.ListLinkGroups({ pageSize: 100 })
    groups.value = groupRes.linkGroups ?? []
    if (activeGroupName.value && !groups.value.some(g => g.name === activeGroupName.value)) {
      activeGroupName.value = ''
    }
    await loadLinks()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    loading.value = false
  }
}

async function loadLinks() {
  const filter = activeGroupName.value
    ? buildFilter(FriendLinkFields, {
        field: FriendLinkFields.group,
        operator: '=',
        value: activeGroupName.value,
      })
    : undefined
  const orderBy = buildOrderBy(FriendLinkFields, [
    { field: FriendLinkFields.sortOrder, direction: 'asc' },
  ])
  const res = await api.link.ListFriendLinks({
    pageSize: 100,
    filter,
    orderBy,
  })
  links.value = res.friendLinks ?? []
}

watch(isAdmin, () => {
  loadAll()
}, { immediate: true })

watch(activeGroupName, () => {
  if (isAdmin.value) loadLinks()
})

function openCreateGroup() {
  editingGroup.value = null
  groupForm.title = ''
  groupForm.description = ''
  groupForm.sortOrder = groups.value.length
  groupForm.randomInGroup = false
  groupModalOpen.value = true
}

function openEditGroup(group: LinkGroup) {
  editingGroup.value = group
  groupForm.title = group.title || ''
  groupForm.description = group.description || ''
  groupForm.sortOrder = group.sortOrder ?? 0
  groupForm.randomInGroup = Boolean(group.randomInGroup)
  initialGroupSnapshot.value = {
    title: groupForm.title,
    description: groupForm.description,
    sortOrder: groupForm.sortOrder,
    randomInGroup: groupForm.randomInGroup,
  }
  groupModalOpen.value = true
}

async function submitGroup() {
  if (!groupForm.title.trim()) {
    feedback.value = { type: 'error', text: '请填写分组名称。' }
    return
  }
  saving.value = true
  try {
    if (!editingGroup.value?.name) {
      await api.link.CreateLinkGroup({
        linkGroup: {
          title: groupForm.title.trim(),
          description: groupForm.description.trim() || undefined,
          sortOrder: Number(groupForm.sortOrder) || 0,
          randomInGroup: groupForm.randomInGroup,
        },
      })
      feedback.value = { type: 'success', text: '友链分组已创建。' }
    } else {
      const current = {
        title: groupForm.title.trim(),
        description: groupForm.description.trim(),
        sortOrder: Number(groupForm.sortOrder) || 0,
        randomInGroup: groupForm.randomInGroup,
      }
      const patch = buildUpdatePatch(
        LinkGroupUpdateFields,
        initialGroupSnapshot.value,
        current,
        { clearableFields: ['description'] },
      )
      if (patch.hasChanges) {
        await api.link.UpdateLinkGroup({
          linkGroup: {
            name: editingGroup.value.name,
            etag: editingGroup.value.etag,
            ...patch.body,
          },
          updateMask: patch.updateMask,
        })
      }
      feedback.value = { type: 'success', text: '友链分组已更新。' }
    }
    groupModalOpen.value = false
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    saving.value = false
  }
}

async function removeGroup(group: LinkGroup) {
  if (!group.name) return
  try {
    await api.link.DeleteLinkGroup({ name: group.name, etag: group.etag })
    feedback.value = { type: 'success', text: `分组「${group.title}」已删除。` }
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

function parseArchs(raw: string): string[] {
  return raw.split(/[,，]/).map(s => s.trim()).filter(Boolean)
}

function snapshotLinkForm() {
  return {
    group: linkForm.group,
    title: linkForm.title.trim(),
    author: linkForm.author.trim(),
    sitenick: linkForm.sitenick.trim(),
    siteUri: linkForm.siteUri.trim(),
    feedUri: linkForm.feedUri.trim(),
    avatarUri: linkForm.avatarUri.trim(),
    iconUri: linkForm.iconUri.trim(),
    description: linkForm.description.trim(),
    archs: parseArchs(linkForm.archsInput),
    establishedDate: linkForm.establishedDate.trim(),
    comment: linkForm.comment.trim(),
    errorNote: linkForm.errorNote.trim(),
    sortOrder: Number(linkForm.sortOrder) || 0,
  }
}

function openCreateLink() {
  if (!groups.value.length) {
    feedback.value = { type: 'error', text: '请先在左侧创建至少一个友链分组。' }
    return
  }
  editingLink.value = null
  linkForm.group = activeGroupName.value || groups.value[0]?.name || ''
  linkForm.title = ''
  linkForm.author = ''
  linkForm.sitenick = ''
  linkForm.siteUri = ''
  linkForm.feedUri = ''
  linkForm.avatarUri = ''
  linkForm.iconUri = ''
  linkForm.description = ''
  linkForm.archsInput = ''
  linkForm.establishedDate = ''
  linkForm.comment = ''
  linkForm.errorNote = ''
  linkForm.sortOrder = links.value.length
  linkModalOpen.value = true
}

function openEditLink(item: FriendLink) {
  editingLink.value = item
  linkForm.group = item.group || ''
  linkForm.title = item.title || ''
  linkForm.author = item.author || ''
  linkForm.sitenick = item.sitenick || ''
  linkForm.siteUri = item.siteUri || ''
  linkForm.feedUri = item.feedUri || ''
  linkForm.avatarUri = item.avatarUri || ''
  linkForm.iconUri = item.iconUri || ''
  linkForm.description = item.description || ''
  linkForm.archsInput = (item.archs ?? []).join(', ')
  linkForm.establishedDate = item.establishedDate || ''
  linkForm.comment = item.comment || ''
  linkForm.errorNote = item.errorNote || ''
  linkForm.sortOrder = item.sortOrder ?? 0
  initialLinkSnapshot.value = snapshotLinkForm()
  linkModalOpen.value = true
}

async function submitLink() {
  if (!linkForm.title.trim() || !linkForm.siteUri.trim() || !linkForm.group) {
    feedback.value = { type: 'error', text: '请完整填写所属分组、站点标题与站点链接。' }
    return
  }
  saving.value = true
  try {
    const current = snapshotLinkForm()
    if (!editingLink.value?.name) {
      await api.link.CreateFriendLink({
        friendLink: {
          group: current.group,
          title: current.title,
          author: current.author || undefined,
          sitenick: current.sitenick || undefined,
          siteUri: current.siteUri,
          feedUri: current.feedUri || undefined,
          avatarUri: current.avatarUri || undefined,
          iconUri: current.iconUri || undefined,
          description: current.description || undefined,
          archs: current.archs,
          establishedDate: current.establishedDate || undefined,
          comment: current.comment || undefined,
          errorNote: current.errorNote || undefined,
          sortOrder: current.sortOrder,
        },
      })
      feedback.value = { type: 'success', text: '友链名片已添加。' }
    } else {
      const patch = buildUpdatePatch(
        FriendLinkUpdateFields,
        initialLinkSnapshot.value,
        current,
        {
          clearableFields: [
            'author',
            'sitenick',
            'feedUri',
            'avatarUri',
            'iconUri',
            'description',
            'establishedDate',
            'comment',
            'errorNote',
          ],
        },
      )
      if (patch.hasChanges) {
        await api.link.UpdateFriendLink({
          friendLink: {
            name: editingLink.value.name,
            etag: editingLink.value.etag,
            ...patch.body,
          },
          updateMask: patch.updateMask,
        })
      }
      feedback.value = { type: 'success', text: '友链名片已更新。' }
    }
    linkModalOpen.value = false
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  } finally {
    saving.value = false
  }
}

async function removeLink(item: FriendLink) {
  if (!item.name) return
  try {
    await api.link.DeleteFriendLink({ name: item.name, etag: item.etag })
    feedback.value = { type: 'success', text: `友链「${item.title}」已移除。` }
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

function groupTitleByName(name?: string): string {
  return groups.value.find(g => g.name === name)?.title || '—'
}
</script>

<template>
  <div v-if="!isAdmin" class="card" style="padding: 2.5rem; text-align: center;">
    <p class="text-muted">友链属于全站公共资源，仅站点管理员可管理。</p>
    <NuxtLink to="/studio" class="btn btn-primary" style="margin-top: 0.75rem;">返回创作台</NuxtLink>
  </div>

  <div v-else class="links-studio">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <div class="links-grid">
      <section class="groups-panel card">
        <header class="panel-header">
          <h2 class="text-creative">友链分组</h2>
          <button type="button" class="btn btn-sm" @click="openCreateGroup">
            <BlogIcon name="tabler:plus" />
            <span>新增分组</span>
          </button>
        </header>

        <menu class="group-list">
          <li>
            <button
              type="button"
              class="group-row"
              :class="{ active: !activeGroupName }"
              @click="activeGroupName = ''"
            >
              <span>全部友链</span>
            </button>
          </li>
          <li v-for="g in groups" :key="g.linkGroupId" class="group-item-wrap">
            <button
              type="button"
              class="group-row"
              :class="{ active: activeGroupName === g.name }"
              @click="activeGroupName = g.name || ''"
            >
              <span>{{ g.title }}</span>
              <span class="pill-badge">{{ g.linkCount ?? '0' }}</span>
            </button>
            <div class="group-ops">
              <button type="button" class="btn btn-ghost btn-sm" title="编辑分组" @click="openEditGroup(g)">
                <BlogIcon name="tabler:edit" />
              </button>
              <button type="button" class="btn btn-ghost btn-sm" title="删除空分组" @click="removeGroup(g)">
                <BlogIcon name="tabler:trash" />
              </button>
            </div>
          </li>
        </menu>
      </section>

      <section class="cards-panel">
        <div class="studio-toolbar" style="margin-bottom: 0.85rem;">
          <div style="display: flex; align-items: center; gap: 0.6rem;">
            <h2 class="text-creative" style="font-size: 1.1rem;">友链名片列表</h2>
            <NuxtLink to="/links" target="_blank" class="btn btn-ghost btn-sm">
              <BlogIcon name="tabler:external-link" />
              <span>查看线上 /links</span>
            </NuxtLink>
          </div>
          <button type="button" class="btn btn-primary" @click="openCreateLink">
            <BlogIcon name="tabler:plus" />
            <span>添加友链</span>
          </button>
        </div>

        <div class="studio-table-wrap">
          <table class="studio-table">
            <thead>
              <tr>
                <th>站点与作者</th>
                <th>分组</th>
                <th>架构栈</th>
                <th>状态备注</th>
                <th style="text-align: right;">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-if="loading">
                <td colspan="5" style="text-align: center; padding: 2rem;" class="text-muted">正在加载友链…</td>
              </tr>
              <tr v-else-if="!links.length">
                <td colspan="5" style="text-align: center; padding: 2.5rem;" class="text-muted">当前分组下暂无友链条目。</td>
              </tr>
              <tr v-for="item in links" :key="item.friendLinkId">
                <td>
                  <div class="link-cell">
                    <img
                      v-if="item.avatarUri || item.iconUri"
                      :src="item.avatarUri || item.iconUri"
                      :alt="item.title || ''"
                      class="link-avatar round-cobblestone"
                    >
                    <div>
                      <div style="font-weight: 600;">{{ item.title }} <span v-if="item.author" class="text-muted">({{ item.author }})</span></div>
                      <a :href="item.siteUri" target="_blank" rel="noopener noreferrer" class="row-sub">{{ item.siteUri }}</a>
                    </div>
                  </div>
                </td>
                <td>{{ groupTitleByName(item.group) }}</td>
                <td>
                  <div style="display: flex; flex-wrap: wrap; gap: 0.25rem;">
                    <span v-for="arch in item.archs" :key="arch" class="pill-badge">{{ arch }}</span>
                  </div>
                </td>
                <td>
                  <span v-if="item.errorNote" class="status-badge status-archived">{{ item.errorNote }}</span>
                  <span v-else class="status-badge status-published">正常</span>
                </td>
                <td>
                  <div class="row-actions">
                    <button type="button" class="btn btn-sm" @click="openEditLink(item)">编辑</button>
                    <button type="button" class="btn btn-danger btn-sm" @click="removeLink(item)">删除</button>
                  </div>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>

    <!-- Group Dialog -->
    <DialogRoot v-model:open="groupModalOpen">
      <DialogPortal>
        <DialogOverlay class="reka-overlay" />
        <DialogContent class="reka-dialog">
          <DialogTitle class="text-creative" style="font-size: 1.1rem;">
            {{ editingGroup ? '编辑友链分组' : '新建友链分组' }}
          </DialogTitle>
          <DialogDescription class="field-hint" style="margin: 0.35rem 0 1rem;">
            分组标题将以镂空描边大字展示在 /links 页面。
          </DialogDescription>
          <div style="display: grid; gap: 0.85rem;">
            <div class="field-group">
              <label class="field-label">分组名称</label>
              <input v-model="groupForm.title" type="text" class="field-input" placeholder="如：野生博客 / 技术伙伴">
            </div>
            <div class="field-group">
              <label class="field-label">分组简介</label>
              <input v-model="groupForm.description" type="text" class="field-input" placeholder="可选副标题说明">
            </div>
            <div class="field-group">
              <label class="field-label">排序权重</label>
              <input v-model.number="groupForm.sortOrder" type="number" class="field-input">
            </div>
            <label style="display: flex; align-items: center; gap: 0.45rem; font-size: 0.86rem; cursor: pointer;">
              <input v-model="groupForm.randomInGroup" type="checkbox">
              <span>在公开页面开启组内随机洗牌（点击标题可重新洗牌）</span>
            </label>
            <div style="display: flex; justify-content: flex-end; gap: 0.5rem; margin-top: 0.35rem;">
              <button type="button" class="btn" @click="groupModalOpen = false">取消</button>
              <button type="button" class="btn btn-primary" :disabled="saving" @click="submitGroup">保存分组</button>
            </div>
          </div>
        </DialogContent>
      </DialogPortal>
    </DialogRoot>

    <!-- FriendLink Drawer -->
    <DialogRoot v-model:open="linkModalOpen">
      <DialogPortal>
        <DialogOverlay class="reka-overlay" />
        <DialogContent class="reka-drawer">
          <div style="display: flex; justify-content: space-between; align-items: center; margin-bottom: 0.5rem;">
            <DialogTitle class="text-creative" style="font-size: 1.1rem;">
              {{ editingLink ? '编辑友链名片' : '添加友链名片' }}
            </DialogTitle>
            <button type="button" class="btn btn-ghost btn-sm" @click="linkModalOpen = false">关闭</button>
          </div>
          <DialogDescription class="field-hint" style="margin-bottom: 0.9rem;">
            配置友链鹅卵石卡片与悬浮详情气泡中的站点信息。
          </DialogDescription>

          <div style="display: grid; gap: 0.8rem;">
            <div class="field-group">
              <label class="field-label">所属分组</label>
              <select v-model="linkForm.group" class="field-select">
                <option v-for="g in groups" :key="g.name" :value="g.name">{{ g.title }}</option>
              </select>
            </div>
            <div class="field-group">
              <label class="field-label">站点标题（必填）</label>
              <input v-model="linkForm.title" type="text" class="field-input" placeholder="纸鹿摸鱼处">
            </div>
            <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 0.65rem;">
              <div class="field-group">
                <label class="field-label">博主昵称</label>
                <input v-model="linkForm.author" type="text" class="field-input" placeholder="纸鹿">
              </div>
              <div class="field-group">
                <label class="field-label">站点简称（Sitenick）</label>
                <input v-model="linkForm.sitenick" type="text" class="field-input" placeholder="摸鱼处">
              </div>
            </div>
            <div class="field-group">
              <label class="field-label">站点地址（必填）</label>
              <input v-model="linkForm.siteUri" type="url" class="field-input" placeholder="https://example.com">
            </div>
            <div class="field-group">
              <label class="field-label">RSS / Atom 订阅地址</label>
              <input v-model="linkForm.feedUri" type="url" class="field-input" placeholder="https://example.com/atom.xml">
            </div>
            <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 0.65rem;">
              <div class="field-group">
                <label class="field-label">博主头像 URL</label>
                <input v-model="linkForm.avatarUri" type="url" class="field-input" placeholder="https://...">
              </div>
              <div class="field-group">
                <label class="field-label">站点图标 URL</label>
                <input v-model="linkForm.iconUri" type="url" class="field-input" placeholder="https://...">
              </div>
            </div>
            <div class="field-group">
              <label class="field-label">站点简介</label>
              <textarea v-model="linkForm.description" class="field-textarea" placeholder="一句话站点描述…" />
            </div>
            <div style="display: grid; grid-template-columns: 1fr 1fr; gap: 0.65rem;">
              <div class="field-group">
                <label class="field-label">架构标签（逗号分隔）</label>
                <input v-model="linkForm.archsInput" type="text" class="field-input" placeholder="Nuxt, Go, Vercel">
              </div>
              <div class="field-group">
                <label class="field-label">建站/收录日期</label>
                <input v-model="linkForm.establishedDate" type="text" class="field-input" placeholder="2026-01-01">
              </div>
            </div>
            <div class="field-group">
              <label class="field-label">站长寄语备注</label>
              <input v-model="linkForm.comment" type="text" class="field-input" placeholder="可选互访备注">
            </div>
            <div style="display: grid; grid-template-columns: 1fr 6rem; gap: 0.65rem;">
              <div class="field-group">
                <label class="field-label">失联异常提示（留空表示正常）</label>
                <input v-model="linkForm.errorNote" type="text" class="field-input" placeholder="如：域名解析暂停">
              </div>
              <div class="field-group">
                <label class="field-label">排序</label>
                <input v-model.number="linkForm.sortOrder" type="number" class="field-input">
              </div>
            </div>
            <div style="display: flex; justify-content: flex-end; gap: 0.5rem; margin-top: 0.5rem;">
              <button type="button" class="btn" @click="linkModalOpen = false">取消</button>
              <button type="button" class="btn btn-primary" :disabled="saving" @click="submitLink">保存友链</button>
            </div>
          </div>
        </DialogContent>
      </DialogPortal>
    </DialogRoot>
  </div>
</template>

<style scoped>
.links-studio {
  display: grid;
  gap: 1rem;
}

.links-grid {
  display: grid;
  grid-template-columns: 270px minmax(0, 1fr);
  align-items: start;
  gap: 1rem;
}

@media (max-width: 920px) {
  .links-grid {
    grid-template-columns: 1fr;
  }
}

.groups-panel {
  padding: 0.9rem;
}

.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 0.65rem;
}

.panel-header h2 {
  font-size: 1rem;
}

.group-list {
  display: grid;
  gap: 0.3rem;
}

.group-item-wrap {
  display: flex;
  align-items: center;
  gap: 0.2rem;
}

.group-row {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 0.45rem 0.65rem;
  border-radius: 0.5rem;
  font-size: 0.86rem;
  color: var(--c-text-2);
  text-align: left;
  transition: all 0.16s;
}

.group-row:hover,
.group-row.active {
  background-color: var(--c-primary-soft);
  font-weight: 600;
  color: var(--c-primary);
}

.group-ops {
  display: flex;
  opacity: 0.65;
}

.group-item-wrap:hover .group-ops {
  opacity: 1;
}

.studio-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
}

.link-cell {
  display: flex;
  align-items: center;
  gap: 0.6rem;
}

.link-avatar {
  flex-shrink: 0;
  width: 2.2rem;
  height: 2.2rem;
  object-fit: cover;
}

.row-sub {
  display: block;
  margin-top: 0.1rem;
  font-family: var(--font-monospace);
  font-size: 0.74rem;
  color: var(--c-text-3);
}

.row-sub:hover {
  color: var(--c-primary);
}

.row-actions {
  display: flex;
  justify-content: flex-end;
  gap: 0.35rem;
}
</style>
