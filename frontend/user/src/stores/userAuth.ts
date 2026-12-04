import { defineStore } from 'pinia'
import { ref, computed, onScopeDispose } from 'vue'
import { useRouter } from 'vue-router'
import { userAuthAPI } from '../api'
import { userProfileAPI } from '../api/user'
import { passkeyAPI } from '../api/passkey'
import { getPasskey } from '../utils/passkey'
import { userApi } from '../api/client'

export const useUserAuthStore = defineStore('user-auth', () => {
    const router = useRouter()

    const token = ref<string>(localStorage.getItem('user_token') || '')
    const storedUser = localStorage.getItem('user_profile')
    let parsedUser = null
    try {
        if (storedUser && storedUser !== 'undefined') {
            parsedUser = JSON.parse(storedUser)
        }
    } catch (e) {
        console.error('Failed to parse user profile from localStorage', e)
        localStorage.removeItem('user_profile')
    }
    const user = ref<any>(parsedUser)
    const loading = ref(false)

    // 2FA 挑战中间状态（不持久化到 localStorage）
    const challengeToken = ref<string>('')
    const challengeExpiresAt = ref<string>('')
    // 邀请制下第三方新用户的待补邀请码票据（不持久化，后端 10 分钟有效）
    const inviteTicket = ref<string>('')

    const isAuthenticated = computed(() => !!token.value)
    let authRevision = 0

    const syncStoredAuth = () => {
        const storedToken = localStorage.getItem('user_token') || ''
        if (storedToken !== token.value) {
            authRevision++
            challengeToken.value = ''
            challengeExpiresAt.value = ''
            inviteTicket.value = ''
        }
        token.value = storedToken
        try { user.value = storedToken ? JSON.parse(localStorage.getItem('user_profile') || 'null') : null }
        catch { user.value = null }
    }
    const onStorage = (event: StorageEvent) => {
        if (event.storageArea && event.storageArea !== localStorage) return
        if (event.key === null || event.key === 'user_token' || event.key === 'user_profile') syncStoredAuth()
    }
    window.addEventListener('storage', onStorage)
    window.addEventListener('user-auth-storage-change', syncStoredAuth)
    onScopeDispose(() => {
        window.removeEventListener('storage', onStorage)
        window.removeEventListener('user-auth-storage-change', syncStoredAuth)
    })

    const beginAuthentication = () => {
        const revision = ++authRevision
        const activeToken = token.value
        return () => {
            if (revision !== authRevision || token.value !== activeToken || (localStorage.getItem('user_token') || '') !== activeToken) {
                throw new DOMException('Login session changed', 'AbortError')
            }
        }
    }

    const setToken = (newToken: string) => {
        token.value = newToken
        localStorage.setItem('user_token', newToken)
    }

    const setUser = (newUser: any) => {
        user.value = newUser
        localStorage.setItem('user_profile', JSON.stringify(newUser))
    }

    const clearAuth = () => {
        authRevision++
        token.value = ''
        user.value = null
        challengeToken.value = ''
        challengeExpiresAt.value = ''
        inviteTicket.value = ''
        localStorage.removeItem('user_token')
        localStorage.removeItem('user_profile')
    }

    const clearAuthForToken = (expectedToken: string, redirect?: string) => {
        if (!expectedToken || token.value !== expectedToken || localStorage.getItem('user_token') !== expectedToken) {
            syncStoredAuth()
            return false
        }
        clearAuth()
        if (redirect) void router.push(redirect)
        return true
    }

    const sendVerifyCode = async (payload: any) => {
        loading.value = true
        try {
            await userAuthAPI.sendVerifyCode(payload)
            return true
        } finally {
            loading.value = false
        }
    }

    const register = async (payload: any) => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.register(payload)
            checkActive()
            const { token: accessToken, user: userData } = response.data.data
            if (accessToken) {
                setToken(accessToken)
            }
            if (userData) {
                setUser(userData)
            }
            return true
        } finally {
            loading.value = false
        }
    }

    const clearChallenge = () => {
        challengeToken.value = ''
        challengeExpiresAt.value = ''
    }

    const login = async (payload: any) => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.login(payload)
            checkActive()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const passkeyLogin = async (rememberMe: boolean, signal: AbortSignal) => {
        if (loading.value) throw new Error('login_in_progress')
        const checkSession = beginAuthentication()
        loading.value = true
        const checkActive = () => {
            signal.throwIfAborted()
            checkSession()
        }
        try {
            const response = await passkeyAPI.loginOptions(rememberMe)
            checkActive()
            const data = response.data.data
            const credential = await getPasskey(data.public_key, signal)
            checkActive()
            const result = await passkeyAPI.loginVerify(data.ceremony_id, credential)
            checkActive()
            return handleLoginResponse(result.data.data)
        } finally {
            loading.value = false
        }
    }

    const replaceSessionToken = (expectedToken: string, replacement: unknown) => {
        if (!expectedToken || token.value !== expectedToken || localStorage.getItem('user_token') !== expectedToken || typeof replacement !== 'string' || !replacement) return false
        setToken(replacement)
        return true
    }

    const verify2FA = async (payload: { code?: string; recovery_code?: string }) => {
        if (!challengeToken.value) {
            throw new Error('challenge_token_missing')
        }
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.verify2FA({
                challenge_token: challengeToken.value,
                ...payload,
            })
            const data = response.data.data || {}
            checkActive()
            const { token: accessToken, user: userData } = data
            setToken(accessToken)
            setUser(userData)
            clearChallenge()
            return true
        } finally {
            loading.value = false
        }
    }

    const handleLoginResponse = (data: any): { requiresTotp: boolean; inviteRequired?: boolean } => {
        if (data?.invite_required) {
            inviteTicket.value = data.invite_ticket || ''
            return { requiresTotp: false, inviteRequired: true }
        }
        if (data?.requires_totp) {
            challengeToken.value = data.challenge_token || ''
            challengeExpiresAt.value = data.challenge_expires_at || ''
            return { requiresTotp: true }
        }
        clearChallenge()
        const { token: accessToken, user: userData } = data || {}
        setToken(accessToken)
        setUser(userData)
        return { requiresTotp: false }
    }

    const telegramLogin = async (payload: any) => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.telegramLogin(payload)
            checkActive()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const telegramOidcLogin = async (payload: { code: string; state: string }) => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.telegramOidcCallback(payload)
            checkActive()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const telegramMiniAppLogin = async (initData: string) => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.telegramMiniAppLogin({ init_data: initData })
            checkActive()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const googleLogin = async (credential: string) => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.googleLogin({ credential })
            checkActive()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const googleRedirectLogin = async () => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.googleRedirectExchange()
            checkActive()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const clearInviteTicket = () => {
        inviteTicket.value = ''
    }

    const completeInviteRegistration = async (inviteCode: string) => {
        const checkActive = beginAuthentication()
        loading.value = true
        try {
            const response = await userAuthAPI.completeInviteRegistration({
                invite_ticket: inviteTicket.value,
                invite_code: inviteCode,
            })
            checkActive()
            clearInviteTicket()
            return handleLoginResponse(response.data.data)
        } finally {
            loading.value = false
        }
    }

    const forgotPassword = async (payload: any) => {
        loading.value = true
        try {
            await userAuthAPI.forgotPassword(payload)
            return true
        } finally {
            loading.value = false
        }
    }

    const syncUserProfile = (profile: {
        id?: number
        email?: string
        nickname?: string
        locale?: string
        email_verified_at?: string | null
        email_change_mode?: 'bind_only' | 'change_with_old_and_new'
        password_change_mode?: 'set_without_old' | 'change_with_old'
    }) => {
        const nextUser = { ...(user.value || {}), ...profile }
        setUser(nextUser)
    }

    const revokeOtherSessions = async () => {
        const activeToken = token.value
        if (!activeToken) return false

        if (localStorage.getItem('user_token') !== activeToken) { syncStoredAuth(); return false }
        const response = await userProfileAPI.revokeOtherSessions(activeToken)
        const replacement = response.data.data?.token
        return replaceSessionToken(activeToken, replacement)
    }

    const logout = async (redirect = '/auth/login') => {
        const activeToken = token.value
        if (!activeToken || localStorage.getItem('user_token') !== activeToken) {
            syncStoredAuth()
            return false
        }
        // Capture the actual credential before clearing it. A delayed response
        // must never revoke or clear a later login in this or another tab.
        const pending = userApi.post('/auth/logout', {}, {
            headers: { Authorization: `Bearer ${activeToken}` }, silentBusinessError: true,
        })
        clearAuthForToken(activeToken, redirect)
        try { await pending; return true } catch { return false }
    }

    return {
        token,
        user,
        loading,
        challengeToken,
        challengeExpiresAt,
        inviteTicket,
        isAuthenticated,
        sendVerifyCode,
        register,
        login,
        passkeyLogin,
        replaceSessionToken,
        clearAuthForToken,
        verify2FA,
        clearChallenge,
        telegramLogin,
        telegramOidcLogin,
        telegramMiniAppLogin,
        googleLogin,
        googleRedirectLogin,
        clearInviteTicket,
        completeInviteRegistration,
        forgotPassword,
        syncUserProfile,
        revokeOtherSessions,
        logout,
    }
})
