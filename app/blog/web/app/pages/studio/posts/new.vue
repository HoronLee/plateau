<script setup lang="ts">
definePageMeta({
  layout: 'studio',
})

useSeoMeta({
  title: '新建文章 | 创作工作台',
})

const { canWrite } = useBlogSession()
</script>

<template>
  <div v-if="!canWrite" class="card" style="padding: 2rem; text-align: center;">
    <p class="text-muted">请使用具备创作权限的账号登录后新建文章。</p>
    <NuxtLink to="/studio" class="btn btn-primary" style="margin-top: 0.75rem;">返回创作台首页</NuxtLink>
  </div>
  <StudioPostEditor v-else />
</template>
