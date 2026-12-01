<script setup lang="ts">
import type { Author } from '@plateau/api/plateau/blog/profile/v1'
import type { Tag } from '@plateau/api/plateau/blog/tag/v1'

defineProps<{
  tags?: Tag[]
  owner?: Author
  licenseName?: string
  licenseUrl?: string
}>()
</script>

<template>
  <div class="post-footer-card">
    <section v-if="tags?.length" class="footer-section">
      <div class="title text-creative">话题标签</div>
      <div class="content tag-row">
        <NuxtLink
          v-for="tag in tags"
          :key="tag.tagId || tag.slug"
          :to="`/tags/${tag.slug}`"
          class="pill-badge"
        >
          #{{ tag.displayName }}
        </NuxtLink>
      </div>
    </section>

    <section v-if="owner?.slug" class="footer-section">
      <NuxtLink :to="`/authors/${owner.slug}`" class="author-row">
        <img
          v-if="owner.avatarUri"
          :src="owner.avatarUri"
          :alt="owner.displayName || ''"
          class="author-avatar round-cobblestone"
        >
        <div v-else class="author-avatar author-placeholder round-cobblestone">
          {{ (owner.displayName || 'A').slice(0, 1).toUpperCase() }}
        </div>
        <div class="author-info">
          <div class="author-name text-creative">{{ owner.displayName }}</div>
          <div v-if="owner.bio" class="author-bio">{{ owner.bio }}</div>
        </div>
        <BlogIcon name="tabler:chevron-right" class="author-arrow" />
      </NuxtLink>
    </section>

    <section class="footer-section">
      <div class="title text-creative">许可协议</div>
      <div class="content">
        <p>
          本文默认采用
          <a
            :href="licenseUrl || 'https://creativecommons.org/licenses/by-nc-sa/4.0/deed.zh-hans'"
            target="_blank"
            rel="noopener noreferrer"
            class="license-link"
          >
            {{ licenseName || 'CC BY-NC-SA 4.0' }}
          </a>
          许可协议发布，转载请注明出处。
        </p>
      </div>
    </section>
  </div>
</template>

<style scoped>
.post-footer-card {
  margin: 2rem 0.5rem;
  border: 1px solid var(--c-border);
  border-radius: 1rem;
  background-color: var(--c-bg-2);
}

.footer-section {
  padding: 1rem 1.15rem;
}

.footer-section + .footer-section {
  border-top: 1px solid var(--c-border);
}

.title {
  font-weight: 700;
  color: var(--c-text);
}

.content {
  margin-top: 0.5em;
  font-size: 0.9rem;
  color: var(--c-text-2);
}

.tag-row {
  display: flex;
  flex-wrap: wrap;
  gap: 0.45rem;
}

.author-row {
  display: flex;
  align-items: center;
  gap: 0.85rem;
}

.author-row:hover .author-name {
  color: var(--c-primary);
}

.author-avatar {
  flex-shrink: 0;
  width: 2.75rem;
  height: 2.75rem;
  object-fit: cover;
  box-shadow: var(--box-shadow-1);
}

.author-placeholder {
  display: grid;
  place-items: center;
  background: linear-gradient(135deg, var(--c-primary), var(--c-accent));
  font-weight: 700;
  color: #fff;
}

.author-info {
  flex: 1;
  min-width: 0;
}

.author-name {
  font-size: 0.98rem;
  color: var(--c-text);
  transition: color 0.16s;
}

.author-bio {
  margin-top: 0.12rem;
  font-size: 0.82rem;
  color: var(--c-text-2);
}

.author-arrow {
  color: var(--c-text-3);
}

.license-link {
  color: var(--c-primary);
  text-decoration: underline;
  text-underline-offset: 0.2em;
}
</style>
