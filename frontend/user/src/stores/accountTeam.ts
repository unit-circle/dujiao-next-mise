import { computed, ref, watch } from 'vue'
import { defineStore } from 'pinia'
import { useUserAuthStore } from './userAuth'
import { accountTeamAPI, type TeamOverview } from '../api/accountTeam'

// The selection is only a purchase context, never an impersonated user/token.
// It stays in memory and is revalidated by the server for every reservation.
export const useAccountTeamStore = defineStore('account-team', () => {
 const auth = useUserAuthStore()
 const overview = ref<TeamOverview | null>(null)
 const selectedID = ref(0)
 const loading = ref(false)
 const failed = ref(false)
 let sequence = 0
 const memberships = computed(() => overview.value?.memberships.filter(m => m.status === 'active' && m.can_purchase) || [])
 const selected = computed(() => memberships.value.find(m => m.team_id === selectedID.value) || null)
 const purchaseTeamID = computed(() => selectedID.value)
 async function refresh() {
  const stamp = ++sequence, token = auth.token
  if (!token) { overview.value = null; selectedID.value = 0; loading.value = false; return }
  loading.value = true; failed.value = false
  try {
   const response = await accountTeamAPI.overview()
   if (stamp !== sequence || auth.token !== token || localStorage.getItem('user_token') !== token) return
   overview.value = response.data.data
   // Revocation or a failed refresh must never silently switch funding to the personal wallet.
  } catch {
   if (stamp === sequence && auth.token === token) { failed.value = true; overview.value = null }
  } finally { if (stamp === sequence) loading.value = false }
 }
 function select(id: number) { selectedID.value = memberships.value.some(m => m.team_id === id) ? id : 0 }
 watch([() => auth.token, () => auth.user?.id], ([token, userID], previous) => {
  if (!token || !previous || userID !== previous[1]) selectedID.value = 0
  overview.value = null; void refresh()
 }, { immediate: true, flush: 'sync' })
 return { overview, selectedID, selected, memberships, purchaseTeamID, loading, failed, refresh, select }
})
