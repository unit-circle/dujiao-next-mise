<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import { Button } from '@/components/ui/button'
const { t } = useI18n()
interface Report { count: number; balance: string; currency: string; items: { user_id: number; balance: string; frozen_balance: string; email: string; display_name: string }[] }
const report = ref<Report | null>(null), page = ref(1), busy = ref(false), error = ref('')
async function load(delta = 0) {
  if (busy.value) return
  busy.value = true; error.value = ''
  const next = page.value + delta
  try { const { data } = await adminAPI.getWalletCustomers({ page: next, page_size: 20 }); report.value = data.data; page.value = next }
  catch (e: any) { error.value = e?.message || t('walletCustomers.failed') }
  finally { busy.value = false }
}
onMounted(() => load())
</script>
<template>
  <section class="rounded-xl border bg-card p-5 space-y-4">
    <div class="flex flex-wrap justify-between gap-3"><div><h2 class="text-lg font-semibold">{{ t('walletCustomers.title') }}</h2><p class="text-sm text-muted-foreground mt-1">{{ t('walletCustomers.hint') }}</p></div><Button variant="outline" :disabled="busy" @click="load()">{{ t('walletCustomers.refresh') }}</Button></div>
    <p v-if="error" role="alert" class="text-sm text-destructive">{{ error }}</p>
    <template v-if="report">
      <div class="grid gap-3 sm:grid-cols-2"><div class="rounded-lg bg-muted/50 p-4"><p class="text-sm text-muted-foreground">{{ t('walletCustomers.count') }}</p><strong class="text-2xl">{{ report.count }}</strong></div><div class="rounded-lg bg-muted/50 p-4"><p class="text-sm text-muted-foreground">{{ t('walletCustomers.balance') }}</p><strong class="text-2xl">{{ report.balance }} {{ report.currency }}</strong></div></div>
      <div class="overflow-x-auto"><table class="w-full text-sm text-left"><thead><tr><th class="p-3">{{ t('walletCustomers.customer') }}</th><th class="p-3 whitespace-nowrap">{{ t('walletCustomers.available') }}</th><th class="p-3 whitespace-nowrap">{{ t('walletCustomers.frozen') }}</th><th class="p-3"></th></tr></thead><tbody><tr v-for="row in report.items" :key="row.user_id" class="border-t"><td class="p-3"><strong>{{ row.display_name || `#${row.user_id}` }}</strong><p class="text-xs text-muted-foreground">#{{ row.user_id }} · {{ row.email || '—' }}</p></td><td class="p-3 whitespace-nowrap">{{ row.balance }} {{ report.currency }}</td><td class="p-3 whitespace-nowrap">{{ row.frozen_balance }} {{ report.currency }}</td><td class="p-3 whitespace-nowrap"><RouterLink :to="`/users/${row.user_id}`" class="text-primary underline">{{ t('walletCustomers.details') }}</RouterLink></td></tr><tr v-if="!report.items.length"><td colspan="4" class="p-5 text-center text-muted-foreground">{{ t('walletCustomers.empty') }}</td></tr></tbody></table></div>
      <div v-if="report.count > 20" class="flex items-center gap-3"><Button variant="outline" :disabled="page <= 1 || busy" @click="load(-1)">{{ t('walletCustomers.previous') }}</Button><span>{{ page }}</span><Button variant="outline" :disabled="page * 20 >= report.count || busy" @click="load(1)">{{ t('walletCustomers.next') }}</Button></div>
    </template>
  </section>
</template>
