<template>
  <div v-if="!isHome" class="min-h-screen bg-card pb-16 pt-[89px] text-foreground">
    <h1 class="mx-auto mb-6 w-full max-w-[1140px] px-4 text-3xl font-bold">
      {{ seoCategoryName || t('nav.products') }}
    </h1>
    <ProductCatalog home-route-name="products" layout="list" @category-name="seoCategoryName = $event" />
  </div>

  <div v-else class="min-h-screen bg-card pb-16 pt-[89px] text-foreground">
    <div class="mx-auto w-full max-w-[1140px] space-y-12 px-4">
      <section class="store-hero grid items-center gap-8 rounded-2xl border p-6 sm:p-9 lg:grid-cols-[minmax(0,1fr)_minmax(300px,380px)] lg:gap-12 lg:p-11">
        <div>
          <p class="mb-3 inline-flex rounded-full bg-sky-100 px-3 py-1 text-xs font-semibold text-sky-900 dark:bg-sky-950 dark:text-sky-100">
            {{ t('storefront.digitalStore') }}
          </p>
          <h1 class="text-[clamp(2rem,5vw,2.95rem)] font-extrabold leading-[1.15] tracking-tight">
            <span class="block">{{ brandSiteName }}</span>
            <span class="store-hero-title block">{{ t('storefront.deliveryTitle') }}</span>
          </h1>
          <p v-if="brandDescription" class="mt-3 text-base text-muted-foreground">{{ brandDescription }}</p>

          <ul class="mt-6 space-y-3 text-sm sm:text-base">
            <li v-for="hint in orderHints" :key="hint.label" class="flex items-start gap-3">
              <component :is="hint.icon" aria-hidden="true" class="mt-0.5 size-5 shrink-0 text-sky-700 dark:text-sky-300" />
              <span>{{ t(hint.label) }}</span>
            </li>
          </ul>

          <div class="mt-8 flex flex-wrap gap-3">
            <router-link :to="{ name: 'products' }" class="store-primary inline-flex min-h-10 items-center gap-2 rounded-lg px-4 text-sm font-semibold">
              {{ t('home.featured.viewAll') }}
              <ArrowRight class="size-4" aria-hidden="true" />
            </router-link>
            <router-link v-if="helpRoute" :to="helpRoute" class="inline-flex min-h-10 items-center rounded-lg border bg-card px-4 text-sm font-semibold hover:text-sky-700 dark:hover:text-sky-300">
              {{ t('storefront.help') }}
            </router-link>
          </div>
        </div>

        <div class="rounded-xl border bg-card p-5 sm:p-6">
          <h2 class="text-lg font-bold">{{ t('storefront.findProducts') }}</h2>
          <form class="mt-3 flex flex-wrap gap-2" @submit.prevent="searchProducts">
            <label class="relative min-w-32 flex-1">
              <Search class="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
              <span class="sr-only">{{ t('products.searchLabel') }}</span>
              <input
                v-model="searchQuery"
                type="search"
                class="h-10 w-full rounded-lg border bg-card pl-9 pr-3 text-sm outline-none focus:ring-2 focus:ring-sky-600/35"
                :placeholder="t('products.searchPlaceholder')"
              />
            </label>
            <button type="submit" class="store-primary min-h-10 rounded-lg px-3 text-sm font-semibold">
              {{ t('storefront.search') }}
            </button>
          </form>

          <h3 class="mt-5 text-sm font-semibold">{{ t('products.categoryLabel') }}</h3>
          <div class="mt-2 flex flex-wrap gap-2">
            <router-link :to="{ name: 'products' }" class="category-link">{{ t('products.allCategories') }}</router-link>
            <router-link
              v-for="category in listedCategories"
              :key="category.id"
              :to="{ name: 'category-products', params: { slug: category.slug } }"
              class="category-link"
            >
              {{ getLocalizedText(category.name) }}
            </router-link>
          </div>
        </div>
      </section>

      <section>
        <div class="section-heading">
          <h2>{{ t('home.featured.title') }}</h2>
          <router-link :to="{ name: 'products' }">
            {{ t('home.featured.viewAll') }}<ArrowRight class="size-4" aria-hidden="true" />
          </router-link>
        </div>

        <div v-if="productsLoading" class="store-grid" aria-hidden="true">
          <div v-for="index in 6" :key="index" class="theme-skeleton min-h-60 rounded-xl"></div>
        </div>
        <div v-else-if="products.length" class="store-grid">
          <ProductCard
            v-for="product in products"
            :key="product.id"
            :product="product"
            @click="goToProduct"
            @quick-buy="openQuickBuy"
          />
        </div>
        <p v-else class="rounded-xl border border-dashed p-8 text-center text-sm text-muted-foreground">
          {{ t('products.empty') }}
        </p>
      </section>

      <section v-if="helpRoute && posts.length">
        <div class="section-heading">
          <h2>{{ t('storefront.help') }}</h2>
          <router-link :to="helpRoute">
            {{ t('storefront.viewHelp') }}<ArrowRight class="size-4" aria-hidden="true" />
          </router-link>
        </div>
        <div class="store-grid">
          <router-link
            v-for="post in posts"
            :key="post.id"
            :to="{ name: 'blog-detail', params: { slug: post.slug } }"
            class="group flex min-h-42 flex-col rounded-xl border bg-card p-5 transition-colors hover:border-sky-600/50"
          >
            <div class="flex items-center gap-2 text-xs text-muted-foreground">
              <component :is="post.type === 'notice' ? Bell : BookOpen" class="size-4" aria-hidden="true" />
              {{ post.type === 'notice' ? t('nav.notice') : t('storefront.help') }}
            </div>
            <h3 class="mt-3 line-clamp-2 text-base font-bold group-hover:text-sky-700 dark:group-hover:text-sky-300">
              {{ getLocalizedText(post.title) }}
            </h3>
            <p v-if="getLocalizedText(post.summary)" class="mt-2 line-clamp-2 text-sm text-muted-foreground">
              {{ getLocalizedText(post.summary) }}
            </p>
            <div class="mt-auto flex flex-wrap items-center justify-between gap-2 pt-4 text-xs text-muted-foreground">
              <time v-if="post.published_at" :datetime="post.published_at">{{ formatDate(post.published_at) }}</time>
              <span class="ml-auto inline-flex items-center gap-1 font-semibold text-sky-700 dark:text-sky-300">
                {{ t('storefront.readArticle') }}<ArrowRight class="size-3.5" aria-hidden="true" />
              </span>
            </div>
          </router-link>
        </div>
      </section>
    </div>

    <ProductQuickBuy
      v-if="quickBuyProduct"
      :product="quickBuyProduct"
      :visible="quickBuyVisible"
      @update:visible="quickBuyVisible = $event"
    />
    <AnnouncementModal
      v-if="activeAnnouncement"
      :announcement="activeAnnouncement"
      :visible="announcementVisible"
      @update:visible="announcementVisible = $event"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ArrowRight, Bell, BookOpen, ClipboardList, PackageCheck, Search, Wallet } from 'lucide-vue-next'
import { categoryAPI, postAPI, productAPI } from '../api'
import AnnouncementModal from '../components/AnnouncementModal.vue'
import ProductCard from '../components/ProductCard.vue'
import ProductCatalog from '../components/ProductCatalog.vue'
import ProductQuickBuy from '../components/ProductQuickBuy.vue'
import { useAnnouncement, type HomeAnnouncement } from '../composables/useAnnouncement'
import { useFooterConfig } from '../composables/useFooterConfig'
import { useNavConfig } from '../composables/useNavConfig'
import { usePageSeo } from '../composables/usePageSeo'
import { useLocalized } from '../composables/useProduct'
import { useAppStore } from '../stores/app'
import { buildCategoryGroups, type PublicCategory } from '../utils/category'

interface HelpPost {
  id: number
  slug: string
  type?: string
  title?: unknown
  summary?: unknown
  published_at?: string
}

const route = useRoute()
const router = useRouter()
const { t, locale } = useI18n()
const { getLocalizedText } = useLocalized()
const { brandSiteName, brandDescription } = useFooterConfig()
const { blogEnabled, noticeEnabled } = useNavConfig()
const appStore = useAppStore()
const { shouldShow } = useAnnouncement()

const isHome = computed(() => route.name === 'home')
const helpRoute = computed(() => blogEnabled.value ? '/blog' : noticeEnabled.value ? '/notice' : '')
const seoCategoryName = ref('')
const orderHints = [
  { label: 'storefront.deliveryHint', icon: PackageCheck },
  { label: 'storefront.guestOrderHint', icon: ClipboardList },
  { label: 'storefront.pricingHint', icon: Wallet },
]

const productsLoading = ref(true)
const featuredProductSlugs = [
  'chatgpt-plus-9',
  'chatgpt-plus-50-off',
  'chatgpt-pro-100-12',
  'chatgpt-pro-200-17',
  'chatgpt-plan-upgrade',
  'upstream-3-24-1795974401796',
]
const catalogProducts = ref<any[]>([])
const products = computed(() => {
  const bySlug = new Map(catalogProducts.value.map((product) => [product.slug, product]))
  const featured = featuredProductSlugs.flatMap((slug) => {
    const product = bySlug.get(slug)
    return product ? [product] : []
  })
  const featuredSlugs = new Set(featured.map((product) => product.slug))
  return [...featured, ...catalogProducts.value.filter((product) => !featuredSlugs.has(product.slug))].slice(0, 6)
})
const categories = ref<PublicCategory[]>([])
const listedCategories = computed(() => buildCategoryGroups(categories.value)
  .filter((category) => category.slug && getLocalizedText(category.name)))
const posts = ref<HelpPost[]>([])

const searchQuery = ref('')
const searchProducts = () => {
  const keyword = searchQuery.value.trim()
  router.push({ name: 'products', query: keyword ? { q: keyword } : {} })
}

const quickBuyProduct = ref<any>(null)
const quickBuyVisible = ref(false)
const openQuickBuy = (product: any) => {
  quickBuyProduct.value = product
  quickBuyVisible.value = true
}
const goToProduct = (slug: string) => router.push({ name: 'product-detail', params: { slug } })
const formatDate = (dateString: string) => new Date(dateString).toLocaleDateString(locale.value)

const activeAnnouncement = ref<HomeAnnouncement | null>(null)
const announcementVisible = ref(false)

const loadProducts = async () => {
  try {
    const response = await productAPI.list({ page: 1, page_size: 24 })
    catalogProducts.value = response.data.data || []
  } catch (error) {
    console.error('Failed to load products:', error)
  } finally {
    productsLoading.value = false
  }
}

const loadCategories = async () => {
  try {
    const response = await categoryAPI.list()
    categories.value = response.data.data || []
  } catch (error) {
    console.error('Failed to load categories:', error)
  }
}

const loadPosts = async () => {
  if (!helpRoute.value) return
  const type = blogEnabled.value ? 'blog' : 'notice'
  try {
    const response = await postAPI.list({ page: 1, page_size: 3, type })
    posts.value = response.data.data || []
  } catch (error) {
    console.error('Failed to load posts:', error)
  }
}

let homeLoaded = false
watch(isHome, async (visible) => {
  if (!visible || homeLoaded) return
  homeLoaded = true
  await appStore.loadConfig()
  const announcement = appStore.config?.announcement as HomeAnnouncement | undefined
  if (announcement && shouldShow(announcement)) {
    activeAnnouncement.value = announcement
    announcementVisible.value = true
  }
  await Promise.all([loadProducts(), loadCategories(), loadPosts()])
}, { immediate: true })

usePageSeo({
  canonicalPath: () => route.path,
  title: () => isHome.value ? undefined : seoCategoryName.value || t('nav.products'),
})
</script>

<style scoped>
.store-hero {
  background: linear-gradient(120deg, #eef7ff, #f7faff 64%, #eef3ff);
}

:global(.dark) .store-hero {
  background: linear-gradient(120deg, #10243a, #142030 64%, #202942);
}

.store-hero-title {
  background: linear-gradient(110deg, #1266aa 8%, #08776f);
  background-clip: text;
  color: transparent;
}

:global(.dark) .store-hero-title {
  background-image: linear-gradient(110deg, #94cfff 8%, #8ae5d6);
}

.store-primary {
  background: #1266aa;
  color: #fff;
}

.store-primary:hover {
  background: #0e568f;
}

.category-link {
  border: 1px solid var(--color-border);
  border-radius: 0.45rem;
  padding: 0.375rem 0.625rem;
  font-size: 0.8125rem;
  line-height: 1.25;
}

.category-link:hover {
  border-color: #398aca;
}

.store-grid {
  display: grid;
  gap: 1rem;
  grid-template-columns: minmax(0, 1fr);
}

@media (min-width: 560px) {
  .store-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}

@media (min-width: 900px) {
  .store-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}

.section-heading {
  align-items: baseline;
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem 1rem;
  justify-content: space-between;
  margin-bottom: 1rem;
}

.section-heading h2 {
  font-size: clamp(1.35rem, 3vw, 1.75rem);
  font-weight: 750;
}

.section-heading a {
  align-items: center;
  color: #1266aa;
  display: inline-flex;
  font-size: 0.875rem;
  font-weight: 650;
  gap: 0.375rem;
}

:global(.dark) .section-heading a {
  color: #92ceff;
}
</style>
