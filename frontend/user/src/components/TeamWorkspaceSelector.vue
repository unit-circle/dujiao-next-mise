<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useAccountTeamStore } from '../stores/accountTeam'
const team = useAccountTeamStore()
const { t } = useI18n()
</script>
<template>
 <label v-if="team.memberships.length || team.purchaseTeamID" class="team-workspace" data-testid="team-workspace">
  <span>{{ t('accountConsole.purchaseAccount') }}</span>
  <select :value="team.purchaseTeamID" @change="team.select(Number(($event.target as HTMLSelectElement).value))">
   <option :value="0">{{ t('accountConsole.mainAccount') }}</option>
   <option v-if="team.purchaseTeamID && !team.selected" :value="team.purchaseTeamID" disabled>{{ t('accountConsole.teamUnavailable') }}</option>
   <option v-for="member in team.memberships" :key="member.id" :value="member.team_id">{{ member.team_name }}</option>
  </select>
  <small v-if="team.purchaseTeamID">{{ t('accountConsole.teamPurchaseHint') }}</small>
 </label>
</template>
<style scoped>
.team-workspace{display:grid;gap:6px;font-size:12px;margin:10px 0;color:var(--ui-text-muted)}.team-workspace select{min-width:0;width:100%;min-height:36px;padding:6px 9px;border:1px solid var(--ui-border);border-radius:6px;background:var(--ui-bg-elevated);color:var(--ui-text-primary);font-size:14px}.team-workspace small{line-height:1.5}
</style>
