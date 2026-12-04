import { userApi } from './client'
export interface TeamMember {
 id: number; team_id: number; user_id: number; email: string; status: 'invited' | 'active' | 'disabled'; can_purchase: boolean; spend_limit: string; used_amount: string; remaining_amount: string; currency: string; version: number; invitation_id: string; invitation_expires_at: string; accepted_at: string | null; team_name: string; owner_id: number
}
export interface TeamOverview {
 owned_team: { id: number; owner_id: number; name: string } | null
 members: TeamMember[]; memberships: TeamMember[]; invitations: TeamMember[]
 audit: { id: number; member_id: number; actor_user_id: number; action: string; before: string; after: string; created_at: string }[]
 requires_reauthentication: boolean
}
const options = { silentBusinessError: true }
export const accountTeamAPI = {
 overview: () => userApi.get('/me/team', options),
 create: (name: string) => userApi.post('/me/team', { name }, options),
 invite: (email: string, spend_limit: string, can_purchase: boolean) => userApi.post('/me/team/members', { email, spend_limit, can_purchase }, options),
 update: (id: number, patch: { spend_limit: string; can_purchase: boolean; enabled: boolean; version: number }) => userApi.patch(`/me/team/members/${id}`, patch, options),
 accept: (id: string) => userApi.post(`/me/team/invitations/${encodeURIComponent(id)}/accept`, {}, options),
 wallet: (teamID: number) => userApi.get('/me/team/wallet', { ...options, params: { team_id: teamID } }),
 orderWallet: (orderNo: string) => userApi.get(`/me/team/order-wallet/${encodeURIComponent(orderNo)}`, options),
}
