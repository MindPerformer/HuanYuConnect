import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ChevronLeft, ChevronRight, Inbox, Loader2, Search, ShieldAlert } from 'lucide-react'
import { toast } from 'sonner'
import { api, APIError, type User } from '@/api'
import i18next from '@/i18n'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Input } from '@/components/ui/input'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Card, CardContent, CardFooter, CardHeader, CardTitle, CardDescription } from '@/components/ui/card'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'

export type AdminProps = { user: User }
export function errorMessage(error: Error) {
  return error instanceof APIError
    ? i18next.t(`common:errors.${error.code}`, { defaultValue: i18next.t('common:errors.unknown') })
    : i18next.t('common:errors.unknown')
}
export function useDate() {
  const { t, i18n } = useTranslation('admin')
  const format = new Intl.DateTimeFormat(i18n.language, { dateStyle: 'medium', timeStyle: 'short' })
  return (value?: string | null) => (value ? format.format(new Date(value)) : t('shared.unavailable'))
}
export function can(user: User, permission: string) {
  return user.root || user.permissions.includes(permission)
}
export function useAdminQuery<T>(path: string, enabled = true) {
  return useQuery({
    queryKey: ['admin', path],
    queryFn: ({ signal }) => api<T>(`/admin${path}`, { signal }),
    enabled,
    retry: false,
  })
}
export function useAction<T, V = void>(
  action: (values: V) => Promise<T>,
  complete?: (result: T) => void,
  notify = true,
) {
  const { t } = useTranslation('admin')
  const client = useQueryClient()
  return useMutation({
    mutationFn: action,
    gcTime: 0,
    onError: (error) => toast.error(errorMessage(error)),
    onSuccess: (result) => {
      void client.invalidateQueries({ queryKey: ['admin'] })
      if (notify) toast.success(t('shared.saved'))
      complete?.(result)
    },
  })
}
export function Page({
  title,
  subtitle,
  action,
  children,
}: {
  title: string
  subtitle: string
  action?: ReactNode
  children: ReactNode
}) {
  return (
    <div className="min-w-0 space-y-6">
      <header className="flex flex-wrap items-center justify-between gap-4">
        <div className="space-y-1.5">
          <h1 className="text-2xl font-semibold tracking-tight sm:text-3xl">{title}</h1>
          <p className="text-sm text-muted-foreground">{subtitle}</p>
        </div>
        {action}
      </header>
      {children}
    </div>
  )
}
export function Panel({
  title,
  description,
  children,
  footer,
  className = '',
}: {
  title?: ReactNode
  description?: ReactNode
  children: ReactNode
  footer?: ReactNode
  className?: string
}) {
  return (
    <Card className={`min-w-0 gap-4 ${className}`}>
      {title && (
        <CardHeader>
          <CardTitle className="flex items-center gap-2 text-base">{title}</CardTitle>
          {description && <CardDescription>{description}</CardDescription>}
        </CardHeader>
      )}
      <CardContent className="min-w-0 flex-1 space-y-4">{children}</CardContent>
      {footer && <CardFooter className="mt-auto flex-wrap gap-2 border-t pt-4">{footer}</CardFooter>}
    </Card>
  )
}
export function Popup({
  title,
  description,
  close,
  children,
  wide = false,
}: {
  title: ReactNode
  description?: ReactNode
  close: () => void
  children: ReactNode
  wide?: boolean
}) {
  return (
    <Dialog
      open
      onOpenChange={(value) => {
        if (!value) close()
      }}
    >
      <DialogContent
        className={wide ? 'sm:max-w-3xl' : undefined}
        {...(!description ? { 'aria-describedby': undefined } : {})}
      >
        <DialogHeader className="min-w-0 pr-6 text-left">
          <DialogTitle className="break-words">{title}</DialogTitle>
          {description && <DialogDescription className="break-words">{description}</DialogDescription>}
        </DialogHeader>
        {children}
      </DialogContent>
    </Dialog>
  )
}
export function Field({ id, label, children }: { id: string; label: string; children: ReactNode }) {
  return (
    <div className="min-w-0 space-y-2">
      <Label htmlFor={id}>{label}</Label>
      {children}
    </div>
  )
}
export function Status({
  query,
  empty = false,
  children,
}: {
  query: { isPending: boolean; error: Error | null; refetch: () => unknown }
  empty?: boolean
  children?: ReactNode
}) {
  const { t } = useTranslation('admin')
  if (query.isPending)
    return (
      <div className="flex items-center justify-center gap-2 p-8 text-sm text-muted-foreground" role="status">
        <Loader2 className="size-4 animate-spin" />
        {t('shared.loading')}
      </div>
    )
  if (query.error)
    return (
      <Alert variant="destructive">
        <ShieldAlert />
        <AlertTitle>{errorMessage(query.error)}</AlertTitle>
        <AlertDescription>
          <Button variant="outline" size="sm" onClick={() => query.refetch()}>
            {t('shared.retry')}
          </Button>
        </AlertDescription>
      </Alert>
    )
  if (empty)
    return (
      <div className="flex flex-col items-center gap-2 p-8 text-sm text-muted-foreground">
        <Inbox className="size-6" />
        {t('shared.empty')}
      </div>
    )
  return children
}
export function Denied() {
  const { t } = useTranslation('admin')
  return (
    <Alert>
      <ShieldAlert />
      <AlertTitle>{t('shared.denied')}</AlertTitle>
      <AlertDescription>{t('shared.contactAdmin')}</AlertDescription>
    </Alert>
  )
}
export type ListResult<T> = { items: T[]; total: number }
export function useList(pageSize = 20) {
  const [q, setQ] = useState('')
  const [offset, setOffset] = useState(0)
  const { t } = useTranslation('admin')
  return {
    q,
    offset,
    params: new URLSearchParams({ q, offset: String(offset), limit: String(pageSize) }).toString(),
    search: (placeholder: string) => (
      <form
        className="flex gap-2"
        onSubmit={(event) => {
          event.preventDefault()
          setQ(String(new FormData(event.currentTarget).get('q')).trim())
          setOffset(0)
        }}
      >
        <Input
          type="search"
          name="q"
          defaultValue={q}
          aria-label={placeholder}
          placeholder={placeholder}
          className="max-w-sm"
          onChange={(e) => {
            if (!e.target.value) {
              setQ('')
              setOffset(0)
            }
          }}
        />
        <Button variant="outline" type="submit">
          <Search />
          {t('shared.search')}
        </Button>
      </form>
    ),
    pages: (total = 0) =>
      (total > 0 || offset > 0) && (
        <div className="flex items-center justify-between gap-3 text-sm text-muted-foreground">
          <span className="tabular-nums">
            {t('shared.range', {
              start: Math.min(total, offset + 1),
              end: Math.min(total, offset + pageSize),
              total,
            })}
          </span>
          <div className="flex items-center gap-2">
            <Button
              size="icon"
              variant="outline"
              aria-label={t('shared.previous')}
              disabled={!offset}
              onClick={() => setOffset(Math.max(0, offset - pageSize))}
            >
              <ChevronLeft />
            </Button>
            <Button
              size="icon"
              variant="outline"
              aria-label={t('shared.next')}
              disabled={offset + pageSize >= total}
              onClick={() => setOffset(offset + pageSize)}
            >
              <ChevronRight />
            </Button>
          </div>
        </div>
      ),
  }
}
