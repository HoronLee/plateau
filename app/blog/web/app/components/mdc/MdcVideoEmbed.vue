<script setup lang="ts">
const props = withDefaults(defineProps<{
  type?: 'raw' | 'bilibili' | 'bilibili-nano' | 'youtube' | 'douyin' | 'douyin-wide' | 'tiktok'
  id?: string
  src?: string
  autoplay?: boolean
  ratio?: string | number
  poster?: string
  width?: string
  height?: string
}>(), {
  type: 'raw',
  id: '',
  src: '',
  height: '80vh',
})

const computedRatio = computed(() => {
  if (props.ratio) return String(props.ratio)
  switch (props.type) {
    case 'raw':
      return undefined
    case 'douyin':
      return '27 / 56'
    case 'douyin-wide':
      return '1198 / 731'
    default:
      return '16 / 9'
  }
})

const resolvedSrc = computed(() => {
  const target = (props.id || props.src || '').trim()
  if (!target) return ''
  const auto = props.autoplay ? '1' : '0'
  switch (props.type) {
    case 'bilibili':
      return `https://player.bilibili.com/player.html?bvid=${encodeURIComponent(target)}&autoplay=${auto}`
    case 'bilibili-nano':
      return `https://www.bilibili.com/blackboard/newplayer.html?bvid=${encodeURIComponent(target)}&autoplay=${auto}`
    case 'youtube':
      return `https://www.youtube.com/embed/${encodeURIComponent(target)}?rel=0&disablekb=1&playsinline=1&autoplay=${auto}`
    case 'douyin':
    case 'douyin-wide':
      return `https://open.douyin.com/player/video?vid=${encodeURIComponent(target)}`
    case 'tiktok':
      return `https://www.tiktok.com/embed/v3/${encodeURIComponent(target)}`
    default:
      return /^(?:https?:\/\/|\/)/i.test(target) ? target : ''
  }
})
</script>

<template>
  <div
    v-if="resolvedSrc"
    class="mdc-video"
    :style="{
      aspectRatio: computedRatio,
      maxWidth: width,
      maxHeight: height,
    }"
  >
    <video
      v-if="type === 'raw'"
      :src="resolvedSrc"
      :poster="poster"
      controls
      preload="metadata"
    />
    <iframe
      v-else
      :src="resolvedSrc"
      scrolling="no"
      loading="lazy"
      allow="accelerometer; autoplay; clipboard-write; encrypted-media; fullscreen; gyroscope; picture-in-picture"
    />
  </div>
</template>

<style scoped>
.mdc-video {
  contain: paint;
  overflow: hidden;
  margin: 1.75rem auto;
  border-radius: 0.8rem;
  box-shadow: var(--box-shadow-2);
  background-color: var(--c-bg-2);
}

.mdc-video video,
.mdc-video iframe {
  display: block;
  width: 100%;
  height: 100%;
  border: none;
}
</style>
