<template>
  <PersonalCenter :section="section" />
</template>

<script setup lang="ts">
import PersonalCenter from '../../views/PersonalCenter.vue'
import type { PersonalSection } from '../../composables/usePersonalCenter'
withDefaults(defineProps<{ section?: PersonalSection }>(), { section: 'orders' })
</script>
