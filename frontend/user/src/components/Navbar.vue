<template>
  <nav class="fixed inset-x-0 top-0 z-50 border-b bg-card/95 backdrop-blur-md">
    <div class="mx-auto flex h-14 w-full max-w-[1140px] items-center justify-between gap-4 px-4">
      <router-link to="/" class="flex min-w-0 items-center gap-2.5 rounded-sm text-lg font-extrabold tracking-tight" :title="brandSiteName">
        <img v-if="brandLogo" :src="brandLogo" alt="" class="h-8 max-w-24 shrink-0 object-contain sm:max-w-36" />
        <span class="max-w-40 truncate sm:max-w-56">{{ brandSiteName }}</span>
      </router-link>

      <div class="ml-auto hidden min-w-0 items-center gap-1 overflow-x-auto scrollbar-hide lg:flex">
        <template v-for="item in menuItems" :key="item.key">
          <Button v-if="item.type === 'route'" as-child variant="ghost" size="sm" class="shrink-0 whitespace-nowrap text-base font-semibold text-muted-foreground">
            <router-link :to="item.path" active-class="!bg-sky-100 !text-sky-800 dark:!bg-sky-950 dark:!text-sky-100">
              {{ item.label }}
            </router-link>
          </Button>
          <Button v-else as-child variant="ghost" size="sm" class="shrink-0 whitespace-nowrap text-base font-semibold text-muted-foreground">
            <a :href="item.path" :target="item.target" rel="noopener noreferrer">{{ item.label }}</a>
          </Button>
        </template>
      </div>

      <div class="flex shrink-0 items-center gap-1 sm:gap-2">
        <Button variant="ghost" size="icon" class="text-muted-foreground [&_svg]:size-[22px]" :aria-label="t('storefront.toggleTheme')" @click="toggleTheme">
          <Sun v-if="theme === 'dark'" class="size-[22px]" aria-hidden="true" />
          <Moon v-else class="size-[22px]" aria-hidden="true" />
        </Button>

        <Popover v-model:open="langOpen">
          <PopoverTrigger as-child>
            <Button variant="ghost" size="sm" class="hidden gap-2 text-muted-foreground lg:inline-flex [&_svg]:size-[22px]" :aria-label="t('navbar.selectLanguage')">
              <Languages class="size-[22px]" aria-hidden="true" />
              <span class="text-sm font-medium uppercase">{{ currentLocale }}</span>
            </Button>
          </PopoverTrigger>
          <PopoverContent align="end" class="w-40 p-2">
            <div class="mb-2 border-b px-2 pb-2">
              <span class="px-2 text-xs text-muted-foreground">{{ t('navbar.selectLanguage') }}</span>
            </div>
            <button
              v-for="lang in languages"
              :key="lang.code"
              type="button"
              class="flex w-full items-center justify-between rounded-md px-3 py-2.5 text-left text-sm transition-colors hover:bg-accent hover:text-accent-foreground"
              :class="{ 'font-semibold text-foreground': appStore.locale === lang.code }"
              @click="changeLanguage(lang.code)"
            >
              {{ lang.name }}
              <span v-if="appStore.locale === lang.code" class="size-1.5 rounded-full bg-foreground"></span>
            </button>
          </PopoverContent>
        </Popover>

        <Button as-child variant="ghost" size="icon" class="relative hidden text-muted-foreground lg:inline-flex [&_svg]:size-[22px]">
          <router-link to="/cart" :aria-label="t('navbar.cart')">
            <ShoppingCart class="size-[22px] shrink-0" aria-hidden="true" />
            <span
              v-if="cartCount > 0"
              class="absolute -right-0.5 -top-0.5 inline-flex min-w-[1.1rem] items-center justify-center rounded-full bg-sky-700 px-1 py-0.5 text-[10px] font-bold leading-none text-white"
              :class="{ 'theme-bounce-in': cartBounce }"
              aria-hidden="true"
            >
              {{ cartCount }}
            </span>
          </router-link>
        </Button>

        <Popover v-model:open="accountOpen">
          <PopoverTrigger as-child>
            <Button
              variant="ghost"
              size="icon"
              class="text-muted-foreground [&_svg]:size-[22px]"
              :aria-label="userAuthStore.isAuthenticated ? t('navbar.personalCenter') : t('navbar.login')"
            >
              <span v-if="userAuthStore.isAuthenticated" class="account-menu-avatar" aria-hidden="true">{{ accountInitial }}</span><User v-else class="size-[22px]" aria-hidden="true" />
            </Button>
          </PopoverTrigger>
          <PopoverContent align="end" class="w-64 p-2" data-testid="account-menu">
            <template v-if="userAuthStore.isAuthenticated">
              <div class="account-menu-identity"><span class="account-menu-profile-avatar" aria-hidden="true">{{ accountInitial }}</span><div><strong>{{ accountName }}</strong><p>{{ userAuthStore.user?.email }}</p></div></div>
              <TeamWorkspaceSelector />
              <Button v-for="item in accountLinks" :key="item.path" as-child variant="ghost" size="sm" class="w-full justify-start">
                <router-link :to="item.path" @click="accountOpen = false"><component :is="item.icon" aria-hidden="true" />{{ t(item.label) }}</router-link>
              </Button>
              <div class="my-2 border-t" />
              <Button variant="ghost" size="sm" class="w-full justify-start text-destructive" @click="logout"><LogOut aria-hidden="true" />{{ t('navbar.logout') }}</Button>
            </template>
            <template v-else>
              <Button as-child variant="ghost" size="sm" class="w-full justify-start">
                <router-link to="/auth/login" @click="accountOpen = false">
                  <LogIn aria-hidden="true" />{{ t('navbar.login') }}
                </router-link>
              </Button>
              <Button as-child variant="ghost" size="sm" class="w-full justify-start">
                <router-link to="/guest/orders" @click="accountOpen = false">
                  <ClipboardList aria-hidden="true" />{{ t('navbar.guestOrders') }}
                </router-link>
              </Button>
            </template>
          </PopoverContent>
        </Popover>

        <Button
          variant="ghost"
          size="icon"
          class="text-muted-foreground lg:hidden [&_svg]:size-5"
          :aria-label="t('navbar.more')"
          :aria-expanded="showMobileMenu"
          @click="toggleMobileMenu"
        >
          <EllipsisVertical aria-hidden="true" />
        </Button>
      </div>
    </div>
  </nav>

  <!-- Teleport drawer outside nav to avoid backdrop-filter containing block bug -->
  <Teleport to="body">
    <!-- Mobile Drawer Overlay -->
    <Transition
      enter-active-class="transition duration-300 ease-out"
      enter-from-class="opacity-0"
      enter-to-class="opacity-100"
      leave-active-class="transition duration-200 ease-in"
      leave-from-class="opacity-100"
      leave-to-class="opacity-0">
      <div v-if="showMobileMenu" class="lg:hidden fixed inset-0 z-[60] bg-black/50" @click="showMobileMenu = false" style="overscroll-behavior: none;"></div>
    </Transition>

    <!-- Mobile Drawer (only items NOT in bottom nav) -->
    <Transition
      enter-active-class="transition duration-300 ease-out"
      enter-from-class="translate-x-full"
      enter-to-class="translate-x-0"
      leave-active-class="transition duration-200 ease-in"
      leave-from-class="translate-x-0"
      leave-to-class="translate-x-full">
      <div v-if="showMobileMenu"
        class="lg:hidden fixed right-0 top-0 bottom-0 z-[70] w-72 max-w-[80vw] bg-card/95 backdrop-blur-xl border-l overflow-y-auto"
        style="overscroll-behavior: none;">
        <div class="p-5 space-y-1">
          <!-- Header -->
          <div class="flex items-center justify-between mb-4">
            <span class="text-xs font-semibold text-muted-foreground">{{ t('navbar.more') }}</span>
            <Button variant="secondary" size="icon" class="[&_svg]:size-5" :aria-label="t('mise.close')" @click="showMobileMenu = false">
              <X aria-hidden="true" />
            </Button>
          </div>

          <!-- Navigation items not in bottom nav -->
          <template v-for="item in mobileDrawerItems" :key="item.key">
            <Button v-if="item.type === 'route'" as-child variant="ghost"
              class="w-full justify-start gap-3 h-auto py-3 rounded-xl text-sm text-muted-foreground [&_svg]:size-5">
              <router-link :to="item.path" @click="showMobileMenu = false" active-class="!bg-secondary !text-foreground">
                <component :is="item.icon" class="shrink-0 opacity-60" />
                {{ item.label }}
              </router-link>
            </Button>
            <Button v-else as-child variant="ghost"
              class="w-full justify-start gap-3 h-auto py-3 rounded-xl text-sm text-muted-foreground [&_svg]:size-5">
              <a :href="item.path" :target="item.target" rel="noopener noreferrer" @click="showMobileMenu = false">
                <component :is="item.icon" class="shrink-0 opacity-60" />
                {{ item.label }}
              </a>
            </Button>
          </template>

          <!-- Guest orders (not in bottom nav) -->
          <Button v-if="!userAuthStore.isAuthenticated" as-child variant="ghost"
            class="w-full justify-start gap-3 h-auto py-3 rounded-xl text-sm text-muted-foreground [&_svg]:size-5">
            <router-link to="/guest/orders" @click="showMobileMenu = false" active-class="!bg-secondary !text-foreground">
              <ClipboardList class="shrink-0 opacity-60" />
              {{ t('navbar.guestOrders') }}
            </router-link>
          </Button>

          <!-- Logout (login/me already in bottom nav) -->
          <Button v-if="userAuthStore.isAuthenticated" variant="ghost"
            class="w-full justify-start gap-3 h-auto py-3 rounded-xl text-sm text-destructive hover:text-destructive hover:bg-destructive/10 [&_svg]:size-5"
            @click="userAuthStore.logout(); showMobileMenu = false">
            <LogOut class="shrink-0 opacity-60" />
            {{ t('navbar.logout') }}
          </Button>

          <!-- Language Switcher -->
          <div class="mt-4 pt-4 border-t">
            <span class="text-xs text-muted-foreground font-semibold px-4">{{ t('navbar.selectLanguage') }}</span>
            <div class="mt-2 space-y-1">
              <button v-for="lang in languages" :key="lang.code" @click="changeLanguage(lang.code)"
                class="w-full text-left px-4 py-2.5 rounded-xl text-sm transition-colors min-h-[44px] flex items-center justify-between"
                :class="appStore.locale === lang.code
                  ? 'text-foreground font-semibold'
                  : 'text-muted-foreground hover:text-foreground'">
                {{ lang.name }}
                <span v-if="appStore.locale === lang.code"
                  class="w-1.5 h-1.5 rounded-full bg-foreground"></span>
              </button>
            </div>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '../stores/app'
import { useCartStore } from '../stores/cart'
import TeamWorkspaceSelector from './TeamWorkspaceSelector.vue'
import { useUserAuthStore } from '../stores/userAuth'
import { useTheme } from '../utils/theme'
import { getImageUrl } from '../utils/image'
import { useNavConfig, type NavItem } from '../composables/useNavConfig'
import {
  Sun, Moon, ShoppingCart, ClipboardList, LogIn, User, LogOut, Languages,
  EllipsisVertical, LayoutGrid, X, Settings, KeyRound, Users,
} from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'

const { t } = useI18n()
const appStore = useAppStore()
const cartStore = useCartStore()
const userAuthStore = useUserAuthStore()
const { theme, toggleTheme } = useTheme()
const { primaryNavItems, secondaryNavItems, isListMode } = useNavConfig()

const showMobileMenu = ref(false)
const langOpen = ref(false)
const accountOpen = ref(false)
const accountName = computed(() => String(userAuthStore.user?.nickname || userAuthStore.user?.email || '').trim())
const accountInitial = computed(() => Array.from(accountName.value)[0]?.toUpperCase() || 'U')
const accountLinks = [
  { path: '/me', label: 'accountConsole.overview', icon: LayoutGrid },
  { path: '/sms', label: 'smsReceive.nav', icon: ClipboardList },
  { path: '/me/orders', label: 'personalCenter.tabs.orders', icon: ClipboardList },
  { path: '/me/team', label: 'accountConsole.team', icon: Users },
  { path: '/me/api', label: 'accountConsole.apiKeys', icon: KeyRound },
  { path: '/me/security', label: 'accountConsole.settings', icon: Settings },
]
const cartBounce = ref(false)

const useHelpLabel = (item: NavItem): NavItem =>
  item.key === 'blog' ? { ...item, label: t('storefront.help') } : item

const productItem = computed<NavItem>(() => ({
  key: 'products',
  path: '/products',
  label: t('nav.products'),
  icon: LayoutGrid,
  type: 'route',
  target: '_self',
}))

const menuItems = computed(() => {
  const items = primaryNavItems.value.map(useHelpLabel)
  if (isListMode.value) items.splice(1, 0, productItem.value)
  const primaryKeys = ['home', 'products', 'blog', 'about']
  const byKey = new Map(items.map((item) => [item.key, item]))
  const primary = primaryKeys.flatMap((key) => {
    const item = byKey.get(key)
    return item ? [item] : []
  })
  return [...primary, ...items.filter((item) => !primaryKeys.includes(item.key))]
})

const mobileDrawerItems = computed(() => (
  isListMode.value
    ? [productItem.value, ...secondaryNavItems.value.map(useHelpLabel)]
    : secondaryNavItems.value.map(useHelpLabel)
))

const languages = [
  { code: 'zh-CN', name: '简体中文' },
  { code: 'zh-TW', name: '繁體中文' },
  { code: 'en-US', name: 'English' },
]

const currentLocale = computed(() => {
  const lang = languages.find(l => l.code === appStore.locale)
  if (!lang) return 'CN'
  return lang.code === 'en-US' ? 'EN' : (lang.code === 'zh-CN' ? '简' : '繁')
})

const cartCount = computed(() => cartStore.totalItems)

const brandSiteName = computed(() => {
  const text = String(appStore.config?.brand?.site_name || '').trim()
  return text !== '' ? text : 'Dujiao-Next'
})

const brandLogo = computed(() => {
  const raw = String(appStore.config?.brand?.site_logo || '').trim()
  return raw ? getImageUrl(raw) : ''
})

const toggleMobileMenu = () => {
  showMobileMenu.value = !showMobileMenu.value
}

const changeLanguage = (langCode: string) => {
  appStore.setLocale(langCode)
  langOpen.value = false
}

const logout = () => {
  accountOpen.value = false
  userAuthStore.logout()
}

// Cart badge bounce animation on count change
watch(cartCount, (newVal, oldVal) => {
  if (newVal > oldVal) {
    cartBounce.value = true
    setTimeout(() => { cartBounce.value = false }, 400)
  }
})

</script>

<style scoped>
.account-menu-avatar{width:28px;height:28px;display:grid;place-items:center;border-radius:50%;background:var(--ui-accent-soft,#d0ebff);color:var(--ui-accent,#1971c2);font-size:14px;font-weight:700}.account-menu-identity{display:flex;align-items:center;gap:12px;padding:9px 8px 14px;margin-bottom:6px;border-bottom:1px solid var(--ui-border);min-width:0}.account-menu-profile-avatar{width:38px;height:38px;flex-shrink:0;display:grid;place-items:center;border-radius:50%;font-size:18px;font-weight:700;background:var(--ui-accent-soft,#d0ebff);color:var(--ui-accent,#1971c2)}.account-menu-identity>div{min-width:0}.account-menu-identity strong{font-size:14px;display:block;overflow-wrap:anywhere}.account-menu-identity p{font-size:12px;margin-top:4px;color:var(--ui-text-muted);overflow-wrap:anywhere}

.scrollbar-hide {
  -ms-overflow-style: none;
  scrollbar-width: none;
}
.scrollbar-hide::-webkit-scrollbar {
  display: none;
}
</style>
