<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '@/components/ui/dialog'
interface Row { id: number; user_id: number; amount: string; fee: string; payout: string; currency: string; channel: string; recipient: string; receipt_id: number; status: string; locked_by: number; admin_note: string; payout_reference: string }
const { t } = useI18n()
const rows = ref<Row[]>([])
const total = ref(0)
const page = ref(1)
const loading = ref(true)
const busy = ref(false)
const error = ref('')
const selected = ref<Row | null>(null)
const note = ref('')
const payoutReference = ref('')
const reviewed = ref(false)
const receiptURL = ref('')
async function load() {
  loading.value = true
  try { const { data } = await api.get('/admin/wallet/withdrawals', { params: { page: page.value } }); rows.value = data.data.items; total.value = data.data.total }
  catch (e: any) { error.value = e.message || t('walletWithdraw.failed') }
  finally { loading.value = false }
}
function open(row: Row) { selected.value = row; note.value = ''; payoutReference.value = ''; reviewed.value = false; error.value = '' }
async function review(action: 'lock' | 'reject' | 'paid') {
  if (!selected.value || busy.value) return
  busy.value = true; error.value = ''
  try {
    const { data } = await api.post(`/admin/wallet/withdrawals/${selected.value.id}/review`, { action, note: note.value, source_reviewed: reviewed.value, payout_reference: payoutReference.value })
    selected.value = data.data
    if (action !== 'lock') selected.value = null
    await load()
  } catch (e: any) { error.value = e.message || t('walletWithdraw.failed') }
  finally { busy.value = false }
}
async function receipt(id: number) {
  try { const { data } = await api.get(`/admin/wallet/withdrawal-receipts/${id}`, { blob: true }); if (!(data instanceof Blob) || data.type !== 'image/png') throw new Error(t('walletWithdraw.failed')); closeReceipt(); receiptURL.value = URL.createObjectURL(data) }
  catch (e: any) { error.value = e.message || t('walletWithdraw.failed') }
}
function closeReceipt() { if (receiptURL.value) URL.revokeObjectURL(receiptURL.value); receiptURL.value = '' }
async function changePage(delta: number) { page.value += delta; await load() }
onMounted(load)
onUnmounted(closeReceipt)
</script>
<template>
  <div class="space-y-5 p-6">
    <div class="flex items-center justify-between gap-3"><div><h1 class="text-2xl font-bold">{{ t('walletWithdraw.adminTitle') }}</h1><p class="mt-1 text-sm text-muted-foreground">{{ t('walletWithdraw.adminDescription') }}</p></div><Button variant="outline" :disabled="loading || busy" @click="load">{{ t('walletWithdraw.refresh') }}</Button></div>
    <p v-if="error" role="alert" class="rounded-lg border border-destructive/30 p-3 text-sm text-destructive">{{ error }}</p>
    <div class="overflow-x-auto rounded-xl border">
      <Table><TableHeader><TableRow><TableHead>ID</TableHead><TableHead>{{ t('walletWithdraw.user') }}</TableHead><TableHead>{{ t('walletWithdraw.amount') }}</TableHead><TableHead>{{ t('walletWithdraw.fee') }}</TableHead><TableHead>{{ t('walletWithdraw.payout') }}</TableHead><TableHead>{{ t('walletWithdraw.channel') }}</TableHead><TableHead>{{ t('walletWithdraw.state') }}</TableHead><TableHead>{{ t('walletWithdraw.actions') }}</TableHead></TableRow></TableHeader>
        <TableBody><TableRow v-for="row in rows" :key="row.id"><TableCell>{{ row.id }}</TableCell><TableCell>{{ row.user_id }}</TableCell><TableCell>¥{{ row.amount }}</TableCell><TableCell>¥{{ row.fee }}</TableCell><TableCell>¥{{ row.payout }}</TableCell><TableCell>{{ t(`walletWithdraw.channels.${row.channel}`) }}</TableCell><TableCell>{{ t(`walletWithdraw.status.${row.status}`) }}</TableCell><TableCell><Button variant="outline" size="sm" @click="open(row)">{{ t('walletWithdraw.details') }}</Button></TableCell></TableRow></TableBody>
      </Table><p v-if="!rows.length && !loading" class="p-6 text-center text-sm text-muted-foreground">{{ t('walletWithdraw.empty') }}</p>
    </div>
    <div class="flex items-center justify-between"><Button variant="outline" :disabled="loading || page === 1" @click="changePage(-1)">{{ t('walletWithdraw.previous') }}</Button><span>{{ page }}</span><Button variant="outline" :disabled="loading || page * 20 >= total" @click="changePage(1)">{{ t('walletWithdraw.next') }}</Button></div>
    <Dialog :open="!!selected" @update:open="(value) => { if (!value && !busy) selected = null }"><DialogContent class="max-h-[90vh] overflow-y-auto sm:max-w-xl"><DialogHeader><DialogTitle>{{ t('walletWithdraw.adminReview') }} #{{ selected?.id }}</DialogTitle></DialogHeader>
      <template v-if="selected"><p class="text-sm">{{ t(`walletWithdraw.status.${selected.status}`) }} · {{ t(`walletWithdraw.channels.${selected.channel}`) }}</p><p class="break-all font-medium">{{ selected.recipient }}</p>
        <dl class="grid grid-cols-3 gap-2 rounded-xl bg-muted/50 p-4"><div><dt class="text-xs text-muted-foreground">{{ t('walletWithdraw.amount') }}</dt><dd>¥{{ selected.amount }}</dd></div><div><dt class="text-xs text-muted-foreground">{{ t('walletWithdraw.fee') }}</dt><dd>¥{{ selected.fee }}</dd></div><div><dt class="text-xs text-muted-foreground">{{ t('walletWithdraw.payout') }}</dt><dd class="font-bold">¥{{ selected.payout }}</dd></div></dl>
        <Button v-if="selected.receipt_id" variant="outline" @click="receipt(selected.receipt_id)">{{ t('walletWithdraw.viewReceipt') }}</Button>
        <p v-if="selected.payout_reference" class="break-all text-sm">{{ t('walletWithdraw.payoutReference') }}: {{ selected.payout_reference }}</p><p v-if="selected.admin_note" class="text-sm">{{ selected.admin_note }}</p>
        <template v-if="['pending', 'reviewing'].includes(selected.status)">
          <p v-if="selected.status === 'reviewing'" class="text-sm text-muted-foreground">{{ t('walletWithdraw.lockedBy', { id: selected.locked_by }) }}</p>
          <label class="grid gap-2 text-sm">{{ t('walletWithdraw.adminNote') }}<Input v-model="note" maxlength="500" :disabled="busy" /></label>
          <template v-if="selected.status === 'reviewing'"><label class="grid gap-2 text-sm">{{ t('walletWithdraw.payoutReference') }}<Input v-model="payoutReference" maxlength="200" :disabled="busy" /></label><label class="flex items-start gap-2 text-sm leading-6"><input v-model="reviewed" type="checkbox" class="mt-1" :disabled="busy">{{ t('walletWithdraw.manualPaidConfirmation') }}</label></template>
          <div class="flex flex-wrap gap-2"><Button v-if="selected.status === 'pending'" :disabled="busy" @click="review('lock')">{{ t('walletWithdraw.lock') }}</Button><Button v-if="selected.status === 'reviewing'" :disabled="busy || !reviewed || !payoutReference.trim()" @click="review('paid')">{{ t('walletWithdraw.markPaid') }}</Button><Button variant="destructive" :disabled="busy || !note.trim()" @click="review('reject')">{{ t('walletWithdraw.reject') }}</Button></div>
        </template>
      </template>
    </DialogContent></Dialog>
    <Dialog :open="!!receiptURL" @update:open="(value) => { if (!value) closeReceipt() }"><DialogContent><DialogHeader><DialogTitle>{{ t('walletWithdraw.receipt') }}</DialogTitle></DialogHeader><img :src="receiptURL" :alt="t('walletWithdraw.receipt')" class="max-h-[70vh] max-w-full object-contain"></DialogContent></Dialog>
  </div>
</template>
