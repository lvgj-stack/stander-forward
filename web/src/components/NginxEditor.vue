<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { basicSetup } from 'codemirror'
import { Compartment, EditorState } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import { HighlightStyle, StreamLanguage, syntaxHighlighting } from '@codemirror/language'
import { nginx } from '@codemirror/legacy-modes/mode/nginx'
import { tags } from '@lezer/highlight'

const props = defineProps<{ initial: string; readonly: boolean }>()
const emit = defineEmits<{ change: [content: string] }>()
const root = ref<HTMLElement>()
const lock = new Compartment()
const access = () => [EditorState.readOnly.of(props.readonly), EditorView.editable.of(!props.readonly)]
let view: EditorView | undefined

function jump(host: string) {
  if (!view) return false
  const text = view.state.doc.toString()
  for (const match of text.matchAll(/(?:^|[;{}])\s*server_name\s+([^;#{}]+);/gm)) {
    if (!match[1]!.split(/\s+/).includes(host)) continue
    const pos = match.index + match[0].indexOf(host, match[0].indexOf('server_name') + 11)
    view.dispatch({
      selection: { anchor: pos, head: pos + host.length },
      effects: EditorView.scrollIntoView(pos, { y: 'start', yMargin: 86 }),
    })
    return true
  }
  return false
}
defineExpose({ jump })

onMounted(() => {
  // Each selected file gets an independent editor and undo stack.
  view = new EditorView({
    doc: props.initial,
    parent: root.value,
    extensions: [
      basicSetup, StreamLanguage.define(nginx), lock.of(access()),
      EditorView.contentAttributes.of({ 'aria-label': 'Nginx 配置原文', spellcheck: 'false' }),
      EditorView.updateListener.of((u) => {
        if (!u.docChanged) return
        const text = u.state.doc.toString()
        emit('change', props.initial.includes('\r\n') ? text.replaceAll('\n', '\r\n') : text)
      }),
      syntaxHighlighting(HighlightStyle.define([
        { tag: tags.controlKeyword, color: 'var(--line-tls)', fontWeight: '600' },
        { tag: tags.keyword, color: 'var(--signal-text)' },
        { tag: tags.comment, color: 'var(--text-3)' },
        { tag: [tags.string, tags.number], color: 'var(--line-tcp)' },
      ])),
    ],
  })
})
watch(() => props.readonly, () => view?.dispatch({ effects: lock.reconfigure(access()) }))
onBeforeUnmount(() => view?.destroy())
</script>

<template>
  <div ref="root" class="source" />
</template>

<style scoped>
.source :deep(.cm-editor) { height: clamp(340px, 55vh, 780px); color: var(--text-1); }
.source :deep(.cm-editor.cm-focused) { outline: none; }
.source :deep(.cm-scroller) { font: 13px/1.8 var(--font-mono); }
.source :deep(.cm-gutters) { background: var(--surface-2); border-color: var(--line); color: var(--text-3); }
.source :deep(.cm-line) { padding-inline: 12px; }
.source :deep(.cm-activeLine), .source :deep(.cm-activeLineGutter) { background: var(--signal-soft); }
.source :deep(.cm-cursor) { border-left-color: var(--text-1); }
.source :deep(.cm-editor .cm-selectionBackground) { background: color-mix(in srgb, var(--line-tls) 26%, transparent); }
.source :deep(.cm-panels) { color: var(--text-1); background: var(--surface-2); }
</style>
