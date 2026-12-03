<template>
  <footer class="border-t bg-card text-sm text-muted-foreground">
    <div class="mx-auto w-full max-w-[1140px] px-4 pb-24 pt-10 lg:pb-8">
      <div class="grid grid-cols-2 gap-x-6 gap-y-8 md:grid-cols-[1.5fr_1fr_1fr_1fr]">
        <div class="col-span-2 min-w-0 space-y-3 md:col-span-1">
          <router-link to="/" class="inline-flex items-center gap-2.5 text-lg font-extrabold tracking-tight text-foreground">
            <img v-if="brandLogo" :src="brandLogo" alt="" class="h-8 max-w-24 object-contain" />
            {{ brandSiteName }}
          </router-link>
          <p v-if="brandDescription" class="max-w-xs leading-relaxed">{{ brandDescription }}</p>
          <ul v-if="hasContact" class="space-y-2">
            <li v-if="contact?.email" class="break-all">
              <a :href="`mailto:${contact.email}`" class="footer-link">
                <Mail class="size-4 shrink-0" aria-hidden="true" />{{ contact.email }}
              </a>
            </li>
            <li v-if="contact?.telegram">
              <a :href="contact.telegram" target="_blank" rel="noopener noreferrer" class="footer-link">
                <Send class="size-4" aria-hidden="true" />Telegram
              </a>
            </li>
            <li v-if="contact?.whatsapp">
              <a :href="contact.whatsapp" target="_blank" rel="noopener noreferrer" class="footer-link">
                <MessageCircle class="size-4" aria-hidden="true" />WhatsApp
              </a>
            </li>
            <li v-if="contact?.support_url">
              <a :href="contact.support_url" :target="contact.support_url.startsWith('https://') ? '_blank' : undefined" rel="noopener noreferrer" class="footer-link">
                <Headphones class="size-4" aria-hidden="true" />{{ t('footer.supportUrl') }}
              </a>
            </li>
          </ul>
        </div>

        <div class="space-y-3">
          <h2 class="font-semibold text-foreground">{{ t('storefront.shop') }}</h2>
          <ul class="space-y-2">
            <li><router-link to="/products" class="footer-link">{{ t('nav.products') }}</router-link></li>
            <li><router-link to="/cart" class="footer-link">{{ t('navbar.cart') }}</router-link></li>
            <li v-if="userAuthStore.isAuthenticated">
              <router-link to="/me/orders" class="footer-link">{{ t('orders.title') }}</router-link>
            </li>
            <li v-else><router-link to="/guest/orders" class="footer-link">{{ t('navbar.guestOrders') }}</router-link></li>
          </ul>
        </div>

        <div class="space-y-3">
          <h2 class="font-semibold text-foreground">{{ t('storefront.resources') }}</h2>
          <ul class="space-y-2">
            <li v-if="blogEnabled"><router-link to="/blog" class="footer-link">{{ t('storefront.help') }}</router-link></li>
            <li v-if="noticeEnabled"><router-link to="/notice" class="footer-link">{{ t('nav.notice') }}</router-link></li>
            <li v-for="link in footerLinks" :key="`${link.name}-${link.url}`">
              <a v-if="link.url" :href="link.url" target="_blank" rel="noopener noreferrer" class="footer-link">{{ link.name }}</a>
              <span v-else>{{ link.name }}</span>
            </li>
          </ul>
        </div>

        <div class="space-y-3">
          <h2 class="font-semibold text-foreground">{{ t('nav.about') }}</h2>
          <ul class="space-y-2">
            <li v-if="aboutEnabled"><router-link to="/about" class="footer-link">{{ t('nav.about') }}</router-link></li>
            <li><router-link to="/privacy" class="footer-link">{{ t('footer.privacy') }}</router-link></li>
            <li><router-link to="/terms" class="footer-link">{{ t('footer.terms') }}</router-link></li>
          </ul>
        </div>
      </div>

      <div class="mt-8 flex flex-wrap items-center justify-between gap-3 border-t pt-5 text-xs">
        <p>&copy; {{ currentYear }} {{ brandSiteName }}. {{ t('footer.rights') }}</p>
        <a
          href="https://github.com/dujiao-next"
          target="_blank"
          rel="noopener noreferrer"
          class="footer-link"
          aria-label="Dujiao-Next on GitHub"
        >Dujiao-Next</a>
      </div>
    </div>
  </footer>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { Headphones, Mail, MessageCircle, Send } from 'lucide-vue-next'
import { useFooterConfig } from '../composables/useFooterConfig'
import { useNavConfig } from '../composables/useNavConfig'
import { useUserAuthStore } from '../stores/userAuth'

const { t } = useI18n()
const userAuthStore = useUserAuthStore()
const { aboutEnabled, blogEnabled, noticeEnabled } = useNavConfig()
const {
  currentYear,
  brandSiteName,
  brandLogo,
  brandDescription,
  contact,
  hasContact,
  footerLinks,
} = useFooterConfig()
</script>

<style scoped>
.footer-link {
  align-items: center;
  display: inline-flex;
  gap: 0.5rem;
}

.footer-link:hover {
  color: var(--color-foreground);
  text-decoration: underline;
}
</style>
