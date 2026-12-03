<script setup lang="ts">
import { computed } from 'vue'
import { descriptionLinks } from '../utils/descriptionLinks'

const props = defineProps<{ text: string }>()
const parts = computed(() => descriptionLinks(props.text))
</script>

<template>
  <span class="description-links"><template v-for="(part, index) in parts" :key="index"><a v-if="part.href" :href="part.href" target="_blank" rel="noopener noreferrer">{{ part.text }}</a><template v-else>{{ part.text }}</template></template></span>
</template>

<style scoped>
.description-links{white-space:pre-line;overflow-wrap:anywhere}
.description-links a{color:#1971c2;text-decoration:none}
.description-links a:hover{text-decoration:underline}
.description-links a:focus-visible{outline:2px solid #1971c2;outline-offset:3px;border-radius:2px}
</style>
