<script setup lang="ts">
definePageMeta({
  layout: 'studio',
})

const route = useRoute()
const pageId = computed(() => String(route.params.id || ''))
const { isAdmin } = useBlogSession()

useSeoMeta({
  title: '编辑独立页面 | 创作工作台',
})
</script>

<template>
  <div v-if="!isAdmin" class="card" style="padding: 2rem; text-align: center;">
    <p class="text-muted">仅站点管理员可编辑独立页面。</p>
    <NuxtLink to="/studio" class="btn btn-primary" style="margin-top: 0.75rem;">返回创作台</NuxtLink>
  </div>
  <StudioPageEditor v-else :page-id="pageId" />
</template>
