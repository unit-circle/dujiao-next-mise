<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { EditorContent, Mark, useEditor, type JSONContent } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import Placeholder from '@tiptap/extension-placeholder'
import { Eye, Link2, Pencil, Unlink } from 'lucide-vue-next'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { displayNote, noteUrl, readNote, writeNote, type NoteSpan } from '../../../user/src/utils/deliveryNote'

const props = withDefaults(defineProps<{ modelValue?: string; disabled?: boolean }>(), { modelValue: '', disabled: false })
const emit = defineEmits<{ 'update:modelValue': [value: string] }>()
const { t } = useI18n()
const preview = ref(false)
const showing = ref(false)
const address = ref('')
const label = ref('')
const invalid = ref(false)
const warning = ref(false)
const editing = ref(false)
const rendered = computed(() => displayNote(props.modelValue))
const size = computed(() => Array.from(props.modelValue).length)

// Only a non-navigating mark is editable. Never load pasted HTML or stored markup.
const noteLink = Mark.create({
  name: 'noteLink',
  inclusive: false,
  addAttributes: () => ({ url: { default: '', rendered: false } }),
  renderHTML: ({ mark }) => ['span', mark.attrs.url
    ? { class: 'text-blue-600 underline underline-offset-2', title: mark.attrs.url }
    : {}, 0],
})

function documentFor(value: string): JSONContent {
  const content: JSONContent[] = []
  for (const span of readNote(value)) {
    const text = typeof span === 'string' ? span : span[0]
    const marks = typeof span === 'string' ? [] : [{ type: 'noteLink', attrs: { url: noteUrl(span[1]) ? span[1] : '' } }]
    text.split(/\r?\n/).forEach((line, index) => {
      if (index) content.push({ type: 'hardBreak' })
      if (line) content.push({ type: 'text', text: line, marks })
    })
  }
  return { type: 'doc', content: [{ type: 'paragraph', content }] }
}

function serialize(doc: JSONContent) {
  const spans: NoteSpan[] = []
  function plain(text: string) {
    const i = spans.length - 1
    if (typeof spans[i] === 'string') spans[i] += text
    else spans.push(text)
  }
  doc.content?.forEach((paragraph, index) => {
    if (index) plain('\n')
    for (const node of paragraph.content ?? []) {
      if (node.type === 'hardBreak') plain('\n')
      else if (node.text) {
        const link = node.marks?.find(mark => mark.type === 'noteLink')
        if (link) spans.push([node.text, link.attrs?.url ?? ''])
        else plain(node.text)
      }
    }
  })
  return writeNote(spans)
}

const editor = useEditor({
  editable: !props.disabled,
  extensions: [
    StarterKit.configure({
      bold: false, italic: false, strike: false, code: false, codeBlock: false,
      blockquote: false, heading: false, bulletList: false, orderedList: false,
      listItem: false, horizontalRule: false, dropcursor: false, gapcursor: false,
    }),
    noteLink,
    Placeholder.configure({ placeholder: t('checkoutCopy.notePlaceholder') }),
  ],
  content: documentFor(props.modelValue),
  editorProps: {
    attributes: { role: 'textbox', 'aria-multiline': 'true', 'aria-label': t('checkoutCopy.fields.deliveryTopNote') },
    handlePaste(view, event) {
      const text = event.clipboardData?.getData('text/plain')
      if (text) view.dispatch(view.state.tr.insertText(text.replace(/\r\n?/g, '\n')))
      return true
    },
  },
  onUpdate: ({ editor }) => emit('update:modelValue', serialize(editor.getJSON())),
})

watch(() => props.disabled, disabled => editor.value?.setEditable(!disabled))
watch(() => props.modelValue, value => {
  if (editor.value && serialize(editor.value.getJSON()) !== value) {
    editor.value.commands.setContent(documentFor(value), false)
  }
})

const linked = computed(() => !!editor.value?.getAttributes('noteLink').url)
let range = { from: 0, to: 0 }
function selectLink() {
  const ed = editor.value!
  ed.commands.extendMarkRange('noteLink')
  const { from, to } = ed.state.selection
  range = { from, to }
  return ed.state.doc.textBetween(from, to, '\n', '\n')
}
function openLink() {
  const ed = editor.value!
  editing.value = linked.value
  label.value = selectLink()
  if (label.value.includes('\n')) {
    ed.commands.focus()
    warning.value = true
    return
  }
  warning.value = false
  address.value = ed.getAttributes('noteLink').url || ''
  invalid.value = false
  if (!editing.value && noteUrl(label.value)) {
    address.value = label.value
    applyLink()
    return
  }
  showing.value = true
}
function applyLink() {
  const url = address.value.trim()
  const text = label.value.trim() || url
  if (!noteUrl(url) || /[\r\n]/.test(text)) {
    invalid.value = true
    return
  }
  editor.value!.chain().insertContentAt(range, {
    type: 'text', text, marks: [{ type: 'noteLink', attrs: { url } }],
  }).unsetMark('noteLink').run()
  showing.value = false
  editor.value!.commands.focus()
}
function removeLink() {
  const text = selectLink()
  const chain = editor.value!.chain().focus()
  if (displayNote(text).some(part => part.href)) chain.setMark('noteLink', { url: '' })
  else chain.unsetMark('noteLink')
  chain.run()
}
</script>

<template>
  <div class="rounded-md border border-input shadow-sm focus-within:ring-1 focus-within:ring-ring">
    <div class="flex items-center gap-1 border-b bg-muted/40 px-2 py-1.5 text-muted-foreground">
      <Button type="button" size="sm" variant="ghost" :disabled="disabled || preview || !editor"
        :class="{ 'text-blue-600 bg-blue-500/10': linked }" @mousedown.prevent @click="openLink">
        <Link2 />{{ t(linked ? 'checkoutCopy.editLink' : 'checkoutCopy.addLink') }}
      </Button>
      <Button type="button" size="sm" variant="ghost" :disabled="disabled || preview || !linked" @mousedown.prevent @click="removeLink">
        <Unlink />{{ t('checkoutCopy.removeLink') }}
      </Button>
      <Button type="button" size="sm" variant="ghost" class="ml-auto" :aria-pressed="preview" @click="preview = !preview">
        <Pencil v-if="preview" /><Eye v-else />{{ t(preview ? 'checkoutCopy.edit' : 'checkoutCopy.preview') }}
      </Button>
    </div>
    <EditorContent v-show="!preview" :editor="editor" class="note-editor text-sm" />
    <div v-if="preview" class="min-h-24 whitespace-pre-wrap break-words px-3 py-2 text-sm text-muted-foreground">
      <template v-for="(part, i) in rendered" :key="i">
        <a v-if="part.href" :href="part.href" target="_blank" rel="noopener noreferrer" class="text-blue-600 underline underline-offset-2">{{ part.text }}</a>
        <template v-else>{{ part.text }}</template>
      </template>
    </div>
    <p v-if="warning" role="alert" class="px-3 pb-2 text-sm text-destructive">{{ t('checkoutCopy.singleLine') }}</p>
    <p v-if="size > 1000" role="alert" class="px-3 pb-2 text-sm text-destructive">{{ t('checkoutCopy.tooLong') }} ({{ size }}/1000)</p>
    <Dialog v-model:open="showing">
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{{ t(editing ? 'checkoutCopy.editLink' : 'checkoutCopy.addLink') }}</DialogTitle>
          <DialogDescription>{{ t('checkoutCopy.linkHint') }}</DialogDescription>
        </DialogHeader>
        <form class="grid gap-4" @submit.prevent="applyLink">
          <label class="grid gap-2 text-sm">{{ t('checkoutCopy.label') }}<Input v-model="label" maxlength="1000" /></label>
          <label class="grid gap-2 text-sm">{{ t('checkoutCopy.url') }}<Input v-model="address" maxlength="1000" placeholder="https://" required /></label>
          <p v-if="invalid" role="alert" class="text-sm text-destructive">{{ t('checkoutCopy.invalid') }}</p>
          <DialogFooter>
            <Button type="button" variant="outline" @click="showing = false">{{ t('checkoutCopy.cancel') }}</Button>
            <Button type="submit">{{ t('checkoutCopy.apply') }}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  </div>
</template>

<style scoped>
.note-editor :deep(.tiptap) { min-height: 6rem; padding: .5rem .75rem; outline: none; overflow-wrap: anywhere; }
.note-editor :deep(p.is-editor-empty:first-child::before) { content: attr(data-placeholder); float: left; height: 0; pointer-events: none; color: var(--muted-foreground); }
</style>
