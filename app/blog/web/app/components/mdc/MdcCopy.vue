<script setup lang="ts">
const props = withDefaults(defineProps<{
  prompt?: string | boolean
  code?: string
  text?: string
  inline?: boolean
}>(), {
  prompt: '$',
  code: '',
  text: '',
  inline: false,
})

const slots = useSlots()
const initialCode = computed(() => props.code || props.text || '')
const showPrompt = computed(() => props.prompt !== false && props.prompt !== true && String(props.prompt).length > 0)

const codeEl = ref<HTMLElement | null>(null)
const showUndo = ref(false)
const copied = ref(false)

function readCurrentText(): string {
  return codeEl.value?.textContent?.trim() || initialCode.value
}

async function copyText() {
  if (!import.meta.client) return
  const val = readCurrentText()
  if (!val) return
  await navigator.clipboard.writeText(val)
  copied.value = true
  setTimeout(() => {
    copied.value = false
  }, 1500)
}

function undoEdit() {
  if (!codeEl.value) return
  codeEl.value.textContent = initialCode.value
  showUndo.value = false
}

function preventLineBreak(ev: InputEvent) {
  if (ev.data?.includes('\n') || ev.inputType === 'insertLineBreak') {
    ev.preventDefault()
  }
}

function handleInput() {
  if (!codeEl.value) return
  showUndo.value = (codeEl.value.textContent ?? '') !== initialCode.value
}
</script>

<template>
  <code v-if="inline || (!code && !text && slots.default)" class="mdc-copy-inline" role="button" tabindex="0" :title="copied ? '已复制' : '点击复制'" @click="copyText" @keydown.enter.prevent="copyText">
    <span ref="codeEl"><slot>{{ initialCode }}</slot></span>
    <span v-if="copied" class="copied-mark">✓</span>
  </code>

  <code v-else class="mdc-copy-box">
    <span v-if="showPrompt" class="prompt">{{ prompt }}</span>
    <span
      ref="codeEl"
      contenteditable="plaintext-only"
      class="code-body"
      spellcheck="false"
      @beforeinput="preventLineBreak"
      @input="handleInput"
      v-text="initialCode"
    />
    <button v-if="showUndo" type="button" class="copy-op" aria-label="恢复原始内容" title="恢复原始内容" @click="undoEdit">
      <BlogIcon name="tabler:arrow-back-up" />
    </button>
    <button type="button" class="copy-op" aria-label="复制" :title="copied ? '已复制' : '复制'" @click="copyText">
      <BlogIcon :name="copied ? 'tabler:check' : 'tabler:copy'" />
    </button>
  </code>
</template>

<style scoped>
.mdc-copy-inline {
  cursor: pointer;
}

.copied-mark {
  margin-inline-start: 0.25em;
  color: var(--c-primary);
}

.mdc-copy-box {
  contain: paint;
  display: flex;
  align-items: center;
  overflow: auto;
  margin: 0.45rem 0;
  border: 1px solid var(--c-border);
  border-radius: 0.4rem;
  background-color: var(--ld-bg-card);
  font-size: 0.82rem;
  line-height: 2.35;
  transition: border-color 0.2s;
}

.mdc-copy-box:focus-within {
  border-color: var(--c-primary);
  outline: 0.18em solid var(--c-primary-soft);
}

.mdc-copy-box:focus-within .prompt {
  border-inline-end-color: var(--c-primary);
  background-color: var(--c-primary-soft);
  color: var(--c-primary);
}

.prompt {
  flex-shrink: 0;
  padding: 0 0.85em;
  border-inline-end: 1px solid var(--c-border);
  background-color: var(--c-bg-2);
  color: var(--c-text-2);
  user-select: none;
  transition: all 0.2s;
}

.code-body {
  flex-grow: 1;
  min-width: 0;
  overflow-x: auto;
  padding: 0 0.9em;
  outline: none;
  white-space: nowrap;
  scrollbar-width: thin;
}

.copy-op {
  flex-shrink: 0;
  display: grid;
  place-items: center;
  padding: 0.45em 0.65em;
  color: var(--c-text-2);
  transition: color 0.18s;
}

.copy-op:hover {
  color: var(--c-primary);
}
</style>
