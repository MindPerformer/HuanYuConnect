import { type ComponentProps, type ReactNode, useId, useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation } from '@tanstack/react-query'
import { AlertCircle, Check, Copy, Eye, EyeOff, LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { APIError, useConfig } from '@/api'

export function ErrorBox({ error }: { error?: Error | null }) {
  const { t } = useTranslation()
  return error ? (
    <Alert variant="destructive">
      <AlertCircle />
      <AlertDescription>
        {error instanceof APIError
          ? t(`errors.${error.code}`, { defaultValue: t('errors.unknown') })
          : error.message}
      </AlertDescription>
    </Alert>
  ) : null
}
export function CopyButton({
  value,
  label,
  ...props
}: { value: string; label?: string } & ComponentProps<typeof Button>) {
  const { t } = useTranslation()
  const [copied, set] = useState(false)
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => set(false), 1800)
    return () => clearTimeout(timer)
  }, [copied])
  return (
    <Button
      type="button"
      aria-label={copied ? t('copied') : label || t('copy')}
      {...props}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(value)
          set(true)
        } catch {
          toast.error(t('copyFail'))
        }
      }}
    >
      {copied ? <Check /> : <Copy />}
      {label && (copied ? t('copied') : label)}
    </Button>
  )
}
export function Field({
  name,
  label,
  info,
  type,
  ...props
}: ComponentProps<typeof Input> & { name: string; label?: string; info?: ReactNode }) {
  const { t } = useTranslation()
  const id = useId()
  const [visible, set] = useState(false)
  const password = type === 'password'
  return (
    <div className="grid min-w-0 gap-2">
      <Label htmlFor={id}>{label ?? t(name)}</Label>
      <div className="relative">
        <Input
          id={id}
          aria-describedby={info ? `${id}-info` : undefined}
          className={password ? 'h-9 pe-10' : 'h-9'}
          name={name}
          type={password && visible ? 'text' : type}
          required
          {...props}
        />
        {password && (
          <Button
            type="button"
            variant="ghost"
            size="icon-xs"
            aria-pressed={visible}
            className="absolute right-1.5 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
            aria-label={t('eye')}
            onClick={() => set(!visible)}
          >
            {visible ? <EyeOff /> : <Eye />}
          </Button>
        )}
      </div>
      {info && (
        <p id={`${id}-info`} className="text-xs leading-5 text-muted-foreground">
          {info}
        </p>
      )}
    </div>
  )
}
export function NewPassword() {
  const { t } = useTranslation()
  return (
    <>
      <Field
        type="password"
        minLength={8}
        maxLength={128}
        name="newPassword"
        autoComplete="new-password"
        placeholder={t('passwordHint')}
      />
      <Field type="password" name="confirmPassword" autoComplete="new-password" />
    </>
  )
}
export function CurrentPassword() {
  const { t } = useTranslation()
  return (
    <Field name="password" label={t('currentPassword')} type="password" autoComplete="current-password" />
  )
}
export function Username({
  autoComplete = 'username',
  ...props
}: {
  label?: string
  defaultValue?: string
  autoComplete?: string
}) {
  const { t } = useTranslation()
  const { data: config } = useConfig()
  const unicode = config?.allowNonEnglishNames
  const limit = config?.allowLongNames ? 32 : 16
  const hint = t(unicode ? 'unicodeNameHint' : 'nameHint', { limit })
  const validateLength = (input: HTMLInputElement | null) => {
    // HTML patterns count code points; Java and JS strings count UTF-16 units.
    if (input) input.setCustomValidity(input.value.length > limit ? t('nameTooLong', { limit }) : '')
  }
  return (
    <Field
      name="username"
      {...props}
      pattern={
        unicode
          ? String.raw`(?![A-Za-z0-9_]{2}$)(?!.*\p{Default_Ignorable_Code_Point})[\p{L}0-9_]{2,${limit}}`
          : `[A-Za-z0-9_]{3,${limit}}`
      }
      title={hint}
      info={hint}
      autoComplete={autoComplete}
      autoCapitalize="none"
      ref={validateLength}
      onInput={({ currentTarget }) => validateLength(currentTarget)}
    />
  )
}
export function OTP({ optional = false }: { optional?: boolean }) {
  const { t } = useTranslation()
  return (
    <Field
      name="otp"
      inputMode="numeric"
      pattern="[0-9]{6}"
      autoComplete="one-time-code"
      required={!optional}
      placeholder={t(optional ? 'ifMfa' : 'otpPlaceholder')}
    />
  )
}
export function ActionForm({
  children,
  action,
  submitLabel,
  danger = false,
}: {
  children: ReactNode
  action: (fields: Record<string, string>) => Promise<void>
  submitLabel: string
  danger?: boolean
}) {
  const mutation = useMutation({
    mutationFn: async (fields: Record<string, string>) => {
      if (fields.newPassword && fields.confirmPassword !== fields.newPassword) throw new APIError('mismatch')
      await action(fields)
    },
  })
  return (
    <form
      className="grid min-w-0 gap-5"
      onSubmit={(e) => {
        e.preventDefault()
        if (!mutation.isPending)
          mutation.mutate(Object.fromEntries(new FormData(e.currentTarget)) as Record<string, string>)
      }}
    >
      {children}
      <ErrorBox error={mutation.error} />
      <Button
        className="w-full"
        variant={danger ? 'destructive' : 'default'}
        disabled={mutation.isPending}
      >
        {mutation.isPending && <LoaderCircle className="animate-spin" />}
        {submitLabel}
      </Button>
    </form>
  )
}
export function useCooldown(date: string | null | undefined) {
  const { t, i18n } = useTranslation()
  const [, tick] = useState(0)
  const until = date ? Date.parse(date) : 0
  const ms = until - Date.now()
  useEffect(() => {
    if (ms <= 0) return
    const timer = setTimeout(() => tick((n) => n + 1), Math.min(ms + 20, 2147483647))
    return () => clearTimeout(timer)
  }, [ms])
  return ms > 0 ? t('available', { date: new Date(until).toLocaleString(i18n.language) }) : ''
}
