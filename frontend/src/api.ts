import i18n from './i18n'
import { QueryClient, useQuery } from '@tanstack/react-query'

export type Settings = {
  siteName: string
  siteTitleEnabled?: boolean
  registration: boolean
  allowNonEnglishNames: boolean
  allowLongNames: boolean
  renameEnabled: boolean
  renameCooldown: number
  nameProtection: number
  skinEnabled: boolean
  skinCooldown: number
  skinDailyLimit: number
  skinMaxBytes: number
  skinRetentionDays: number
  captcha: 'off' | 'altcha' | 'sentinel' | 'sentinel-v2'
  captchaRegister: boolean
  captchaLogin: boolean
  apiUrl: string
}
export type Model = 'classic' | 'slim'
export type PreviousNameLogin = {
  previousName: string
  expiresAt: string
}
export type User = {
  id: number
  username: string
  uuid: string
  skin: string
  model: Model
  root: boolean
  version: number
  mustChange: boolean
  mfa: boolean
  permissions: string[]
  createdAt: string
  renamedAt: string | null
  skinAt: string | null
  bannedUntil: string | null
}
export type LoginResponse = User & {
  previousNameLogin?: PreviousNameLogin
}
type NoticeState = {
  userId: number
  currentName: string
  notice: PreviousNameLogin
} | null
let pendingPreviousNameNotice: NoticeState = null
const noticeListeners = new Set<() => void>()
function emitNotice() {
  for (const listener of noticeListeners) listener()
}
export function setPreviousNameNotice(user: User, notice?: PreviousNameLogin) {
  pendingPreviousNameNotice = notice ? { userId: user.id, currentName: user.username, notice } : null
  emitNotice()
}
export function clearPreviousNameNotice() {
  if (!pendingPreviousNameNotice) return
  pendingPreviousNameNotice = null
  emitNotice()
}
export function getPreviousNameNotice() {
  return pendingPreviousNameNotice
}
export function subscribePreviousNameNotice(listener: () => void) {
  noticeListeners.add(listener)
  return () => {
    noticeListeners.delete(listener)
  }
}
export const queryClient = new QueryClient({
  defaultOptions: { queries: { retry: false, staleTime: 15000 } },
})

export class APIError extends Error {
  constructor(
    readonly code: string,
    readonly status: number = 0,
  ) {
    super(i18n.t(`errors.${code}`, { defaultValue: i18n.t('errors.unknown') }))
  }
}
let promptForReauth: (() => Promise<void>) | undefined
export function setReauthHandler(handler?: () => Promise<void>) {
  promptForReauth = handler
}
let reauth: Promise<void> | undefined
export function reauthenticate(): Promise<void> {
  if (!promptForReauth) return Promise.reject(new APIError('reauth_required', 403))
  reauth ??= promptForReauth().finally(() => {
    reauth = undefined
  })
  return reauth
}
export async function api<T = void>(path: string, options: RequestInit = {}, retry = true): Promise<T> {
  const headers = new Headers(options.headers)
  if (options.method && options.method !== 'GET') headers.set('X-HYC', '1')
  if (typeof options.body === 'string') headers.set('Content-Type', 'application/json')
  const res = await fetch('/api/v1' + path, {
    ...options,
    headers,
    cache: 'no-store',
    credentials: 'same-origin',
  }).catch(() => {
    throw new APIError('network')
  })
  if (res.status === 204) return undefined as T
  const data = await res.json().catch(() => null)
  if (!res.ok || !data) {
    const code = data?.error || (res.status >= 500 ? 'network' : 'unknown')
    if (code === 'reauth_required' && retry && path !== '/me/reauth') {
      await reauthenticate()
      return api<T>(path, options, false)
    }
    if (code === 'unauthorized' && path !== '/me') endSession()
    if (['forbidden', 'mfa_required', 'change_required'].includes(code) && path !== '/me')
      void queryClient.invalidateQueries({ queryKey: ['me'] })
    throw new APIError(code, res.status)
  }
  return data
}
export function submit<T = void>(path: string, body: object = {}, method = 'POST') {
  return api<T>(path, { method, body: JSON.stringify(body) })
}
export function updateUser(user: User | null) {
  if (!user || (pendingPreviousNameNotice && user.id !== pendingPreviousNameNotice.userId)) {
    clearPreviousNameNotice()
  }
  queryClient.setQueryData(['me'], user)
}
export function endSession() {
  clearPreviousNameNotice()
  queryClient.clear()
  updateUser(null)
}
export function useConfig() {
  return useQuery({ queryKey: ['config'], queryFn: () => api<Settings>('/config') })
}
export function userQuery() {
  return {
    queryKey: ['me'],
    queryFn: async () => {
      try {
        return await api<User>('/me')
      } catch (e) {
        if (e instanceof APIError && e.status === 401) return null
        throw e
      }
    },
  }
}
