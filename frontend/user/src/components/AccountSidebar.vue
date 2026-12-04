<script setup lang="ts">
import { MessageSquareText } from 'lucide-vue-next'
import TeamWorkspaceSelector from './TeamWorkspaceSelector.vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PersonalSection, PersonalSectionItem } from '../composables/usePersonalCenter'

const props = defineProps<{
  sections: PersonalSectionItem[]
  current: PersonalSection
  name: string
  email: string
  initial: string
}>()
const emit = defineEmits<{ select: [section: PersonalSection] }>()
const { t } = useI18n()
const groups = computed(() => {
  const groups: { label: string; keys: PersonalSection[] }[] = [
    { label: '', keys: ['overview', 'orders'] },
    { label: 'accountConsole.balanceGroup', keys: ['wallet', 'withdrawals'] },
    { label: 'accountConsole.accountGroup', keys: ['team', 'api', 'security'] },
    { label: 'accountConsole.additionalGroup', keys: ['affiliate', 'reseller', 'giftCard'] },
  ]
  return groups.map(group => ({ ...group, items: group.keys.flatMap(key => props.sections.filter(item => item.key === key)) }))
    .filter(group => group.items.length > 0)
})
const active = (key: PersonalSection) => key === props.current || (key === 'security' && props.current === 'profile')
</script>

<template>
  <aside class="account-sidebar" data-testid="account-sidebar">
    <div class="account-sidebar-identity">
      <span class="account-sidebar-avatar" aria-hidden="true">{{ initial }}</span>
      <div><strong>{{ name }}</strong><p>{{ email }}</p></div>
    </div>
    <TeamWorkspaceSelector />
    <nav class="account-sidebar-nav" :aria-label="t('personalCenter.navigation.label')">
      <div v-for="group in groups" :key="group.label" class="account-sidebar-group">
        <p v-if="group.label" class="account-sidebar-group-title">{{ t(group.label) }}</p>
        <button v-for="item in group.items" :key="item.key" type="button"
          :data-account-section="item.key" :class="{ active: active(item.key) }"
          :aria-current="active(item.key) ? 'page' : undefined" @click="emit('select', item.key)">
          <component :is="item.icon" :size="18" aria-hidden="true" /><span>{{ t(item.label) }}</span>
        </button>
      </div>
      <RouterLink to="/sms" class="account-sidebar-sms"><MessageSquareText :size="18" aria-hidden="true" /><span>{{ t('smsReceive.nav') }}</span></RouterLink>
    </nav>
  </aside>
</template>

<style scoped>
.account-sidebar-sms{display:flex;align-items:center;gap:10px;min-height:38px;padding:9px 11px;font-size:14px;white-space:nowrap;border-radius:5px}.account-sidebar-sms:hover{background:var(--ui-bg-soft)}.account-sidebar-sms svg{color:var(--ui-text-muted)}
.account-sidebar{min-width:0;align-self:start;position:sticky;top:89px}.account-sidebar-identity{display:flex;align-items:center;gap:12px;padding:0 10px 19px;border-bottom:1px solid var(--ui-border);margin-bottom:10px}.account-sidebar-avatar{width:42px;height:42px;display:grid;place-items:center;flex-shrink:0;border-radius:50%;background:var(--ui-accent-soft,#d0ebff);color:var(--ui-accent,#1971c2);font-size:22px;font-weight:700}.account-sidebar-identity>div{min-width:0}.account-sidebar-identity strong{display:block;font-size:14px;overflow-wrap:anywhere}.account-sidebar-identity p{font-size:12px;margin-top:4px;color:var(--ui-text-muted);overflow-wrap:anywhere}.account-sidebar-group+.account-sidebar-group{margin-top:21px}.account-sidebar-group-title{font-size:12px;font-weight:600;color:var(--ui-text-muted);margin:0 10px 8px}.account-sidebar-nav button{display:flex;align-items:center;gap:10px;width:100%;min-height:38px;text-align:left;padding:9px 11px;margin:2px 0;border:0;border-radius:5px;color:var(--ui-text-primary);background:transparent;font-size:14px;cursor:pointer}.account-sidebar-nav button svg{flex-shrink:0;color:var(--ui-text-muted)}.account-sidebar-nav button:hover{background:var(--ui-bg-soft)}.account-sidebar-nav button.active{background:var(--ui-accent-soft,#d0ebff);color:var(--ui-accent,#1971c2);font-weight:600}.account-sidebar-nav button.active svg{color:inherit}.account-sidebar-nav button:focus-visible{outline:2px solid var(--ui-accent);outline-offset:2px}
@media(max-width:800px){.account-sidebar{position:static}.account-sidebar-identity{padding:0 0 14px;margin-bottom:12px}.account-sidebar-nav{display:flex;gap:4px;overflow-x:auto;padding:2px 0 8px;max-width:100%;border-bottom:1px solid var(--ui-border)}.account-sidebar-group{display:contents}.account-sidebar-group-title{display:none}.account-sidebar-nav button{width:auto;flex:0 0 auto;white-space:nowrap;margin:0;padding:9px 11px}}
</style>
