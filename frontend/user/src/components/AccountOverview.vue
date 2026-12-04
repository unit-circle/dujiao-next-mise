<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Plus, ChevronDown } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { accountTeamAPI } from '../api/accountTeam'
import { useAccountTeamStore } from '../stores/accountTeam'
import { walletAPI } from '../api/wallet'
import { useUserAuthStore } from '../stores/userAuth'
import { useAppStore } from '../stores/app'

const { t } = useI18n()
const auth = useUserAuthStore()
const team = useAccountTeamStore()
const app = useAppStore()
const loading = ref(false)
const error = ref(false)
const wallet = ref<{ balance: string; available_balance?: string; currency?: string } | null>(null)
let alive = true
let sequence = 0
const currency = computed(() => wallet.value?.currency || app.config?.currency || 'CNY')
const balance = computed(() => wallet.value?.available_balance ?? wallet.value?.balance ?? '—')
async function refresh() {
  const request = ++sequence
  const activeToken = auth.token
  wallet.value = null
  error.value = false
  if (!activeToken) return
  loading.value = true
  try {
    const response = team.purchaseTeamID ? await accountTeamAPI.wallet(team.purchaseTeamID) : await walletAPI.account()
    if (!alive || request !== sequence || auth.token !== activeToken || localStorage.getItem('user_token') !== activeToken) return
    wallet.value = response.data.data
  } catch {
    if (alive && request === sequence && auth.token === activeToken) error.value = true
  } finally {
    if (alive && request === sequence) loading.value = false
  }
}
watch([() => auth.token, () => team.purchaseTeamID], () => void refresh(), { immediate: true })
onUnmounted(() => { alive = false; sequence++ })
defineExpose({ refresh, loading })
</script>

<template>
  <div class="account-overview" data-testid="account-overview">
    <section class="account-balance-card" :aria-busy="loading">
      <div class="account-balance-heading"><h2>{{ team.purchaseTeamID ? t('accountConsole.teamBalance', { name: team.selected?.team_name || t('accountConsole.teamUnavailable') }) : t('accountConsole.availableBalance') }}</h2><span>{{ currency }}</span></div>
      <p v-if="error" role="alert" class="account-balance-error">{{ t('personalCenter.common.loadFailed') }} <button type="button" @click="refresh">{{ t('accountConsole.refresh') }}</button></p>
      <p v-else class="account-balance-value" data-testid="overview-balance">{{ loading ? '—' : balance }}</p>
      <Button v-if="!team.purchaseTeamID" as-child class="account-recharge-button"><router-link to="/me/wallet"><Plus :size="18" aria-hidden="true" />{{ t('accountConsole.recharge') }}</router-link></Button>
    </section>
    <p v-if="team.purchaseTeamID" class="account-team-hint">{{ t('accountConsole.teamPurchaseHint') }}</p>
    <template v-else><slot name="balance-reminder" /><slot name="commission-transfer" /><slot name="guest-claim" /></template>
    <details v-if="$slots.default" class="account-overview-additional">
      <summary>{{ t('accountConsole.additionalOverview') }}<ChevronDown :size="16" aria-hidden="true" /></summary>
      <div class="account-overview-legacy"><slot /></div>
    </details>
  </div>
</template>

<style scoped>
.account-overview{display:grid;gap:30px}.account-balance-card{width:100%;max-width:520px;padding:20px;border:1px solid var(--ui-border);border-radius:8px;background:var(--ui-bg-elevated)}.account-balance-heading{display:flex;align-items:center;justify-content:space-between;gap:16px}.account-balance-heading h2{font-size:15px;font-weight:600}.account-balance-heading>span{font-size:11px;font-weight:600;border:1px solid var(--ui-border);border-radius:12px;padding:2px 8px}.account-balance-value{font-size:34px;line-height:1.25;font-weight:750;margin:8px 0 17px;font-variant-numeric:tabular-nums;overflow-wrap:anywhere}.account-recharge-button{min-height:36px}.account-balance-error{margin:14px 0;font-size:13px;color:var(--ui-danger)}.account-balance-error button{text-decoration:underline}.account-overview-additional{border-top:1px solid var(--ui-border);padding-top:16px}.account-overview-additional summary{display:flex;justify-content:space-between;align-items:center;gap:12px;cursor:pointer;list-style:none;font-size:13px;color:var(--ui-text-muted)}.account-overview-additional summary::-webkit-details-marker{display:none}.account-overview-additional[open] summary svg{transform:rotate(180deg)}.account-overview-legacy{display:grid;gap:18px;margin-top:18px}
@media(max-width:600px){.account-overview{gap:20px}.account-balance-card{max-width:none;padding:18px}.account-balance-value{font-size:30px}}
</style>
