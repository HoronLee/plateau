<script setup lang="ts">
import type { Category } from '@plateau/api/plateau/blog/category/v1'
import { CategoryFields, CategoryUpdateFields } from '@plateau/api/plateau/blog/category/v1/category.crud'
import type { Tag } from '@plateau/api/plateau/blog/tag/v1'
import { TagFields, TagUpdateFields } from '@plateau/api/plateau/blog/tag/v1/tag.crud'
import { buildOrderBy, buildUpdatePatch } from '@servora/plateau-utils/crud'
import { resolveBlogApiError } from '~/utils/errors'

definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '分类与标签 | 创作工作台',
})

const api = useBlogApi()
const { isAdmin, canWrite } = useBlogSession()

const categories = ref<Category[]>([])
const tags = ref<Tag[]>([])
const feedback = ref<{ type: 'error' | 'success'; text: string } | null>(null)

const catForm = reactive({
  editingName: '',
  etag: '',
  displayName: '',
  slug: '',
  description: '',
  sortOrder: 0,
})
const catInitial = ref<{ displayName: string; slug: string; description: string; sortOrder: number } | null>(null)

const tagForm = reactive({
  editingName: '',
  etag: '',
  displayName: '',
  slug: '',
})
const tagInitial = ref<{ displayName: string; slug: string } | null>(null)

async function loadAll() {
  if (!canWrite.value) return
  const [catRes, tagRes] = await Promise.all([
    api.category.ListCategories({
      pageSize: 100,
      orderBy: buildOrderBy(CategoryFields, [
        { field: CategoryFields.sortOrder },
        { field: CategoryFields.displayName },
      ]),
    }),
    api.tag.ListTags({
      pageSize: 100,
      orderBy: buildOrderBy(TagFields, [{ field: TagFields.displayName }]),
    }),
  ])
  categories.value = catRes.categories ?? []
  tags.value = tagRes.tags ?? []
}

onMounted(() => {
  loadAll().catch((err) => {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  })
})

function resetCatForm() {
  catForm.editingName = ''
  catForm.etag = ''
  catForm.displayName = ''
  catForm.slug = ''
  catForm.description = ''
  catForm.sortOrder = 0
  catInitial.value = null
}

function editCategory(cat: Category) {
  catForm.editingName = cat.name || ''
  catForm.etag = cat.etag || ''
  catForm.displayName = cat.displayName || ''
  catForm.slug = cat.slug || ''
  catForm.description = cat.description || ''
  catForm.sortOrder = cat.sortOrder ?? 0
  catInitial.value = {
    displayName: catForm.displayName.trim(),
    slug: catForm.slug.trim(),
    description: catForm.description.trim(),
    sortOrder: Number(catForm.sortOrder) || 0,
  }
}

async function submitCategory() {
  if (!catForm.displayName.trim()) return
  try {
    if (!catForm.editingName) {
      await api.category.CreateCategory({
        category: {
          displayName: catForm.displayName.trim(),
          slug: catForm.slug.trim() || undefined,
          description: catForm.description.trim() || undefined,
          sortOrder: Number(catForm.sortOrder) || 0,
        },
      })
      feedback.value = { type: 'success', text: '分类已创建。' }
    } else {
      const current = {
        displayName: catForm.displayName.trim(),
        slug: catForm.slug.trim(),
        description: catForm.description.trim(),
        sortOrder: Number(catForm.sortOrder) || 0,
      }
      const patch = buildUpdatePatch(
        CategoryUpdateFields,
        catInitial.value ?? {},
        current,
        { clearableFields: ['description'] },
      )
      if (!patch.hasChanges) {
        feedback.value = { type: 'success', text: '分类未发生变化。' }
        resetCatForm()
        return
      }
      await api.category.UpdateCategory({
        category: {
          name: catForm.editingName,
          etag: catForm.etag,
          ...patch.body,
        },
        updateMask: patch.updateMask,
      })
      feedback.value = { type: 'success', text: '分类已更新。' }
    }
    resetCatForm()
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function removeCategory(cat: Category) {
  if (!cat.name) return
  try {
    await api.category.DeleteCategory({ name: cat.name, etag: cat.etag })
    feedback.value = { type: 'success', text: `分类「${cat.displayName}」已删除。` }
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

function resetTagForm() {
  tagForm.editingName = ''
  tagForm.etag = ''
  tagForm.displayName = ''
  tagForm.slug = ''
  tagInitial.value = null
}

function editTag(tag: Tag) {
  tagForm.editingName = tag.name || ''
  tagForm.etag = tag.etag || ''
  tagForm.displayName = tag.displayName || ''
  tagForm.slug = tag.slug || ''
  tagInitial.value = {
    displayName: tagForm.displayName.trim(),
    slug: tagForm.slug.trim(),
  }
}

async function submitTag() {
  if (!tagForm.displayName.trim()) return
  try {
    if (!tagForm.editingName) {
      await api.tag.CreateTag({
        tag: {
          displayName: tagForm.displayName.trim(),
          slug: tagForm.slug.trim() || undefined,
        },
      })
      feedback.value = { type: 'success', text: '标签已创建。' }
    } else {
      const current = {
        displayName: tagForm.displayName.trim(),
        slug: tagForm.slug.trim(),
      }
      const patch = buildUpdatePatch(TagUpdateFields, tagInitial.value ?? {}, current)
      if (!patch.hasChanges) {
        feedback.value = { type: 'success', text: '标签未发生变化。' }
        resetTagForm()
        return
      }
      await api.tag.UpdateTag({
        tag: {
          name: tagForm.editingName,
          etag: tagForm.etag,
          ...patch.body,
        },
        updateMask: patch.updateMask,
      })
      feedback.value = { type: 'success', text: '标签已更新。' }
    }
    resetTagForm()
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}

async function removeTag(tag: Tag) {
  if (!tag.name) return
  try {
    await api.tag.DeleteTag({ name: tag.name, etag: tag.etag })
    feedback.value = { type: 'success', text: `标签「${tag.displayName}」已删除。` }
    await loadAll()
  } catch (err) {
    feedback.value = { type: 'error', text: resolveBlogApiError(err).message }
  }
}
</script>

<template>
  <div v-if="!canWrite" class="card" style="padding: 2rem; text-align: center;">
    <p class="text-muted">需要创作者或站长权限。</p>
  </div>

  <div v-else class="tax-workspace">
    <div v-if="feedback" class="studio-banner" :class="`is-${feedback.type}`">
      <span>{{ feedback.text }}</span>
      <button type="button" class="btn btn-ghost btn-sm" @click="feedback = null">关闭</button>
    </div>

    <div class="tax-columns">
      <section class="tax-panel card">
        <h2 class="text-creative">分类专栏管理</h2>
        <p class="field-hint" style="margin-bottom: 1rem;">
          {{ isAdmin ? '站长可新增、排序、修改或删除未关联文章的分类。' : '创作者可查阅全站分类，分类结构维护由站长管理。' }}
        </p>

        <form v-if="isAdmin" class="tax-form" @submit.prevent="submitCategory">
          <div class="tax-form-row">
            <input v-model="catForm.displayName" type="text" class="field-input" placeholder="分类名称（必填）" required>
            <input v-model="catForm.slug" type="text" class="field-input" placeholder="短链 slug（可选）">
            <input v-model.number="catForm.sortOrder" type="number" class="field-input" style="max-width: 110px;" placeholder="排序">
          </div>
          <input v-model="catForm.description" type="text" class="field-input" placeholder="分类简介（可选）">
          <div style="display: flex; gap: 0.45rem;">
            <button type="submit" class="btn btn-primary btn-sm">{{ catForm.editingName ? '保存分类修改' : '新增分类' }}</button>
            <button v-if="catForm.editingName" type="button" class="btn btn-sm" @click="resetCatForm">取消编辑</button>
          </div>
        </form>

        <div class="studio-table-wrap" style="margin-top: 1rem;">
          <table class="studio-table">
            <thead>
              <tr>
                <th>名称</th>
                <th>Slug</th>
                <th>排序</th>
                <th>文章数</th>
                <th v-if="isAdmin" style="text-align: right;">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="cat in categories" :key="cat.categoryId">
                <td style="font-weight: 600;">{{ cat.displayName }}</td>
                <td class="text-muted">{{ cat.slug }}</td>
                <td>{{ cat.sortOrder ?? 0 }}</td>
                <td>{{ cat.postCount ?? '0' }}</td>
                <td v-if="isAdmin" style="text-align: right;">
                  <button type="button" class="btn btn-sm" style="margin-right: 0.35rem;" @click="editCategory(cat)">编辑</button>
                  <button type="button" class="btn btn-danger btn-sm" @click="removeCategory(cat)">删除</button>
                </td>
              </tr>
              <tr v-if="!categories.length">
                <td :colspan="isAdmin ? 5 : 4" class="text-muted" style="text-align: center; padding: 1.5rem;">暂无分类</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section class="tax-panel card">
        <h2 class="text-creative">话题标签管理</h2>
        <p class="field-hint" style="margin-bottom: 1rem;">
          所有创作者均可自由新增标签；标签重命名与清理归站长管理。
        </p>

        <form v-if="!tagForm.editingName || isAdmin" class="tax-form" @submit.prevent="submitTag">
          <div class="tax-form-row">
            <input v-model="tagForm.displayName" type="text" class="field-input" placeholder="标签名称（必填）" required>
            <input v-model="tagForm.slug" type="text" class="field-input" placeholder="短链 slug（可选）">
          </div>
          <div style="display: flex; gap: 0.45rem;">
            <button type="submit" class="btn btn-primary btn-sm">{{ tagForm.editingName ? '保存标签修改' : '新增标签' }}</button>
            <button v-if="tagForm.editingName" type="button" class="btn btn-sm" @click="resetTagForm">取消编辑</button>
          </div>
        </form>

        <div class="studio-table-wrap" style="margin-top: 1rem;">
          <table class="studio-table">
            <thead>
              <tr>
                <th>标签</th>
                <th>Slug</th>
                <th>文章数</th>
                <th v-if="isAdmin" style="text-align: right;">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="tag in tags" :key="tag.tagId">
                <td style="font-weight: 600;">#{{ tag.displayName }}</td>
                <td class="text-muted">{{ tag.slug }}</td>
                <td>{{ tag.postCount ?? '0' }}</td>
                <td v-if="isAdmin" style="text-align: right;">
                  <button type="button" class="btn btn-sm" style="margin-right: 0.35rem;" @click="editTag(tag)">编辑</button>
                  <button type="button" class="btn btn-danger btn-sm" @click="removeTag(tag)">删除</button>
                </td>
              </tr>
              <tr v-if="!tags.length">
                <td :colspan="isAdmin ? 4 : 3" class="text-muted" style="text-align: center; padding: 1.5rem;">暂无标签</td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.tax-workspace {
  display: grid;
  gap: 1rem;
}

.tax-columns {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1.15rem;
  align-items: start;
}

@media (max-width: 960px) {
  .tax-columns {
    grid-template-columns: 1fr;
  }
}

.tax-panel {
  padding: 1.25rem;
}

.tax-panel h2 {
  font-size: 1.15rem;
  color: var(--c-text);
  margin-bottom: 0.25rem;
}

.tax-form {
  display: grid;
  gap: 0.6rem;
}

.tax-form-row {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.tax-form-row > .field-input {
  flex: 1;
  min-width: 140px;
}
</style>
