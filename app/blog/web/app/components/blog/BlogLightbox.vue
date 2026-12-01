<script setup lang="ts">
const { lightbox, closeLightbox } = useBlogLayoutState()

function onKeydown(ev: KeyboardEvent) {
  if (ev.key === 'Escape' && lightbox.value) {
    closeLightbox()
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <Teleport to="body">
    <Transition name="lightbox-fade">
      <div
        v-if="lightbox"
        class="blog-lightbox"
        role="dialog"
        aria-modal="true"
        aria-label="图片预览"
        @click="closeLightbox"
      >
        <img
          :src="lightbox.src"
          :alt="lightbox.caption || ''"
          class="lightbox-image"
          @click.stop
        >
        <span v-if="lightbox.caption" class="lightbox-caption" @click.stop>
          {{ lightbox.caption }}
        </span>
        <button
          type="button"
          class="lightbox-close"
          aria-label="关闭大图预览"
          @click="closeLightbox"
        >
          <BlogIcon name="tabler:x" />
        </button>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.blog-lightbox {
  position: fixed;
  inset: 0;
  display: grid;
  place-items: center;
  padding: 2rem;
  background-color: rgb(0 0 0 / 78%);
  backdrop-filter: blur(8px);
  cursor: zoom-out;
  z-index: 900;
}

.lightbox-image {
  max-width: min(92vw, 1400px);
  max-height: 84dvh;
  border-radius: 0.6rem;
  box-shadow: 0 1rem 3rem rgb(0 0 0 / 45%);
  object-fit: contain;
  cursor: default;
}

.lightbox-caption {
  position: fixed;
  bottom: max(1.5rem, 4vh);
  max-width: min(42rem, 86vw);
  padding: 0.4rem 0.95rem;
  border: 1px solid rgb(255 255 255 / 18%);
  border-radius: 999px;
  background-color: rgb(0 0 0 / 62%);
  backdrop-filter: blur(8px);
  font-size: 0.84rem;
  color: #fff;
  text-align: center;
}

.lightbox-close {
  position: fixed;
  top: 1.25rem;
  inset-inline-end: 1.25rem;
  display: grid;
  place-items: center;
  width: 2.4rem;
  height: 2.4rem;
  border-radius: 50%;
  background-color: rgb(0 0 0 / 55%);
  font-size: 1.2rem;
  color: #fff;
  transition: background-color 0.18s;
}

.lightbox-close:hover {
  background-color: rgb(255 255 255 / 20%);
}

.lightbox-fade-enter-active,
.lightbox-fade-leave-active {
  transition: opacity 0.18s ease;
}

.lightbox-fade-enter-from,
.lightbox-fade-leave-to {
  opacity: 0;
}
</style>
