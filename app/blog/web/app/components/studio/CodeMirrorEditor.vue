<script setup lang="ts">
import { markdown } from '@codemirror/lang-markdown'
import { languages } from '@codemirror/language-data'
import { EditorState } from '@codemirror/state'
import { EditorView, placeholder as cmPlaceholder } from '@codemirror/view'
import { basicSetup } from 'codemirror'

const props = withDefaults(defineProps<{
  modelValue?: string
  placeholder?: string
}>(), {
  modelValue: '',
  placeholder: '使用 Markdown 与 MDC 扩展语法开始写作…',
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
}>()

const hostRef = ref<HTMLElement | null>(null)
let view: EditorView | null = null
let applyingExternal = false

onMounted(() => {
  if (!hostRef.value) return
  const customTheme = EditorView.theme({
    '&': {
      height: '100%',
      fontSize: '0.92rem',
      backgroundColor: 'var(--ld-bg-card)',
      color: 'var(--c-text-1)',
    },
    '.cm-scroller': {
      fontFamily: 'var(--font-monospace)',
      lineHeight: '1.68',
      padding: '0.6rem 0',
    },
    '.cm-gutters': {
      backgroundColor: 'var(--c-bg-1)',
      color: 'var(--c-text-3)',
      borderRight: '1px solid var(--c-border)',
    },
    '.cm-activeLine': {
      backgroundColor: 'var(--c-bg-soft)',
    },
    '.cm-activeLineGutter': {
      backgroundColor: 'var(--c-bg-soft)',
    },
    '&.cm-focused': {
      outline: 'none',
    },
  })

  const state = EditorState.create({
    doc: props.modelValue,
    extensions: [
      basicSetup,
      EditorView.lineWrapping,
      markdown({ codeLanguages: languages }),
      cmPlaceholder(props.placeholder),
      customTheme,
      EditorView.updateListener.of((update) => {
        if (update.docChanged && !applyingExternal) {
          emit('update:modelValue', update.state.doc.toString())
        }
      }),
    ],
  })

  view = new EditorView({
    state,
    parent: hostRef.value,
  })
})

watch(
  () => props.modelValue,
  (next) => {
    if (!view) return
    const current = view.state.doc.toString()
    if (next === current) return
    applyingExternal = true
    view.dispatch({
      changes: { from: 0, to: current.length, insert: next },
    })
    applyingExternal = false
  },
)

onBeforeUnmount(() => {
  view?.destroy()
  view = null
})

function insertSnippet(snippet: string) {
  if (!view) {
    emit('update:modelValue', `${props.modelValue}\n${snippet}`)
    return
  }
  const range = view.state.selection.main
  view.dispatch({
    changes: { from: range.from, to: range.to, insert: snippet },
    selection: { anchor: range.from + snippet.length },
  })
  view.focus()
}

defineExpose({
  insertSnippet,
})
</script>

<template>
  <div ref="hostRef" class="cm-editor-host" />
</template>

<style scoped>
.cm-editor-host {
  height: 100%;
  min-height: 540px;
  overflow: hidden;
  border: 1px solid var(--c-border);
  border-radius: 0.75rem;
  background-color: var(--ld-bg-card);
}
</style>
