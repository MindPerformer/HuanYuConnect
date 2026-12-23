import { createElement, useEffect, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import 'altcha'
import 'altcha/i18n/zh-cn'
import 'altcha/i18n/zh-tw'
import { HardDrive, RotateCw, Save, ShieldCheck } from 'lucide-react'
import { toast } from 'sonner'
import { api, reauthenticate, type Settings } from '@/api'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { Switch } from '@/components/ui/switch'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  can,
  Denied,
  Field,
  Page,
  Panel,
  Popup,
  Status,
  useAction,
  useAdminQuery,
  errorMessage,
  type AdminProps,
} from './shared'

type Config = Settings & {
  skinStorage: string
  skinMode: 'redirect' | 'proxy'
  stores: string[]
  sentinelReady: boolean
  sentinelV2Ready: boolean
}
type AltchaWidgetElement = HTMLElement & {
  configure: (config: { fetch?: typeof fetch; hideFooter?: boolean }) => Promise<void>
}
type WidgetTestState = 'idle' | 'verifying' | 'verified' | 'error' | 'expired'
const widgetFetch: typeof fetch = async (input, init) => {
  const request = new Request(input, init)
  const url = new URL(request.url)
  if (
    request.method !== 'POST' ||
    url.origin !== location.origin ||
    !url.pathname.startsWith('/api/v1/admin/settings/sentinel/')
  ) {
    return fetch(request)
  }
  request.headers.set('X-HYC', '1')
  // Keep the original body for one retry after the admin confirms their identity.
  const response = await fetch(request.clone())
  if (response.status === 403) {
    const data = await response.clone().json().catch(() => null)
    if (data?.error === 'reauth_required') {
      await reauthenticate()
      return fetch(request)
    }
  }
  return response
}
function SentinelWidgetTest({ challenge }: { challenge: string }) {
  const { t, i18n } = useTranslation('admin')
  const [nonce, setNonce] = useState(0)
  const [state, setState] = useState<WidgetTestState>('idle')
  const hostRef = useRef<HTMLDivElement>(null)
  const theme = document.documentElement.classList.contains('dark') ? 'dark' : 'light'
  useEffect(() => {
    setState('idle')
  }, [challenge, i18n.language, nonce])
  useEffect(() => {
    const widget = hostRef.current?.querySelector('altcha-widget') as AltchaWidgetElement | null
    if (!widget) return
    let disposed = false
    const applyConfig = () => {
      if (disposed || typeof widget.configure !== 'function') return
      void widget.configure({ fetch: widgetFetch, hideFooter: true })
    }
    applyConfig()
    void customElements.whenDefined('altcha-widget').then(applyConfig)
    const onVerified = () => setState('verified')
    const onExpired = () => setState('expired')
    const onStateChange = (event: Event) => {
      const next = (event as CustomEvent<{ state?: string }>).detail?.state
      if (next === 'verified') setState('verified')
      else if (next === 'verifying') setState('verifying')
      else if (next === 'error') setState('error')
      else if (next === 'expired') setState('expired')
    }
    widget.addEventListener('load', applyConfig)
    widget.addEventListener('verified', onVerified)
    widget.addEventListener('expired', onExpired)
    widget.addEventListener('statechange', onStateChange)
    return () => {
      disposed = true
      widget.removeEventListener('load', applyConfig)
      widget.removeEventListener('verified', onVerified)
      widget.removeEventListener('expired', onExpired)
      widget.removeEventListener('statechange', onStateChange)
    }
  }, [challenge, i18n.language, nonce])
  return (
    <Panel
      title={
        <>
          <ShieldCheck className="size-4" />
          {t('settings.sentinelV2TestTitle')}
        </>
      }
      description={t('settings.sentinelV2TestHint')}
    >
      <div ref={hostRef} className="space-y-3">
        {createElement('altcha-widget', {
          key: `${challenge}:${i18n.language}:${nonce}`,
          challenge,
          configuration: JSON.stringify({ hideFooter: true }),
          language: i18n.language.toLowerCase(),
          theme,
        })}
        <div className="flex flex-wrap items-center gap-3">
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              setState('idle')
              setNonce((n) => n + 1)
            }}
          >
            <RotateCw />
            {t('settings.retryWidget')}
          </Button>
          {state === 'verified' && (
            <p role="status" className="text-sm font-medium text-foreground">
              {t('settings.sentinelV2Verified')}
            </p>
          )}
          {state === 'error' && (
            <p role="alert" className="text-sm text-destructive">
              {t('settings.sentinelV2Failed')}
            </p>
          )}
          {state === 'expired' && (
            <p role="alert" className="text-sm text-destructive">
              {t('settings.sentinelV2Expired')}
            </p>
          )}
        </div>
      </div>
    </Panel>
  )
}
class DownloadError extends Error {}
type TestResponse = { sample: boolean; url: string; redirect: boolean; crossIP: boolean; publicOnly?: boolean }
function StorageTest({ storage, mode }: { storage: string; mode: string }) {
  const { t } = useTranslation('admin')
  const check = useMutation({
    mutationFn: async () => {
      const result = await api<TestResponse>('/admin/storage/test', {
        method: 'POST',
        body: JSON.stringify({ storage, mode }),
      })
      if (!result.sample || !result.redirect)
        return { sample: result.sample, redirect: result.redirect, crossIP: false }
      try {
        const response = await fetch(result.url, {
          redirect: result.publicOnly ? 'error' : 'follow',
          credentials: 'omit',
          cache: 'no-store',
          referrerPolicy: 'no-referrer',
          signal: AbortSignal.timeout(15000),
        })
        if (!response.ok) throw new Error()
        const blob = await response.blob()
        const header = new Uint8Array(await blob.slice(0, 8).arrayBuffer())
        if (![137, 80, 78, 71, 13, 10, 26, 10].every((byte, i) => byte === header[i])) throw new Error()
        const image = await createImageBitmap(blob)
        image.close()
      } catch {
        throw new DownloadError()
      }
      return { sample: true, redirect: true, crossIP: result.crossIP }
    },
  })
  return (
    <div className="space-y-2">
      <Button type="button" variant="outline" disabled={check.isPending} onClick={() => check.mutate()}>
        <HardDrive />
        {check.isPending ? t('settings.testing') : t('settings.testStorage')}
      </Button>
      {check.isSuccess && (
        <p role="status" className="text-sm text-muted-foreground">
          {!check.data.sample
            ? t('settings.connected')
            : !check.data.redirect
              ? t('settings.readback')
              : check.data.crossIP
                ? t('settings.directSuccess')
                : t('settings.crossIpPending')}
        </p>
      )}
      {check.error && (
        <p role="alert" className="text-sm text-destructive">
          {check.error instanceof DownloadError ? t('settings.downloadError') : errorMessage(check.error)}
        </p>
      )}
    </div>
  )
}
function formatHint(key: string, value: number) {
  if (!Number.isFinite(value) || value < 0) return ''
  if (key === 'skinMaxBytes') return `${(value / 1024).toFixed(value % 1024 === 0 ? 0 : 1)} KiB`
  if (key === 'skinRetentionDays') return `${value} d`
  if (key === 'skinDailyLimit') return ''
  if (value === 0) return '0 s'
  if (value % 86400 === 0) return `${value / 86400} d`
  if (value % 3600 === 0) return `${value / 3600} h`
  if (value % 60 === 0) return `${value / 60} min`
  return `${value} s`
}

function Editor({ user, source }: AdminProps & { source: Config }) {
  const { t } = useTranslation('admin'),
    client = useQueryClient()
  const [edits, setEdits] = useState<Partial<Config>>({})
  const [daysDraft, setDaysDraft] = useState<string>()
  const config = { ...source, ...edits }
  function set<K extends keyof Config>(field: K, value: Config[K]) {
    const next = { ...edits, [field]: value }
    if (source[field] === value) delete next[field]
    setEdits(next)
  }
  const save = useAction(
    () => api('/admin/settings', { method: 'PATCH', body: JSON.stringify(edits) }),
    () => {
      setEdits({})
      setDaysDraft(undefined)
      void client.invalidateQueries({ queryKey: ['config'] })
      void client.invalidateQueries({ queryKey: ['skin'] })
    },
  )
  const sentinel = useMutation({
    mutationFn: () => api('/admin/settings/sentinel/test', { method: 'POST', body: '{}' }),
    onSuccess: () => toast.success(t('settings.sentinelConnected')),
    onError: (error) => toast.error(errorMessage(error)),
  })
  const general = can(user, 'settings.general'),
    security = can(user, 'settings.security'),
    storage = can(user, 'settings.storage')
  const toggle = (
    key:
      | 'siteTitleEnabled'
      | 'registration'
      | 'allowNonEnglishNames'
      | 'allowLongNames'
      | 'renameEnabled'
      | 'skinEnabled'
      | 'captchaLogin'
      | 'captchaRegister',
    label: string,
    description?: string,
  ) => (
    <div className="flex items-center justify-between gap-4">
      <Label htmlFor={key}>{label}</Label>
      <Switch
        id={key}
        aria-describedby={description}
        checked={Boolean(config[key])}
        onCheckedChange={(value) => set(key, value)}
      />
    </div>
  )
  const wholeDays = Number.isFinite(config.nameProtection) && config.nameProtection % 86400 === 0
  const formattedDays = Number.isFinite(config.nameProtection)
    ? config.nameProtection === 0
      ? '0'
      : wholeDays
        ? String(config.nameProtection / 86400)
        : String(Number((config.nameProtection / 86400).toFixed(6)))
    : ''
  const number = (
    key: 'renameCooldown' | 'skinCooldown' | 'skinDailyLimit' | 'skinMaxBytes' | 'skinRetentionDays',
    label: string,
    min = 0,
    max = 31536000,
  ) => {
    const hint = formatHint(key, config[key])
    return (
      <Field id={key} label={label}>
        <Input
          id={key}
          type="number"
          className="font-mono tabular-nums"
          min={min}
          max={max}
          step={1}
          required
          value={Number.isNaN(config[key]) ? '' : config[key]}
          onChange={(e) => set(key, e.target.valueAsNumber)}
        />
        {hint && <p className="font-mono text-[11px] text-muted-foreground">≈ {hint}</p>}
      </Field>
    )
  }
  function saveButton() {
    return (
      <Button
        type="submit"
        size="sm"
        disabled={!Object.keys(edits).length || save.isPending}
      >
        <Save />
        {t('settings.save')}
      </Button>
    )
  }
  const [section, setSection] = useState(general ? 'general' : security ? 'security' : 'storage')
  const [pendingSection, setPendingSection] = useState<string>()
  return (
    <Tabs
      value={section}
      className="gap-4"
      activationMode="manual"
      onValueChange={(next) => (Object.keys(edits).length ? setPendingSection(next) : setSection(next))}
    >
      {pendingSection && (
        <Popup title={t('settings.discardTitle')} close={() => setPendingSection(undefined)}>
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="outline" onClick={() => setPendingSection(undefined)}>
              {t('settings.continueEditing')}
            </Button>
            <Button
              variant="destructive"
              onClick={() => {
                setEdits({})
                setDaysDraft(undefined)
                setSection(pendingSection)
                setPendingSection(undefined)
              }}
            >
              {t('settings.discard')}
            </Button>
          </div>
        </Popup>
      )}
      <TabsList className="max-w-full">
        {general && (
          <TabsTrigger value="general" disabled={save.isPending}>
            {t('settings.general')}
          </TabsTrigger>
        )}
        {security && (
          <TabsTrigger value="security" disabled={save.isPending}>
            {t('settings.security')}
          </TabsTrigger>
        )}
        {storage && (
          <TabsTrigger value="storage" disabled={save.isPending}>
            {t('settings.storage')}
          </TabsTrigger>
        )}
      </TabsList>
      {general && (
        <TabsContent value="general">
          <form
            onSubmit={(e) => {
              e.preventDefault()
              save.mutate()
            }}
          >
            <Panel
              title={t('settings.registration')}
              description={t('settings.registrationHint')}
              footer={saveButton()}
            >
              {toggle('siteTitleEnabled', t('settings.siteTitleEnabled'))}
              <Field id="siteName" label={t('settings.siteName')}>
                <Input
                  id="siteName"
                  value={config.siteName}
                  onChange={(e) => set('siteName', e.target.value)}
                  minLength={config.siteTitleEnabled ? 1 : undefined}
                  maxLength={48}
                  required={Boolean(config.siteTitleEnabled)}
                  placeholder={t('settings.siteTitlePlaceholder')}
                />
                <p className="text-xs text-muted-foreground">{t('settings.siteTitleSuffixHint')}</p>
              </Field>
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border bg-muted/40 px-3 py-2 text-xs">
                <span className="text-muted-foreground">{t('settings.siteTitlePreview')}</span>
                <span className="min-w-0 truncate font-medium text-foreground">
                  {config.siteTitleEnabled && config.siteName.trim()
                    ? `HuanYu Connect | ${config.siteName.trim()}`
                    : 'HuanYu Connect'}
                </span>
              </div>
              <Separator />
              {toggle('registration', t('settings.allowRegistration'))}
              <Separator />
              <div className="space-y-2">
                {toggle('allowNonEnglishNames', t('settings.allowNonEnglishNames'), 'name-policy')}
                <p id="name-policy" className="text-xs leading-5 text-muted-foreground">
                  {t('settings.namePolicy')}
                </p>
              </div>
              <Separator />
              <div className="space-y-2">
                {toggle('allowLongNames', t('settings.allowLongNames'), 'long-name-policy')}
                <p id="long-name-policy" className="text-xs leading-5 text-muted-foreground">
                  {t('settings.longNamePolicy')}
                </p>
              </div>
              <Separator />
              {toggle('renameEnabled', t('settings.allowRename'))}
              <div className="grid gap-4 sm:grid-cols-2">
                {number('renameCooldown', t('settings.renameCooldown'))}
                <Field id="nameProtection" label={t('settings.nameProtection')}>
                  <Input
                    id="nameProtection"
                    type="number"
                    className="font-mono tabular-nums"
                    min={0}
                    max={365}
                    step="any"
                    required
                    value={daysDraft ?? formattedDays}
                    onChange={(e) => {
                      const raw = e.target.value
                      setDaysDraft(raw)
                      const next = Number(raw)
                      set(
                        'nameProtection',
                        raw.trim() === '' || Number.isNaN(next) ? Number.NaN : Math.round(next * 86400),
                      )
                    }}
                    onBlur={() => setDaysDraft(undefined)}
                  />
                  <p className="text-xs text-muted-foreground">
                    {!wholeDays && Number.isFinite(config.nameProtection) && config.nameProtection > 0
                      ? t('settings.nameProtectionHintExact', { seconds: config.nameProtection })
                      : t('settings.nameProtectionHint')}
                  </p>
                </Field>
              </div>
            </Panel>
          </form>
        </TabsContent>
      )}
      {security && (
        <TabsContent value="security" className="space-y-5">
          <form
            onSubmit={(e) => {
              e.preventDefault()
              save.mutate()
            }}
          >
            <Panel
              title={
                <>
                  <ShieldCheck className="size-4" />
                  {t('settings.captcha')}
                </>
              }
              description={t('settings.captchaHint')}
              footer={saveButton()}
            >
              <Field id="captcha" label={t('settings.captchaMode')}>
                <Select value={config.captcha} onValueChange={(v) => set('captcha', v as Config['captcha'])}>
                  <SelectTrigger id="captcha" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="off">{t('settings.off')}</SelectItem>
                    <SelectItem value="altcha">{t('settings.altcha')}</SelectItem>
                    <SelectItem value="sentinel" disabled={!config.sentinelReady}>
                      {t('settings.sentinel')}
                    </SelectItem>
                    <SelectItem value="sentinel-v2" disabled={!config.sentinelV2Ready}>
                      {t('settings.sentinelV2')}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              {config.captcha === 'sentinel' && config.sentinelReady && (
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={sentinel.isPending}
                  onClick={() => sentinel.mutate()}
                >
                  {t('settings.testSentinel')}
                </Button>
              )}
              {(!config.sentinelReady || !config.sentinelV2Ready) && (
                <div className="space-y-1 break-words text-xs text-muted-foreground [overflow-wrap:anywhere]">
                  {!config.sentinelReady && <p>{t('settings.configureSentinel')}</p>}
                  {!config.sentinelV2Ready && <p>{t('settings.configureSentinelV2')}</p>}
                </div>
              )}
              {config.captcha !== 'off' && (
                <>
                  <Separator />
                  {toggle('captchaRegister', t('settings.captchaRegister'))}
                  {toggle('captchaLogin', t('settings.captchaLogin'))}
                </>
              )}
            </Panel>
          </form>
          {config.captcha === 'sentinel-v2' && config.sentinelV2Ready && (
            <SentinelWidgetTest
              key={config.captcha}
              challenge="/api/v1/admin/settings/sentinel/sentinel-v2/challenge"
            />
          )}
        </TabsContent>
      )}
      {storage && (
        <TabsContent value="storage">
          <form
            className="space-y-5"
            onSubmit={(e) => {
              e.preventDefault()
              save.mutate()
            }}
          >
            <Panel title={t('settings.skinPolicy')}>
              {toggle('skinEnabled', t('settings.allowSkins'))}
              <div className="grid gap-4 sm:grid-cols-2">
                {number('skinCooldown', t('settings.skinCooldown'))}
                {number('skinDailyLimit', t('settings.dailyLimit'), 1, 100)}
                {number('skinMaxBytes', t('settings.sizeLimit'), 4096, 262144)}
                {number('skinRetentionDays', t('settings.retention'), 1, 365)}
              </div>
            </Panel>
            <Panel
              title={t('settings.storageTitle')}
              description={t('settings.storageHint')}
              footer={saveButton()}
            >
              <div className="grid gap-4 sm:grid-cols-2">
                <Field id="skinStorage" label={t('settings.newUploads')}>
                  <Select value={config.skinStorage} onValueChange={(v) => set('skinStorage', v)}>
                    <SelectTrigger id="skinStorage" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {config.stores.map((s) => (
                        <SelectItem value={s} key={s}>
                          {s}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
                <Field id="skinMode" label={t('settings.downloadMode')}>
                  <Select
                    value={config.skinMode}
                    onValueChange={(v) => set('skinMode', v as Config['skinMode'])}
                  >
                    <SelectTrigger id="skinMode" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="redirect">{t('settings.redirect')}</SelectItem>
                      <SelectItem value="proxy">{t('settings.proxy')}</SelectItem>
                    </SelectContent>
                  </Select>
                </Field>
              </div>
              <StorageTest
                key={`${config.skinStorage}/${config.skinMode}`}
                storage={config.skinStorage}
                mode={config.skinMode}
              />
            </Panel>
          </form>
        </TabsContent>
      )}
    </Tabs>
  )
}
export function AdminSettings({ user }: AdminProps) {
  const { t } = useTranslation('admin')
  const allowed = ['general', 'security', 'storage'].some((key) => can(user, `settings.${key}`))
  const settings = useAdminQuery<Config>('/settings', allowed)
  return (
    <Page title={t('settings.title')} subtitle={t('settings.subtitle')}>
      {allowed ? (
        <Status query={settings}>{settings.data && <Editor user={user} source={settings.data} />}</Status>
      ) : (
        <Denied />
      )}
    </Page>
  )
}
