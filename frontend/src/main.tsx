import { lazy, Suspense, useEffect, useState, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Link, NavLink, Navigate, useLocation, useNavigate } from 'react-router-dom'
import { QueryClientProvider, useMutation, useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import {
  Languages,
  Monitor,
  Moon,
  Sun,
  LogOut,
  ShieldCheck,
  Menu,
  Gamepad2,
  Contact,
  Settings2,
  Logs,
  FileInput,
  Users,
  Shirt,
  LayoutDashboard,
  KeyRound,
  UserCircle2,
  type LucideIcon,
} from 'lucide-react'
import { toast, Toaster } from 'sonner'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuItem,
  DropdownMenuSeparator,
} from '@/components/ui/dropdown-menu'
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Button } from '@/components/ui/button'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Separator } from '@/components/ui/separator'
import { cn } from './lib/utils'
import { Setup } from './Setup'
import { PreviousNameDialog, Security, VerifyIdentity } from './Security'
import { ErrorBox } from './Controls'
import { api, queryClient, submit, endSession, userQuery, type User, type Settings } from './api'
import { locales } from './i18n'
import './index.css'

const Auth = lazy(() => import('./Auth'))
const Player = lazy(() => import('./Skin'))
const Admin = lazy(() => import('./admin'))
const themeIcons = { system: Monitor, light: Sun, dark: Moon }
type Theme = keyof typeof themeIcons
const media = matchMedia('(prefers-color-scheme: dark)')
function applyTheme(theme: Theme) {
  document.documentElement.classList.toggle('dark', theme === 'dark' || (theme === 'system' && media.matches))
}
const saved = localStorage.getItem('theme')
const initial = saved === 'dark' || saved === 'light' ? saved : 'system'
applyTheme(initial)
function Preferences() {
  const { t, i18n } = useTranslation()
  const [theme, setTheme] = useState<Theme>(initial)
  const Icon = themeIcons[theme]
  useEffect(() => {
    const sync = () => {
      applyTheme(theme)
      document
        .querySelector('altcha-widget')
        ?.setAttribute('theme', document.documentElement.classList.contains('dark') ? 'dark' : 'light')
    }
    sync()
    media.addEventListener('change', sync)
    return () => media.removeEventListener('change', sync)
  }, [theme])
  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button size="icon" variant="ghost" aria-label={t('language')}>
            <Languages className="size-[18px]" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuRadioGroup
            value={i18n.language}
            onValueChange={(lang) => void i18n.changeLanguage(lang)}
          >
            {locales.map((value) => (
              <DropdownMenuRadioItem key={value} value={value}>
                {t(`languages.${value}`)}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label={t('theme')}>
            <Icon className="size-[18px]" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuRadioGroup
            value={theme}
            onValueChange={(theme) => {
              localStorage.setItem('theme', theme)
              setTheme(theme as Theme)
            }}
          >
            {Object.entries(themeIcons).map(([name, Symbol]) => (
              <DropdownMenuRadioItem value={name} key={name}>
                <Symbol />
                {t(name)}
              </DropdownMenuRadioItem>
            ))}
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    </>
  )
}
const links: [string, LucideIcon, string[]][] = [
  ['overview', LayoutDashboard, ['overview.read']],
  ['players', Users, ['players.read', 'players.create']],
  ['groups', Contact, ['groups.read']],
  ['migrations', FileInput, ['migration.preview']],
  ['skins', Shirt, ['skins.read', 'skins.cleanup']],
  ['settings', Settings2, ['settings.general', 'settings.security', 'settings.storage']],
  ['audit', Logs, ['audit.read']],
]
function accessiblePages(user: User) {
  return links
    .filter(([, , permissions]) => user.root || permissions.some((p) => user.permissions.includes(p)))
    .map(([key, Icon]) => ({ path: key === 'overview' ? '/admin' : `/admin/${key}`, key, Icon }))
}
function Navigation({ user, close }: { user: User; close?: () => void }) {
  const { t } = useTranslation()
  const pages = accessiblePages(user)
  const link = (path: string, key: string, Icon: LucideIcon) => (
    <NavLink
      key={path}
      to={path}
      end
      onClick={close}
      className={({ isActive }) =>
        cn(
          'flex items-center gap-2.5 rounded-md px-3 py-2 text-sm font-medium transition-colors',
          isActive
            ? 'bg-accent text-accent-foreground'
            : 'text-muted-foreground hover:bg-muted/80 hover:text-foreground',
        )
      }
    >
      <Icon className="size-4 shrink-0" />
      <span className="truncate">{t(key)}</span>
    </NavLink>
  )
  return (
    <nav className="grid gap-0.5 p-3">
      {!user.root && link('/player', 'profile', UserCircle2)}
      {link('/security', 'security', KeyRound)}
      {link('/', 'home', Gamepad2)}
      {pages.length > 0 && (
        <>
          <Separator className="my-3" />
          <p className="px-3 pb-1.5 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
            {t('admin')}
          </p>
          {pages.map(({ path, key, Icon }) => link(path, key, Icon))}
        </>
      )}
    </nav>
  )
}
function Account({ user }: { user: User }) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const logout = useMutation({
    mutationFn: () => submit('/logout'),
    onSuccess: () => {
      endSession()
      navigate('/login')
    },
    onError: (e) => toast.error(e.message),
  })
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button className="ms-1 h-8 gap-1.5 px-2.5" variant="secondary" size="sm" aria-label={user.username}>
          <UserCircle2 className="size-4" />
          <span className="hidden max-w-40 truncate sm:inline">{user.username}</span>
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem asChild>
          <Link to="/security">
            <KeyRound />
            {t('security')}
          </Link>
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => logout.mutate()} disabled={logout.isPending}>
          <LogOut />
          {t('logOut')}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
function BrandMark({ className }: { className?: string }) {
  return <img src="/mark.svg" alt="" aria-hidden className={cn('shrink-0 object-contain', className)} />
}
function splitSiteName(name: string) {
  const idx = name.indexOf(' | ')
  if (idx === -1) return { brand: name, suffix: '' }
  return { brand: name.slice(0, idx), suffix: name.slice(idx + 3) }
}
function BrandTitle({ name, className }: { name: string; className?: string }) {
  const { brand, suffix } = splitSiteName(name)
  if (!suffix) {
    return (
      <span
        title={name}
        className={cn(
          'min-w-0 truncate text-[15px] font-bold leading-none tracking-tight text-foreground sm:text-base',
          className,
        )}
      >
        {name}
      </span>
    )
  }
  return (
    <span
      title={name}
      className={cn('flex min-w-0 flex-col items-start justify-center gap-0.5', className)}
    >
      <span className="max-w-full truncate text-[14px] font-bold leading-tight tracking-tight text-foreground sm:text-[15px]">
        {brand}
      </span>
      <span className="sr-only">{' | '}</span>
      <span className="max-w-full truncate text-[11px] font-medium leading-tight text-foreground/75 sm:text-xs">
        {suffix}
      </span>
    </span>
  )
}
function Shell({ name, user, children }: { name: string; user?: User | null; children: ReactNode }) {
  const { t } = useTranslation()
  const { pathname } = useLocation()
  const [open, set] = useState(false)
  const sidebar = user && !user.mustChange ? user : null
  useEffect(() => {
    document.title = name
  }, [name])
  useEffect(() => {
    window.scrollTo(0, 0)
  }, [pathname])
  return (
    <div className="min-h-dvh">
      <header className="sticky top-0 z-30 border-b bg-sidebar/95 backdrop-blur">
        <div
          className={cn(
            'mx-auto flex h-14 items-center gap-1 px-4 sm:h-16 sm:px-6',
            !sidebar && 'max-w-5xl',
          )}
        >
          {sidebar && (
            <Sheet open={open} onOpenChange={set}>
              <SheetTrigger asChild>
                <Button variant="ghost" size="icon-sm" className="me-1 shrink-0 lg:hidden" aria-label={t('menu')}>
                  <Menu className="size-5" />
                </Button>
              </SheetTrigger>
              <SheetContent side="left" className="w-64 max-w-[82vw] overflow-y-auto bg-sidebar p-0">
                <div className="flex h-16 items-center gap-2.5 border-b ps-4 pe-12">
                  <BrandMark className="size-8" />
                  <SheetTitle className="min-w-0 flex-1">
                    <BrandTitle name={name} />
                  </SheetTitle>
                </div>
                <Navigation user={sidebar} close={() => set(false)} />
              </SheetContent>
            </Sheet>
          )}
          <Link to="/" className="me-auto flex min-w-0 flex-1 items-center gap-2.5 pe-2">
            <BrandMark className="size-8 sm:size-9" />
            <BrandTitle name={name} />
          </Link>
          <Preferences />
          <Separator
            orientation="vertical"
            className="mx-1.5 hidden shrink-0 data-[orientation=vertical]:h-4 sm:block"
          />
          {user ? (
            <Account user={user} />
          ) : (
            <Button asChild variant="outline" size="sm" className="ms-1 shrink-0">
              <Link to={pathname === '/login' ? '/' : '/login'}>
                {t(pathname === '/login' ? 'back' : 'login')}
              </Link>
            </Button>
          )}
        </div>
      </header>
      {sidebar && (
        <aside className="fixed inset-y-0 top-16 hidden w-56 overflow-y-auto border-r bg-sidebar lg:block">
          <Navigation user={sidebar} />
        </aside>
      )}
      <main className={sidebar ? 'lg:ms-56' : ''}>
        <div
          className={cn(
            'mx-auto px-4 pt-6 pb-14 sm:px-6 sm:pt-8',
            sidebar ? 'max-w-5xl lg:px-8 lg:pt-9' : 'max-w-5xl',
          )}
        >
          <Suspense fallback={<Skeleton className="h-64" />}>{children}</Suspense>
        </div>
      </main>
    </div>
  )
}
function App() {
  const { pathname } = useLocation()
  const { t } = useTranslation()
  const me = useQuery(userQuery())
  const user = me.data
  const configQuery = useQuery({ queryKey: ['config'], queryFn: () => api<Settings>('/config') })
  const config = configQuery.data
  const name = config?.siteName?.trim() || 'HuanYu Connect'
  const auth = ['/login', '/register'].includes(pathname)
  function page() {
    if (pathname === '/forgot') return <Navigate to="/login" replace />
    if (user?.mustChange && pathname !== '/security') return <Navigate to="/security" replace />
    if (pathname === '/') return <Setup user={user} config={config} />
    if (!config || me.isPending) return null
    if (auth)
      return user ? (
        <Navigate to={user.root ? '/admin' : pathname === '/register' ? '/welcome' : '/player'} replace />
      ) : (
        <Auth key={pathname} config={config} />
      )
    if (!user) return <Navigate to="/login" replace />
    if (pathname === '/welcome' && !user.root) return <Setup config={config} user={user} ready />
    if (pathname === '/security') return <Security config={config} user={user} />
    if (pathname === '/admin' || pathname.startsWith('/admin/') || user.root) {
      const pages = accessiblePages(user)
      if (!pages.some(({ path }) => path === pathname)) {
        return <Navigate to={pages[0]?.path ?? '/player'} replace />
      }
      if (!user.mfa)
        return (
          <div className="space-y-6">
            <Alert>
              <ShieldCheck />
              <AlertDescription>{t('errors.mfa_required')}</AlertDescription>
            </Alert>
            <Security config={config} user={user} />
          </div>
        )
      return <Admin user={user} />
    }
    return <Player user={user} config={config} />
  }
  const error = configQuery.error || me.error
  return (
    <Shell name={name} user={user}>
      {error && (
        <div className="mx-auto mb-6 flex max-w-5xl items-center gap-3">
          <ErrorBox error={error} />
          <Button
            variant="outline"
            onClick={() => {
              void configQuery.refetch()
              void me.refetch()
            }}
          >
            {t('retry')}
          </Button>
        </div>
      )}
      {(!config || me.isPending) && !error ? <Skeleton className="h-64" /> : page()}
      <PreviousNameDialog user={user} />
    </Shell>
  )
}
createRoot(document.getElementById('root')!).render(
  <QueryClientProvider client={queryClient}>
    <BrowserRouter>
      <App />
      <VerifyIdentity />
      <Toaster position="top-center" richColors />
    </BrowserRouter>
  </QueryClientProvider>,
)
