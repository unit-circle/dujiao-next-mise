<script setup lang="ts">
import { computed, type Component } from 'vue'

const props = defineProps<{
  section: string
  title: string
  description?: string
  status?: string
  tone?: 'success' | 'warning' | 'neutral'
  icon?: Component
  layout?: 'split' | 'wide'
}>()
const wide = computed(() => props.layout === 'wide' || ['sessions', 'history', 'connected'].includes(props.section))
</script>

<template>
  <section class="security-section" :class="{ 'security-section-wide': wide }" :data-security-section="section">
    <header class="security-section-heading">
      <div class="security-section-title-row">
        <span v-if="icon" class="security-section-icon"><component :is="icon" :size="18" aria-hidden="true" /></span>
        <h2>{{ title }}</h2>
        <span v-if="status" class="security-section-status" :class="tone || 'neutral'">{{ status }}</span>
      </div>
      <p v-if="description" class="security-section-description">{{ description }}</p>
      <slot name="actions" />
    </header>
    <div class="security-section-content"><slot /></div>
  </section>
</template>

<style scoped>
.security-section{display:grid;grid-template-columns:minmax(0,2fr) minmax(0,2.5fr);gap:28px;min-width:0;padding:20px;border:1px solid var(--ui-border);border-radius:8px;background:var(--ui-bg-elevated)}.security-section-heading{min-width:0}.security-section-title-row{display:flex;gap:10px;align-items:center;flex-wrap:wrap}.security-section-title-row h2{font-size:17px;line-height:1.4;font-weight:700;color:var(--ui-text-primary)}.security-section-icon{display:grid;place-items:center;flex:0 0 28px;height:28px;border-radius:7px;background:var(--ui-bg-soft);color:var(--ui-text-secondary)}.security-section-description{margin-top:8px;font-size:13px;line-height:1.6;color:var(--ui-text-muted);overflow-wrap:anywhere}.security-section-status{font-size:10px;line-height:1.5;border-radius:10px;padding:2px 8px;background:var(--ui-bg-soft);color:var(--ui-text-secondary);overflow-wrap:anywhere}.security-section-status.success{background:var(--ui-success-soft);color:var(--ui-success)}.security-section-status.warning{background:var(--ui-warning-soft);color:var(--ui-warning)}.security-section-content{min-width:0}.security-section-content :deep(form){min-width:0}.security-section-wide{grid-template-columns:minmax(0,1fr);gap:18px}
@media(max-width:1060px) and (min-width:801px){.security-section{grid-template-columns:minmax(0,1fr);gap:20px}}
@media(max-width:600px){.security-section{grid-template-columns:minmax(0,1fr);padding:17px;gap:20px}.security-section-title-row h2{font-size:16px}}
</style>
