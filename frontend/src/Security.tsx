import { useEffect, useState, useSyncExternalStore } from 'react'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { QRCodeSVG } from 'qrcode.react'
import { toast } from 'sonner'
import { KeyRound, Monitor, ShieldCheck, Gamepad2, type LucideIcon } from 'lucide-react'
import { ActionForm, CurrentPassword, NewPassword, OTP, CopyButton, ErrorBox } from './Controls'
import {
  api,
  APIError,
  clearPreviousNameNotice,
  getPreviousNameNotice,
  submit,
  subscribePreviousNameNotice,
  updateUser,
  queryClient,
  endSession,
  setReauthHandler,
  type Settings,
  type User,
} from './api'
import { Button } from '@/components/ui/button'
import { Card, CardContent } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog'

type Fields = Record<string, string>
type Device = { id: string; ip: string; device: string; createdAt: string; current: boolean }
type Action = 'passwordChange' | 'mfa' | 'createApp' | 'revoke' | 'allDevices' | 'removeDevice'
type Reauth = { resolve: () => void; reject: (e: Error) => void }
export function PreviousNameDialog({ user }: { user?: User | null }) {
  const { t, i18n } = useTranslation()
  const pending = useSyncExternalStore(subscribePreviousNameNotice, getPreviousNameNotice)
  const visible = !!pending && !!user && pending.userId === user.id
  const expiresAt = pending ? new Date(pending.notice.expiresAt) : null
  const formattedExpiresAt =
    expiresAt && !Number.isNaN(expiresAt.getTime())
      ? expiresAt.toLocaleString(i18n.language)
      : pending?.notice.expiresAt ?? ''
  return (
    <Dialog
      open={visible}
      onOpenChange={(open) => {
        if (!open) clearPreviousNameNotice()
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('previousName.title')}</DialogTitle>
          <DialogDescription>
            {t('previousName.description', { previousName: pending?.notice.previousName ?? '' })}
          </DialogDescription>
        </DialogHeader>
        {pending && (
          <div className="space-y-4">
            <div className="flex items-center justify-between gap-3 rounded-lg border bg-muted/50 px-3.5 py-3">
              <div className="min-w-0">
                <p className="text-xs text-muted-foreground">{t('previousName.newUsername')}</p>
                <p className="break-all font-mono text-base font-semibold">{pending.currentName}</p>
              </div>
              <CopyButton value={pending.currentName} label={t('copy')} />
            </div>
            <ul className="space-y-1.5 text-sm text-muted-foreground">
              <li>{t('previousName.graceUntil', { date: formattedExpiresAt })}</li>
              <li>{t('previousName.nextLogin')}</li>
              <li>{t('previousName.launcherOnlyNew')}</li>
            </ul>
          </div>
        )}
        <DialogFooter>
          <Button onClick={() => clearPreviousNameNotice()}>{t('previousName.acknowledge')}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
export function VerifyIdentity() {
  const { t } = useTranslation()
  const [pending, set] = useState<Reauth>()
  useEffect(() => {
    setReauthHandler(() => new Promise((resolve, reject) => set({ resolve, reject })))
    return () => setReauthHandler()
  }, [])
  return (
    <Dialog
      open={!!pending}
      onOpenChange={(open) => {
        if (!open) {
          pending?.reject(new APIError('reauth_required'))
          set(undefined)
        }
      }}
    >
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t('verify')}</DialogTitle>
          <DialogDescription>{t('reauth')}</DialogDescription>
        </DialogHeader>
        <ActionForm
          submitLabel={t('verify')}
          action={async ({ password, otp }) => {
            await submit('/me/reauth', { password, otp })
            pending?.resolve()
            set(undefined)
          }}
        >
          <CurrentPassword />
          <OTP />
        </ActionForm>
      </DialogContent>
    </Dialog>
  )
}

function summarizeDevice(ua: string) {
  if (!ua) return 'Unknown'
  const os = /Windows/i.test(ua)
    ? 'Windows'
    : /Mac OS X|Macintosh/i.test(ua)
      ? 'macOS'
      : /Android/i.test(ua)
        ? 'Android'
        : /iPhone|iPad|iOS/i.test(ua)
          ? 'iOS'
          : /Linux/i.test(ua)
            ? 'Linux'
            : ''
  const browser = /Edg\//i.test(ua)
    ? 'Edge'
    : /HeadlessChrome/i.test(ua)
      ? 'Headless Chrome'
      : /Chrome\//i.test(ua)
        ? 'Chrome'
        : /Firefox\//i.test(ua)
          ? 'Firefox'
          : /Safari\//i.test(ua)
            ? 'Safari'
            : ''
  if (browser && os) return `${browser} · ${os}`
  return browser || os || ua
}

function SecurityForm({
  action,
  user,
  device,
  close,
}: {
  action: Action
  user: User
  device?: Device
  close: () => void
}) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [mfa, setMfa] = useState<{ secret: string; uri: string }>()
  const [app, setApp] = useState('')
  const run = async ({ password, otp }: Fields) => {
    switch (action) {
      case 'mfa':
        if (user.mfa) updateUser(await submit<User>('/me/mfa', { password, otp }, 'DELETE'))
        else if (!mfa) {
          setMfa(await submit('/me/mfa', { password }))
          return
        } else updateUser(await submit<User>('/me/mfa', { otp }, 'PUT'))
        void queryClient.invalidateQueries({ queryKey: ['sessions'] })
        break
      case 'createApp':
        setApp((await submit<{ password: string }>('/me/app-password', { password, otp })).password)
        return
      case 'revoke':
        await api('/me/app-password', { method: 'DELETE' })
        break
      case 'allDevices':
      case 'removeDevice':
        await api('/me/sessions' + (action === 'removeDevice' ? '/' + encodeURIComponent(device!.id) : ''), {
          method: 'DELETE',
        })
        if (action === 'allDevices' || device?.current) {
          endSession()
          navigate('/login')
          return
        }
        void queryClient.invalidateQueries({ queryKey: ['sessions'] })
        break
    }
    toast.success(t('done'))
    close()
  }
  if (app)
    return (
      <div className="grid min-w-0 gap-4">
        <p>{t('once')}</p>
        <code className="select-all break-all rounded-md bg-muted p-4">{app}</code>
        <CopyButton label={t('copy')} value={app} />
      </div>
    )
  const remove = ['allDevices', 'removeDevice', 'revoke'].includes(action)
  return (
    <ActionForm
      key={String(!!mfa)}
      action={run}
      submitLabel={t(action === 'mfa' && user.mfa ? 'disable' : 'confirm')}
      danger={remove || (action === 'mfa' && user.mfa)}
    >
      {remove && (
        <p>
          {device?.device} {t('revokeNote')}
        </p>
      )}
      {action === 'mfa' &&
        (mfa ? (
          <>
            <p className="text-sm">{t('scan')}</p>
            <QRCodeSVG value={mfa.uri} size={185} marginSize={3} className="mx-auto rounded-md" />
            <code className="select-all break-all text-center text-sm">{mfa.secret}</code>
            <OTP />
          </>
        ) : (
          <>
            <CurrentPassword />
            {user.mfa && <OTP />}
          </>
        ))}
      {action === 'createApp' && (
        <>
          <CurrentPassword />
          <OTP />
        </>
      )}
    </ActionForm>
  )
}
export function Security({ user }: { user: User; config?: Settings }) {
  const { t, i18n } = useTranslation()
  const [action, select] = useState<Action>()
  const [device, setDevice] = useState<Device>()
  const sessions = useQuery({
    queryKey: ['sessions', user.id],
    queryFn: () => api<{ items: Device[] }>('/me/sessions'),
    enabled: !user.mustChange,
  })
  const row = (
    Icon: LucideIcon,
    heading: string,
    note: string,
    task: Action,
    label: string,
    disabled = false,
  ) => (
    <div className="flex flex-wrap items-start gap-3.5 py-5 first:pt-0 last:pb-0">
      <div className="rounded-md border bg-muted/60 p-2 text-muted-foreground">
        <Icon className="size-4" />
      </div>
      <div className="min-w-40 flex-1 space-y-1">
        <h2 className="text-sm font-semibold">{t(heading)}</h2>
        <p className="text-sm leading-relaxed break-words text-muted-foreground">{note}</p>
      </div>
      <div className="flex flex-wrap items-center gap-2">
        {task === 'createApp' && (
          <Button variant="ghost" size="sm" onClick={() => select('revoke')}>
            {t('revoke')}
          </Button>
        )}
        <Button variant="outline" size="sm" disabled={disabled} onClick={() => select(task)}>
          {t(label)}
        </Button>
      </div>
    </div>
  )
  if (user.mustChange)
    return (
      <Card className="mx-auto max-w-md">
        <CardContent className="space-y-5">
          <h1 className="text-2xl font-bold">{t('passwordChange')}</h1>
          <p className="text-sm text-muted-foreground">{t('mustChange')}</p>
          <PasswordWithClose />
        </CardContent>
      </Card>
    )
  return (
    <div className="space-y-6">
      <h1 className="text-2xl font-semibold tracking-tight sm:text-3xl">{t('security')}</h1>
      <Card>
        <CardContent className="divide-y">
          {row(KeyRound, 'password', t('passwordNote'), 'passwordChange', 'passwordChange')}
          {row(
            ShieldCheck,
            'mfa',
            t('mfaNote'),
            'mfa',
            user.mfa ? 'disable' : 'enable',
            user.mfa && (user.root || !!user.permissions?.length),
          )}
          {user.mfa && !user.root && row(Gamepad2, 'app', t('appNote'), 'createApp', 'createApp')}
        </CardContent>
      </Card>
      <Card>
        <CardContent>
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
            <h2 className="text-base font-semibold">{t('sessions')}</h2>
            <Button variant="outline" size="sm" onClick={() => select('allDevices')}>
              {t('allDevices')}
            </Button>
          </div>
          <ErrorBox error={sessions.error} />
          <ul className="divide-y">
            {sessions.data?.items.map((s) => (
              <li key={s.id} className="flex flex-wrap items-center gap-3 py-3.5 first:pt-0 last:pb-0">
                <div className="rounded-md bg-muted p-2 text-muted-foreground">
                  <Monitor className="size-4" />
                </div>
                <div className="min-w-36 flex-1">
                  <p className="text-sm font-medium break-words" title={s.device}>
                    {summarizeDevice(s.device)}
                  </p>
                  <p className="mt-0.5 font-mono text-xs break-all text-muted-foreground">
                    {s.ip} · {new Date(s.createdAt).toLocaleString(i18n.language)}
                  </p>
                </div>
                {s.current ? (
                  <Badge variant="secondary">{t('thisDevice')}</Badge>
                ) : (
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      setDevice(s)
                      select('removeDevice')
                    }}
                  >
                    {t('removeDevice')}
                  </Button>
                )}
              </li>
            ))}
          </ul>
        </CardContent>
      </Card>
      <Dialog
        open={!!action}
        onOpenChange={(v) => {
          if (!v) select(undefined)
        }}
      >
        <DialogContent aria-describedby={undefined}>
          <DialogHeader>
            <DialogTitle>{action && t(action)}</DialogTitle>
          </DialogHeader>
          {action &&
            (action === 'passwordChange' ? (
              <PasswordWithClose close={() => select(undefined)} />
            ) : (
              <SecurityForm
                user={user}
                action={action}
                device={action === 'removeDevice' ? device : undefined}
                close={() => select(undefined)}
              />
            ))}
        </DialogContent>
      </Dialog>
    </div>
  )
}
function PasswordWithClose({ close }: { close?: () => void }) {
  const { t } = useTranslation()
  return (
    <ActionForm
      submitLabel={t('passwordChange')}
      action={async ({ password, newPassword }) => {
        updateUser(await submit<User>('/me/password', { password, newPassword }, 'PUT'))
        toast.success(t('done'))
        close?.()
        void queryClient.invalidateQueries({ queryKey: ['sessions'] })
      }}
    >
      <CurrentPassword />
      <NewPassword />
    </ActionForm>
  )
}
