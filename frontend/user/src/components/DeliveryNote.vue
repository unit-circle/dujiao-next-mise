<script setup lang="ts">
import { computed } from 'vue'
import { displayNote } from '../utils/deliveryNote'

const props = defineProps<{ text: string }>()
const parts = computed(() => displayNote(props.text))
</script>

<template>
  <div class="delivery-note"><template v-for="(part, index) in parts" :key="index"><a v-if="part.href" :href="part.href" target="_blank" rel="noopener noreferrer">{{ part.text }}</a><template v-else>{{ part.text }}</template></template></div>
</template>

<style scoped>
.delivery-note { white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.7; color: var(--ui-text-muted); }
.delivery-note a { color: #1971c2; text-decoration: underline; text-underline-offset: 2px; }
.delivery-note a:focus-visible { outline: 2px solid #1971c2; outline-offset: 3px; border-radius: 2px; }
</style>
