<script setup lang="ts">
import { markdown } from '@codemirror/lang-markdown'
import { languages } from '@codemirror/language-data'
import { EditorState } from '@codemirror/state'
import { EditorView, placeholder as cmPlaceholder } from '@codemirror/view'
import { basicSetup } from 'codemirror'
import { useAttachmentUpload } from '~/composables/useAttachmentUpload'
import { resolveBlogApiError } from '~/utils/errors'
import { formatAttachmentSnippet } from '~/utils/markdown'

const props = withDefaults(defineProps<{
  modelValue?: string
  placeholder?: string
  enableFileUpload?: boolean
}>(), {
  modelValue: '',
  placeholder: '使用 Markdown 与 MDC 扩展语法开始写作（支持直接粘贴或拖入图片、音视频与文件）…',
  enableFileUpload: true,
})

const emit = defineEmits<{
  'update:modelValue': [value: string]
  'upload-error': [message: string]
  'upload-success': [count: number]
}>()

const { uploadFiles, uploading, uploadProgressText } = useAttachmentUpload()

const hostRef = ref<HTMLElement | null>(null)
const dragOver = ref(false)
let view: EditorView | null = null
let applyingExternal = false

async function handleEditorFiles(files: FileList | File[], insertPos?: number) {
  const list = Array.from(files)
  if (!props.enableFileUpload || !list.length || !view) return

  const pos = insertPos ?? view.state.selection.main.from
  const marker = `\n<!-- 正在上传 ${list.map(f => f.name).join(', ')} … -->\n`
  view.dispatch({
    changes: { from: pos, to: pos, insert: marker },
  })

  try {
    const uploaded = await uploadFiles(list)
    const snippets = uploaded.map(att => formatAttachmentSnippet(att)).filter(Boolean).join('\n')
    const docNow = view.state.doc.toString()
    const markerIdx = docNow.indexOf(marker)
    if (markerIdx >= 0) {
      view.dispatch({
        changes: { from: markerIdx, to: markerIdx + marker.length, insert: snippets },
      })
    } else {
      insertSnippet(snippets)
    }
    emit('upload-success', uploaded.length)
  } catch (err) {
    const docNow = view.state.doc.toString()
    const markerIdx = docNow.indexOf(marker)
    if (markerIdx >= 0) {
      view.dispatch({
        changes: { from: markerIdx, to: markerIdx + marker.length, insert: '' },
      })
    }
    emit('upload-error', resolveBlogApiError(err).message)
  }
}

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

  const uploadHandlers = EditorView.domEventHandlers({
    dragover(event) {
      if (props.enableFileUpload && event.dataTransfer?.types?.includes('Files')) {
        dragOver.value = true
      }
      return false
    },
    dragleave() {
      dragOver.value = false
      return false
    },
    drop(event, cmView) {
      dragOver.value = false
      const files = event.dataTransfer?.files
      if (!props.enableFileUpload || !files?.length) return false
      event.preventDefault()
      const dropPos = cmView.posAtCoords({ x: event.clientX, y: event.clientY }) ?? cmView.state.selection.main.from
      void handleEditorFiles(files, dropPos)
      return true
    },
    paste(event) {
      const files = event.clipboardData?.files
      if (!props.enableFileUpload || !files?.length) return false
      event.preventDefault()
      void handleEditorFiles(files)
      return true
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
      uploadHandlers,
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
  <div class="cm-editor-wrapper" :class="{ 'is-dragover': dragOver }">
    <div v-if="uploading" class="cm-upload-badge">
      <BlogIcon name="tabler:loader-2" />
      <span>{{ uploadProgressText || '正在直传附件至对象存储…' }}</span>
    </div>
    <div ref="hostRef" class="cm-editor-host" />
  </div>
</template>

<style scoped>
.cm-editor-wrapper {
  position: relative;
  height: 100%;
}

.cm-editor-wrapper.is-dragover .cm-editor-host {
  border-color: var(--c-primary);
  box-shadow: 0 0 0 3px var(--c-primary-soft);
}

.cm-upload-badge {
  position: absolute;
  top: 0.65rem;
  inset-inline-end: 0.85rem;
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.25rem 0.65rem;
  border: 1px solid var(--c-primary);
  border-radius: 999px;
  background-color: var(--ld-bg-blur);
  backdrop-filter: blur(8px);
  font-size: 0.76rem;
  color: var(--c-primary);
  z-index: 10;
}

.cm-editor-host {
  height: 100%;
  min-height: 540px;
  overflow: hidden;
  border: 1px solid var(--c-border);
  border-radius: 0.75rem;
  background-color: var(--ld-bg-card);
  transition: border-color 0.18s, box-shadow 0.18s;
}
</style>
