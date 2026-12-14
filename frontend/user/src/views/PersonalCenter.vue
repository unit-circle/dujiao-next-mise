<template>
  <main class="mise-account">
    <div class="mise-account-container">
      <AccountSidebar :sections="visibleSectionItems" :current="currentSection" :name="userProfileStore.displayName"
        :email="userProfileStore.profile?.email || ''" :initial="displayInitial" @select="switchSection" />
      <div class="mise-account-main">
      <header class="mise-account-header">
        <div><div class="mise-account-heading-line"><h1>{{ sectionTitle }}</h1><span v-if="currentSection === 'overview'" class="mise-account-badge">{{ t('accountConsole.mainAccount') }}</span></div><p v-if="isSettings" class="mise-account-subtitle">{{ userProfileStore.profile?.email }}</p></div>
        <Button v-if="currentSection === 'overview'" type="button" variant="outline" size="icon" :aria-label="t('accountConsole.refresh')" :disabled="overviewRef?.loading" @click="overviewRef?.refresh()"><RefreshCw :size="18" aria-hidden="true" /></Button>
      </header>
      <section class="mise-account-panels space-y-5">
        <Alert v-if="globalAlert" :variant="pageAlertVariant(globalAlert.level)" :class="pageAlertToneClass(globalAlert.level)">
          <AlertDescription>{{ globalAlert.message }}</AlertDescription>
        </Alert>
          <AccountOverview v-if="currentSection === 'overview'" ref="overviewRef">
            <template #balance-reminder><BalanceAlertCard /></template>
            <template #commission-transfer><CommissionTransferCard @transferred="overviewRef?.refresh()" /></template>
          <template #guest-claim><GuestClaimPanel @claimed="overviewRef?.refresh()" /></template>
            <!-- 数据一览 -->
            <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
              <StatCard
                :label="t('personalCenter.tabs.orders')"
                :value="userProfileStore.loadingOrders ? '—' : userProfileStore.ordersTotal"
                :icon="ShoppingBag"
                tone="info"
                mono
              />
              <StatCard :label="t('personalCenter.memberLevel.currentLevel')" :icon="Crown" tone="accent">
                <template #value>
                  <span class="flex items-center gap-1.5">
                    <img v-if="isImagePath(userProfileStore.currentLevel?.icon)" :src="getImageUrl(userProfileStore.currentLevel!.icon)" class="h-5 w-5 shrink-0 object-contain" alt="" />
                    <span class="truncate">{{ levelName(userProfileStore.currentLevel) }}</span>
                  </span>
                </template>
              </StatCard>
              <StatCard
                :label="t('personalCenter.memberLevel.discountRate')"
                :value="discountText"
                :icon="Percent"
                tone="warning"
              />
              <StatCard
                :label="t('personalCenter.overview.accountLabel')"
                :icon="ShieldCheck"
                :tone="emailVerifiedVariant === 'success' ? 'success' : 'warning'"
              >
                <template #value>
                  <Badge :variant="emailVerifiedVariant" size="sm">{{ emailVerifiedLabel }}</Badge>
                </template>
              </StatCard>
            </div>

            <!-- Member level card -->
            <div v-if="userProfileStore.memberLevels.length > 0" class="theme-float rounded-[22px] bg-card p-5 md:p-6">
              <!-- Current level header -->
              <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
                <div class="flex items-center gap-3.5">
                  <div class="flex h-11 w-11 shrink-0 items-center justify-center rounded-xl bg-secondary text-xl">
                    <img v-if="isImagePath(userProfileStore.currentLevel?.icon)" :src="getImageUrl(userProfileStore.currentLevel!.icon)" class="h-7 w-7 object-contain" alt="" />
                    <span v-else>{{ userProfileStore.currentLevel?.icon || '👤' }}</span>
                  </div>
                  <div class="min-w-0">
                    <p class="text-xs font-medium text-muted-foreground">{{ t('personalCenter.memberLevel.currentLevel') }}</p>
                    <p class="mt-0.5 truncate text-[17px] font-bold">{{ levelName(userProfileStore.currentLevel) }}</p>
                  </div>
                </div>
                <div class="flex flex-wrap items-center gap-2">
                  <Badge variant="accent" class="rounded-full px-3 py-1">
                    {{ t('personalCenter.memberLevel.discountRate') }}
                    {{ userProfileStore.currentLevel && userProfileStore.currentLevel.discount_rate < 100
                      ? t('personalCenter.memberLevel.discountOff', { n: userProfileStore.currentLevel.discount_rate / 10 })
                      : t('personalCenter.memberLevel.noDiscount')
                    }}
                  </Badge>
                  <Badge
                    v-if="!userProfileStore.nextLevel && userProfileStore.currentLevel"
                    variant="success"
                    class="rounded-full px-3 py-1"
                  >
                    {{ t('personalCenter.memberLevel.highestLevel') }}
                  </Badge>
                </div>
              </div>

              <!-- Next level upgrade progress -->
              <div v-if="userProfileStore.nextLevel" class="mt-5 rounded-2xl bg-secondary/60 p-4">
                <div class="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
                  <!-- Next level info -->
                  <div class="flex items-center gap-3">
                    <div class="flex h-9 w-9 shrink-0 items-center justify-center rounded-lg bg-muted text-base opacity-60">
                      <img v-if="isImagePath(userProfileStore.nextLevel.icon)" :src="getImageUrl(userProfileStore.nextLevel.icon)" class="h-6 w-6 object-contain" alt="" />
                      <span v-else>{{ userProfileStore.nextLevel.icon || '⭐' }}</span>
                    </div>
                    <div class="min-w-0">
                      <p class="text-xs font-medium text-muted-foreground">{{ t('personalCenter.memberLevel.nextLevel') }}</p>
                      <div class="mt-0.5 flex items-center gap-2">
                        <span class="truncate text-sm font-bold text-muted-foreground">{{ levelName(userProfileStore.nextLevel) }}</span>
                        <span v-if="userProfileStore.nextLevel.discount_rate < 100" class="shrink-0 text-xs font-medium text-primary">
                          {{ t('personalCenter.memberLevel.discountOff', { n: userProfileStore.nextLevel.discount_rate / 10 }) }}
                        </span>
                      </div>
                    </div>
                  </div>
                </div>

                <!-- Progress bars -->
                <div v-if="userProfileStore.upgradeProgress" class="mt-3.5 space-y-3">
                  <div v-if="userProfileStore.upgradeProgress.rechargePercent !== null">
                    <div class="mb-1.5 flex items-center justify-between">
                      <span class="text-xs font-medium text-muted-foreground">{{ t('personalCenter.memberLevel.rechargeProgress') }}</span>
                      <span class="text-xs tabular-nums text-muted-foreground">
                        {{ userProfileStore.upgradeProgress.recharged.toFixed(2) }}
                        <span class="mx-0.5 opacity-40">/</span>
                        {{ userProfileStore.upgradeProgress.rechargeThreshold.toFixed(2) }}
                      </span>
                    </div>
                    <div class="relative h-1.5 w-full overflow-hidden rounded-full bg-foreground/10">
                      <div
                        class="absolute inset-y-0 left-0 rounded-full bg-foreground transition-all duration-700 ease-out"
                        :style="{ width: userProfileStore.upgradeProgress.rechargePercent + '%' }"
                      ></div>
                    </div>
                  </div>
                  <div v-if="userProfileStore.upgradeProgress.spendPercent !== null">
                    <div class="mb-1.5 flex items-center justify-between">
                      <span class="text-xs font-medium text-muted-foreground">{{ t('personalCenter.memberLevel.spendProgress') }}</span>
                      <span class="text-xs tabular-nums text-muted-foreground">
                        {{ userProfileStore.upgradeProgress.spent.toFixed(2) }}
                        <span class="mx-0.5 opacity-40">/</span>
                        {{ userProfileStore.upgradeProgress.spendThreshold.toFixed(2) }}
                      </span>
                    </div>
                    <div class="relative h-1.5 w-full overflow-hidden rounded-full bg-foreground/10">
                      <div
                        class="absolute inset-y-0 left-0 rounded-full bg-foreground transition-all duration-700 ease-out"
                        :style="{ width: userProfileStore.upgradeProgress.spendPercent + '%' }"
                      ></div>
                    </div>
                  </div>
                </div>
              </div>
            </div>

            <!-- 我的专属价：独立于会员等级，没有专属价时不渲染 -->
            <div v-if="exclusivePriceItems.length > 0" class="theme-float rounded-[22px] bg-card p-5 md:p-6">
              <div class="mb-1 flex items-center gap-2">
                <BadgePercent class="h-5 w-5 text-muted-foreground" />
                <h3 class="text-[17px] font-bold">{{ t('personalCenter.exclusivePrice.title') }}</h3>
                <span v-if="hasMoreExclusivePrices" class="text-xs text-muted-foreground">{{ t('personalCenter.exclusivePrice.total', { n: exclusivePriceItems.length }) }}</span>
              </div>
              <p class="mb-4 text-xs text-muted-foreground">{{ t('personalCenter.exclusivePrice.hint') }}</p>
              <div class="space-y-3">
                <div
                  v-for="item in visibleExclusivePriceItems"
                  :key="item.key"
                  class="flex flex-col gap-2 rounded-2xl bg-secondary/60 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
                >
                  <div class="min-w-0">
                    <router-link
                      v-if="item.to"
                      :to="item.to"
                      class="block truncate text-sm font-semibold text-foreground hover:underline"
                    >{{ item.title }}</router-link>
                    <span v-else class="block truncate text-sm font-semibold text-muted-foreground">{{ item.title }}</span>
                    <div v-if="item.skuText" class="mt-0.5 truncate text-xs text-muted-foreground">{{ item.skuText }}</div>
                    <div v-if="item.unavailable" class="mt-0.5 text-xs text-muted-foreground">{{ t('personalCenter.exclusivePrice.unavailable') }}</div>
                  </div>
                  <div class="shrink-0 text-[17px] font-bold tabular-nums">{{ item.priceText }}</div>
                </div>
              </div>
              <div v-if="hasMoreExclusivePrices" class="mt-3 text-center">
                <Button variant="ghost" size="sm" class="rounded-full" @click="toggleExclusivePrices">
                  {{ exclusivePriceExpanded
                    ? t('personalCenter.exclusivePrice.collapse')
                    : t('personalCenter.exclusivePrice.showAll', { n: exclusivePriceItems.length }) }}
                </Button>
              </div>
            </div>

            <div class="theme-float rounded-[22px] bg-card p-5 md:p-6">
              <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
                <h3 class="text-[17px] font-bold">{{ t('personalCenter.overview.recentOrdersTitle') }}</h3>
                <router-link to="/me/orders" class="theme-pill-link">{{ t('personalCenter.overview.viewAllOrders') }}<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" /></router-link>
              </div>

              <div v-if="userProfileStore.loadingOrders" class="space-y-3">
                <div
                  v-for="idx in 3"
                  :key="idx"
                  class="theme-skeleton h-16 rounded-2xl"
                ></div>
              </div>

              <div v-else-if="userProfileStore.recentOrders.length === 0" class="rounded-xl border border-dashed px-4 py-5 text-sm text-muted-foreground">
                {{ t('personalCenter.overview.emptyOrders') }}
              </div>

              <div v-else class="space-y-3">
                <div
                  v-for="order in userProfileStore.recentOrders"
                  :key="order.order_no"
                  class="rounded-2xl bg-secondary/60 px-4 py-3 transition-colors hover:bg-secondary"
                >
                  <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                    <div>
                      <div class="text-xs text-muted-foreground">{{ t('orders.orderNo') }}：{{ order.order_no }}</div>
                      <div class="mt-1 text-sm font-semibold text-foreground">
                        {{ formatMoney(order.total_amount, order.currency) }}
                      </div>
                      <div class="mt-1 text-xs text-muted-foreground">{{ formatDate(order.created_at) }}</div>
                    </div>
                    <div class="flex flex-wrap items-center gap-2">
                      <Badge :variant="statusVariant(orderDisplayStatus(order))" size="sm">
                        {{ statusLabel(orderDisplayStatus(order)) }}
                      </Badge>
                      <router-link :to="`/orders/${order.order_no}`" class="theme-pill-link">{{ t('orders.viewDetails') }}<ChevronRight class="h-3.5 w-3.5" aria-hidden="true" /></router-link>
                      <Button v-if="order.status === 'pending_payment'" as-child size="sm">
                        <router-link :to="`/pay?order_no=${order.order_no}`">{{ t('orders.payNow') }}</router-link>
                      </Button>
                    </div>
                  </div>
                </div>
              </div>
            </div>
          </AccountOverview>

          <SecurityPanel v-else-if="isSettings" />
          <OrdersPanel v-else-if="currentSection === 'orders'" />
          <WalletPanel v-else-if="currentSection === 'wallet'" />
          <WithdrawPanel v-else-if="currentSection === 'withdrawals'" />
          <TeamPanel v-else-if="currentSection === 'team'" />
          <AffiliatePanel v-else-if="currentSection === 'affiliate'" />
          <div v-else-if="currentSection === 'reseller' && canAccessResellerConsole" class="theme-float rounded-[22px] bg-card p-5 md:p-6">
            <h2 class="text-xl font-bold text-foreground">{{ t('resellerConsole.title') }}</h2>
            <p class="mt-2 text-sm text-muted-foreground">{{ t('resellerConsole.dashboard.description') }}</p>
            <Button as-child class="mt-5">
              <router-link to="/reseller">{{ t('resellerConsole.nav.dashboard') }}</router-link>
            </Button>
          </div>
          <GiftCardPanel v-else-if="currentSection === 'giftCard'" />
          <ApiPanel v-else-if="currentSection === 'api'" />
          <OrdersPanel v-else />
      </section>
      </div>
    </div>
  </main>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ChevronRight, Crown, ShoppingBag, ShieldCheck, Percent, BadgePercent, RefreshCw } from 'lucide-vue-next'
import { getImageUrl } from '../utils/image'
import { orderDisplayStatus } from '../utils/status'
import { pageAlertVariant, pageAlertToneClass } from '../utils/alerts'
import StatCard from '../components/shared/StatCard.vue'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import AccountSidebar from '../components/AccountSidebar.vue'
import CommissionTransferCard from '../components/CommissionTransferCard.vue'
import AccountOverview from '../components/AccountOverview.vue'
import BalanceAlertCard from '../components/wallet/BalanceAlertCard.vue'
import GuestClaimPanel from './personal/GuestClaimPanel.vue'
import TeamPanel from './personal/TeamPanel.vue'
import WithdrawPanel from './personal/WithdrawPanel.vue'
import SecurityPanel from './personal/SecurityPanel.vue'
import OrdersPanel from './personal/OrdersPanel.vue'
import WalletPanel from './personal/WalletPanel.vue'
import GiftCardPanel from './personal/GiftCardPanel.vue'
import AffiliatePanel from './personal/AffiliatePanel.vue'
import ApiPanel from './personal/ApiPanel.vue'
import { usePersonalCenter, type PersonalSection } from '../composables/usePersonalCenter'

const { t } = useI18n()

const props = withDefaults(defineProps<{ section?: PersonalSection }>(), {
  section: 'overview',
})

const {
  userProfileStore, displayInitial, canAccessResellerConsole, visibleSectionItems, currentSection, globalAlert,
  switchSection, statusLabel, statusVariant, formatMoney, formatDate,
  emailVerifiedLabel, emailVerifiedVariant, discountText, isImagePath, levelName, exclusivePriceItems,
  visibleExclusivePriceItems, hasMoreExclusivePrices, exclusivePriceExpanded, toggleExclusivePrices,
} = usePersonalCenter(() => props.section)
const overviewRef = ref<InstanceType<typeof AccountOverview> | null>(null)
const isSettings = computed(() => currentSection.value === 'security' || currentSection.value === 'profile')
const sectionTitle = computed(() => isSettings.value ? t('accountConsole.settings') : t(visibleSectionItems.value.find(item => item.key === currentSection.value)?.label || 'accountConsole.overview'))
</script>

<style scoped>
.mise-account{min-height:72vh;padding:89px 0 60px;background:var(--ui-bg-elevated);color:var(--ui-text-primary)}
.mise-account-container{display:grid;grid-template-columns:232px minmax(0,1fr);gap:40px;max-width:1140px;margin:0 auto;padding:0 16px}.mise-account-main{min-width:0}.mise-account-header{display:flex;align-items:flex-start;justify-content:space-between;gap:16px;margin-bottom:34px}.mise-account-heading-line{display:flex;gap:12px;align-items:center;flex-wrap:wrap}.mise-account-header h1{font-size:32px;line-height:1.25;font-weight:750;letter-spacing:-.035em}.mise-account-subtitle{margin-top:8px;font-size:14px;color:var(--ui-text-muted);overflow-wrap:anywhere}.mise-account-badge{padding:3px 9px;font-size:10px;font-weight:600;border:1px solid var(--ui-border);border-radius:14px}
.mise-account-panels{--ui-accent:#1971c2;--ui-accent-hover:#1864ab;--ui-accent-soft:#d0ebff;--ui-text-on-accent:#fff;min-width:0}.mise-account-panels :deep([data-slot='button']){border-radius:7px}.mise-account-panels :deep(.rounded-2xl.border.bg-card){border-radius:8px!important;box-shadow:none}.mise-account-panels :deep(.theme-float){border:1px solid var(--ui-border,#dee2e6);border-radius:8px;box-shadow:none}
@media(max-width:1000px){.mise-account-container{grid-template-columns:190px minmax(0,1fr);gap:28px}}
@media(max-width:800px){.mise-account{padding-top:81px;padding-bottom:88px}.mise-account-container{grid-template-columns:minmax(0,1fr);gap:24px}.mise-account-header{margin-bottom:22px}.mise-account-header h1{font-size:27px}}
</style>
