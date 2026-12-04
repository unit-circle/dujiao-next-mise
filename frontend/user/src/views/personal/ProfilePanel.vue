<template>
  <section class="account-profile-card" data-security-section="profile">
    <div class="account-profile-row">
      <header><div class="account-profile-title"><UserCircle :size="20" aria-hidden="true" /><h2>{{ t('personalCenter.profile.title') }}</h2></div><p>{{ t('accountConsole.profileDescription') }}</p></header>
      <form class="account-profile-form" @submit.prevent="handleSaveProfile">
        <Alert v-if="profileAlert" :variant="pageAlertVariant(profileAlert.level)" :class="pageAlertToneClass(profileAlert.level)" aria-live="polite"><AlertDescription>{{ profileAlert.message }}</AlertDescription></Alert>
        <div><Label for="account-nickname" class="mb-2 block">{{ t('personalCenter.profile.nicknameLabel') }}</Label><Input id="account-nickname" v-model="profileForm.nickname" :placeholder="t('personalCenter.profile.nicknamePlaceholder')" maxlength="32" class="h-10" /></div>
        <div><Label for="account-locale" class="mb-2 block">{{ t('personalCenter.profile.localeLabel') }}</Label><Select v-model="profileForm.locale"><SelectTrigger id="account-locale" class="h-10 w-full"><SelectValue /></SelectTrigger><SelectContent><SelectItem value="zh-CN">简体中文</SelectItem><SelectItem value="zh-TW">繁體中文</SelectItem><SelectItem value="en-US">English</SelectItem></SelectContent></Select></div>
        <Button type="submit" variant="outline" :disabled="userProfileStore.savingProfile || !profileDirty" class="justify-self-start">{{ userProfileStore.savingProfile ? t('personalCenter.profile.saving') : t('personalCenter.profile.save') }}</Button>
      </form>
    </div>
    <div class="account-profile-row account-phone-row" data-testid="account-phone">
      <header><div class="account-profile-title"><Smartphone :size="20" aria-hidden="true" /><h2>{{ t('accountConsole.phoneTitle') }}</h2><span>{{ t('accountConsole.notEnabled') }}</span></div></header>
      <p class="account-phone-unavailable">{{ t('accountConsole.phoneUnavailable') }}</p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { UserCircle, Smartphone } from 'lucide-vue-next'
import { pageAlertVariant, pageAlertToneClass, type PageAlert } from '../../utils/alerts'
import { useUserProfileStore } from '../../stores/userProfile'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Label } from '@/components/ui/label'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'

const { t } = useI18n()
const userProfileStore = useUserProfileStore()

const profileForm = reactive({
  nickname: '',
  locale: 'zh-CN',
})

const profileAlert = ref<PageAlert | null>(null)
const profileDirty = computed(() => !!profileForm.nickname.trim() && (profileForm.nickname.trim() !== (userProfileStore.profile?.nickname || '') || profileForm.locale !== (userProfileStore.profile?.locale || 'zh-CN')))

const handleSaveProfile = async () => {
  profileAlert.value = null
  const payload = {
    nickname: profileForm.nickname.trim(),
    locale: profileForm.locale,
  }
  const ok = await userProfileStore.saveProfile(payload)
  if (!ok) {
    profileAlert.value = {
      level: 'error',
      message: userProfileStore.profileError || t('personalCenter.common.saveFailed'),
    }
    return
  }
  profileAlert.value = {
    level: 'success',
    message: t('personalCenter.profile.saveSuccess'),
  }
}

watch(
  () => userProfileStore.profile,
  (profile) => {
    if (!profile) return
    profileForm.nickname = profile.nickname || ''
    profileForm.locale = profile.locale || 'zh-CN'
  },
  { immediate: true }
)
</script>

<style scoped>
.account-profile-card{border:1px solid var(--ui-border);border-radius:8px;padding:20px;background:var(--ui-bg-elevated)}.account-profile-row{display:grid;grid-template-columns:minmax(0,2fr) minmax(0,2.5fr);gap:28px}.account-profile-title{display:flex;align-items:center;gap:10px;flex-wrap:wrap}.account-profile-title>svg{box-sizing:content-box;padding:5px;border-radius:7px;background:var(--ui-bg-soft);color:var(--ui-text-secondary)}.account-profile-title h2{font-size:17px;font-weight:700}.account-profile-title span{font-size:10px;padding:3px 8px;border-radius:12px;background:var(--ui-bg-soft);color:var(--ui-text-muted)}.account-profile-row header>p{font-size:13px;color:var(--ui-text-muted);line-height:1.6;margin-top:8px}.account-profile-form{display:grid;gap:16px;min-width:0}.account-phone-row{border-top:1px solid var(--ui-border);margin-top:20px;padding-top:20px;align-items:center}.account-phone-unavailable{font-size:13px;line-height:1.6;color:var(--ui-text-muted)}
@media(max-width:1060px) and (min-width:801px){.account-profile-row{grid-template-columns:minmax(0,1fr);gap:20px}}@media(max-width:600px){.account-profile-card{padding:17px}.account-profile-row{grid-template-columns:minmax(0,1fr);gap:20px}}
</style>
