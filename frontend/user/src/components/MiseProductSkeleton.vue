<script setup lang="ts">
import { useI18n } from 'vue-i18n'
const { t } = useI18n()
</script>

<template>
  <section class="mise-product-skeleton" role="status" :aria-label="t('common.loading')" aria-busy="true">
    <div class="skeleton-breadcrumb theme-skeleton"></div>
    <div class="skeleton-grid" aria-hidden="true">
      <div class="skeleton-image theme-skeleton"></div>
      <div class="skeleton-copy">
        <div class="skeleton-badge theme-skeleton"></div>
        <div class="skeleton-title theme-skeleton"></div>
        <div class="skeleton-text theme-skeleton"></div>
        <div class="skeleton-options theme-skeleton"></div>
        <div class="skeleton-panel theme-skeleton"></div>
      </div>
    </div>
  </section>
</template>

<style scoped>
.mise-product-skeleton{width:100%;max-width:1140px;margin:auto;padding:89px 16px 56px}.skeleton-breadcrumb{width:42%;height:22px;margin-bottom:26px;border-radius:5px}.skeleton-grid{display:grid;grid-template-columns:5fr 7fr;gap:36px}.skeleton-image{aspect-ratio:16/9;border-radius:8px}.skeleton-copy{display:flex;flex-direction:column;gap:26px}.skeleton-badge{width:95px;height:22px;border-radius:20px}.skeleton-title{height:45px;width:75%;border-radius:6px}.skeleton-text{height:70px;border-radius:6px}.skeleton-options{height:55px;width:65%;border-radius:8px}.skeleton-panel{height:220px;border-radius:10px}@media(max-width:700px){.mise-product-skeleton{padding:89px 16px 40px}.skeleton-grid{grid-template-columns:1fr;gap:24px}}
</style>
