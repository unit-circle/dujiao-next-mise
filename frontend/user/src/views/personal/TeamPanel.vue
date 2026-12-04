<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { accountTeamAPI, type TeamMember } from '../../api/accountTeam'
import { useAccountTeamStore } from '../../stores/accountTeam'
import { useUserAuthStore } from '../../stores/userAuth'
const { t, locale } = useI18n()
const route = useRoute()
const auth = useUserAuthStore()
const team = useAccountTeamStore()
const data = computed(() => team.overview)
const name = ref('')
const showInvite = ref(false)
const showAudit = ref(false)
const editing = ref<number | null>(null)
const invite = reactive({ email: '', limit: '', purchase: true })
const edit = reactive({ limit: '', purchase: true, enabled: true })
const busy = ref(false)
const error = ref('')
const success = ref('')
let alive = true
onUnmounted(() => { alive = false })
watch(() => auth.token, () => { busy.value = false; error.value = ''; success.value = ''; editing.value = null; showInvite.value = false; invite.email = ''; invite.limit = '' }, { flush: 'sync' })
const locked = computed(() => busy.value || !data.value || data.value.requires_reauthentication)
const date = (value: string) => new Date(value).toLocaleString(locale.value)
async function act(fn: () => Promise<unknown>, done?: () => void) {
 if (busy.value) return
 const token = auth.token
 busy.value = true; error.value = ''; success.value = ''
 try {
  await fn()
  if (!alive || auth.token !== token || localStorage.getItem('user_token') !== token) return
  done?.(); success.value = t('accountConsole.teamSaved'); await team.refresh()
 } catch (err: any) {
  if (alive && auth.token === token) { error.value = err?.message || t('accountConsole.teamFailed'); if (err?.statusCode === 403) await team.refresh() }
 } finally { if (alive && auth.token === token) busy.value = false }
}
function beginEdit(member: TeamMember) { editing.value = member.id; edit.limit = member.spend_limit; edit.purchase = member.can_purchase; edit.enabled = member.status !== 'disabled' }
function save(member: TeamMember) { void act(() => accountTeamAPI.update(member.id, { spend_limit: edit.limit, can_purchase: edit.purchase, enabled: edit.enabled, version: member.version }), () => { editing.value = null }) }
function reauthenticate() { void auth.logout(`/auth/login?redirect=${encodeURIComponent(route.fullPath)}`) }
const auditAction = (action: string) => ({ team_created: 'teamCreated', member_invited: 'memberInvited', invitation_accepted: 'invitationAccepted', member_updated: 'memberUpdated' }[action] || 'memberUpdated')
function auditPolicy(value: string) {
 try { const policy = JSON.parse(value); return policy?.spend_limit !== undefined ? `${t('accountConsole.spendLimit')}: ${policy.spend_limit} ${policy.currency}; ${t('accountConsole.canPurchase')}: ${t(policy.can_purchase ? 'accountConsole.allowed' : 'accountConsole.notAllowed')}; ${t(`accountConsole.teamStatus.${policy.status}`)}` : '' } catch { return '' }
}
</script>
<template>
 <div class="team-panel" data-testid="team-panel">
  <div class="team-actions"><Button variant="outline" @click="showAudit = !showAudit">{{ t('accountConsole.memberHistory') }}</Button><Button as-child variant="outline"><router-link to="/me/api">{{ t('accountConsole.apiKeys') }}</router-link></Button></div>
  <p v-if="team.loading && !data" role="status">{{ t('common.loading') }}</p>
  <div v-if="team.failed" role="alert">{{ t('accountConsole.teamFailed') }} <Button variant="outline" @click="team.refresh">{{ t('accountConsole.refresh') }}</Button></div>
  <p v-if="error" role="alert" class="team-error">{{ error }}</p><p v-if="success" role="status" class="team-success">{{ success }}</p>
  <template v-if="data">
   <section><h2>{{ t('accountConsole.accountGroup') }}</h2><div class="team-account"><div><strong>{{ auth.user?.nickname || auth.user?.email }}</strong><p>{{ t('accountConsole.mainAccount') }}</p></div><span class="team-badge">{{ t('accountConsole.currentAccount') }}</span><Button as-child variant="outline"><router-link to="/me/api">{{ t('accountConsole.apiKeys') }}</router-link></Button></div></section>
   <div v-if="data.requires_reauthentication" class="team-reauth" role="status"><p>{{ t('accountConsole.teamReauthHint') }}</p><Button @click="reauthenticate">{{ t('accountConsole.verifyIdentity') }}</Button></div>
   <section v-if="!data.owned_team"><h2>{{ t('accountConsole.createTeam') }}</h2><form class="team-create" @submit.prevent="act(() => accountTeamAPI.create(name))"><Input v-model="name" maxlength="60" :disabled="locked" :aria-label="t('accountConsole.teamName')" :placeholder="t('accountConsole.teamName')" required/><Button :disabled="locked || !name.trim()">{{ t('accountConsole.createTeam') }}</Button></form></section>
   <section v-else>
    <div class="team-heading"><h2>{{ t('accountConsole.teamMembers') }} <small>{{ data.owned_team.name }}</small></h2><Button :disabled="locked" @click="showInvite = !showInvite">{{ t('accountConsole.inviteMember') }}</Button></div>
    <p class="team-muted">{{ t('accountConsole.teamLimitHint') }}</p>
    <form v-if="showInvite" class="team-form" @submit.prevent="act(() => accountTeamAPI.invite(invite.email, invite.limit, invite.purchase), () => { showInvite = false; invite.email = ''; invite.limit = '' })">
     <label>{{ t('accountConsole.memberEmail') }}<Input v-model="invite.email" type="email" maxlength="254" required :disabled="locked"/></label>
     <label>{{ t('accountConsole.spendLimit') }} (CNY)<Input v-model="invite.limit" inputmode="decimal" pattern="[0-9]+(\.[0-9]{1,2})?" required :disabled="locked"/></label>
     <label class="team-check"><input v-model="invite.purchase" type="checkbox" :disabled="locked"/>{{ t('accountConsole.canPurchase') }}</label>
     <p class="team-muted">{{ t('accountConsole.invitationHint') }}</p><Button :disabled="locked">{{ t('accountConsole.inviteMember') }}</Button>
    </form>
    <p v-if="!data.members.length" class="team-empty">{{ t('accountConsole.membersEmpty') }}</p>
    <article v-for="member in data.members" :key="member.id" class="team-member" :data-member-id="member.id">
     <div class="team-heading"><div><strong>{{ member.email }}</strong><p class="team-muted">{{ t(`accountConsole.teamStatus.${member.status}`) }} · {{ t(member.can_purchase ? 'accountConsole.allowed' : 'accountConsole.notAllowed') }}</p></div><Button variant="outline" :disabled="locked" @click="beginEdit(member)">{{ t('accountConsole.editMember') }}</Button></div>
     <div class="team-usage"><span>{{ t('accountConsole.spendLimit') }}<strong>{{ member.spend_limit }} {{ member.currency }}</strong></span><span>{{ t('accountConsole.usedAmount') }}<strong>{{ member.used_amount }}</strong></span><span>{{ t('accountConsole.remainingAmount') }}<strong>{{ member.remaining_amount }}</strong></span></div>
     <form v-if="editing === member.id" class="team-form" @submit.prevent="save(member)"><label>{{ t('accountConsole.spendLimit') }}<Input v-model="edit.limit" inputmode="decimal" pattern="[0-9]+(\.[0-9]{1,2})?" required :disabled="locked"/></label><label class="team-check"><input v-model="edit.purchase" type="checkbox" :disabled="locked"/>{{ t('accountConsole.canPurchase') }}</label><label class="team-check"><input v-model="edit.enabled" type="checkbox" :disabled="locked || (!member.accepted_at && member.status === 'disabled')"/>{{ t('accountConsole.memberEnabled') }}</label><div class="team-actions"><Button :disabled="locked">{{ t('passkey.save') }}</Button><Button type="button" variant="outline" @click="editing = null">{{ t('common.cancel') }}</Button></div></form>
    </article>
   </section>
   <section v-if="data.invitations.length"><h2>{{ t('accountConsole.pendingInvitations') }}</h2><article v-for="member in data.invitations" :key="member.id" class="team-member"><strong>{{ member.team_name }}</strong><p>{{ t('accountConsole.spendLimit') }}: {{ member.spend_limit }} {{ member.currency }}</p><p class="team-muted">{{ t('accountConsole.expiresAt') }}: {{ date(member.invitation_expires_at) }}</p><Button :disabled="locked" @click="act(() => accountTeamAPI.accept(member.invitation_id))">{{ t('accountConsole.acceptInvitation') }}</Button></article></section>
   <section v-if="data.memberships.length"><h2>{{ t('accountConsole.joinedTeams') }}</h2><article v-for="member in data.memberships" :key="member.id" class="team-member"><div class="team-heading"><strong>{{ member.team_name }}</strong><Button :disabled="!member.can_purchase" @click="team.select(member.team_id)">{{ t(team.purchaseTeamID === member.team_id ? 'accountConsole.selectedTeam' : 'accountConsole.selectTeam') }}</Button></div><p class="team-muted">{{ t('accountConsole.remainingAmount') }}: {{ member.remaining_amount }} {{ member.currency }}</p></article></section>
   <section v-if="showAudit"><h2>{{ t('accountConsole.memberHistory') }}</h2><p v-if="!data.audit.length" class="team-empty">{{ t('accountConsole.noHistory') }}</p><article v-for="entry in data.audit" :key="entry.id" class="team-audit"><strong>{{ t(`accountConsole.${auditAction(entry.action)}`) }}</strong><time>{{ date(entry.created_at) }}</time><p v-if="entry.member_id">{{ t('accountConsole.memberNumber') }} {{ entry.member_id }}</p><p>{{ auditPolicy(entry.after) }}</p></article></section>
  </template>
 </div>
</template>
<style scoped>
.team-panel{display:grid;gap:26px;color:var(--ui-text-primary)}.team-panel section{min-width:0}.team-actions,.team-heading{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap}.team-actions{justify-content:flex-end}.team-panel h2{font-size:20px;font-weight:700;margin-bottom:14px}.team-heading h2{margin-bottom:0}.team-heading{margin-bottom:12px}.team-heading h2 small{display:block;font-size:12px;color:var(--ui-text-muted);font-weight:400;margin-top:4px}.team-account,.team-member,.team-form{border:1px solid var(--ui-border);border-radius:8px;padding:18px;background:var(--ui-bg-elevated)}.team-account{display:flex;align-items:center;gap:16px}.team-account>div{flex:1;min-width:0;overflow-wrap:anywhere}.team-account p,.team-muted,.team-empty{color:var(--ui-text-muted);font-size:13px;line-height:1.65}.team-empty{padding:16px 0}.team-badge{font-size:11px;color:var(--ui-accent);background:var(--ui-accent-soft);padding:3px 10px;border-radius:12px}.team-reauth{display:flex;gap:20px;align-items:center;justify-content:space-between;padding:16px;background:var(--ui-accent-soft);border-radius:8px;font-size:13px;line-height:1.65}.team-reauth button{flex-shrink:0}.team-create{display:flex;gap:12px}.team-form{display:grid;gap:13px;margin-top:14px}.team-form label:not(.team-check){display:grid;gap:6px;font-size:13px}.team-check{display:flex;align-items:center;gap:8px;font-size:13px}.team-member{margin-top:14px;overflow-wrap:anywhere}.team-usage{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px;font-size:12px;color:var(--ui-text-muted)}.team-usage strong{display:block;margin-top:5px;color:var(--ui-text-primary);font-variant-numeric:tabular-nums}.team-error{color:var(--ui-danger)}.team-success{color:var(--ui-success)}.team-audit{font-size:12px;padding:14px 0;border-bottom:1px solid var(--ui-border);overflow-wrap:anywhere}.team-audit time{display:block;color:var(--ui-text-muted);margin-top:4px}.team-audit p{margin-top:5px}@media(max-width:600px){.team-panel{gap:22px}.team-reauth{align-items:flex-start;flex-direction:column;gap:10px}.team-account{flex-wrap:wrap}.team-create{flex-direction:column}.team-usage{grid-template-columns:1fr}.team-account,.team-member{padding:15px}}
</style>
