import { createElement, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import 'altcha'
import 'altcha/i18n/zh-cn'
import 'altcha/i18n/zh-tw'
import { Card, CardHeader, CardContent, CardTitle, CardDescription } from '@/components/ui/card'
import { ActionForm, Field, NewPassword, OTP, Username } from './Controls'
import { Landscape } from './Landscape'
import {
  APIError,
  setPreviousNameNotice,
  submit,
  updateUser,
  type LoginResponse,
  type Settings,
  type User,
} from './api'

export default function Auth({ config }: { config: Settings }) {
  const { t, i18n } = useTranslation()
  const { pathname } = useLocation()
  const [otp, showOTP] = useState(false)
  const [nonce, reset] = useState(0)
  const register = pathname === '/register'
  const login = !register
  const disabled = register && !config.registration ? 'errors.registration_closed' : ''
  const challenge = config.captcha !== 'off' && (login ? config.captchaLogin : config.captchaRegister)
  const title = login ? 'welcome' : 'register'
  const action = async ({
    username,
    password,
    newPassword,
    otp,
    captcha,
  }: Record<string, string>) => {
    if (challenge && !captcha) throw new APIError('captcha_required')
    try {
      if (register) {
        const user = await submit<User>('/register', { username, password: newPassword, captcha })
        setPreviousNameNotice(user, undefined)
        updateUser(user)
        return
      }
      const response = await submit<LoginResponse>('/login', { username, password, captcha, otp })
      const { previousNameLogin, ...user } = response
      setPreviousNameNotice(user, previousNameLogin)
      updateUser(user)
    } catch (error) {
      if (error instanceof APIError && error.code === 'otp_required') showOTP(true)
      reset((n) => n + 1)
      throw error
    }
  }
  return (
    <div className="mx-auto max-w-4xl py-2 sm:py-6">
      <Card className="grid gap-0 overflow-hidden py-0 md:grid-cols-[1fr_1.05fr]">
        <div className="flex flex-col justify-center p-6 sm:p-8 lg:p-10">
          <CardHeader className="gap-1.5 px-0 pb-6">
            <CardTitle className="text-2xl font-semibold tracking-tight" role="heading" aria-level={1}>
              {t(title)}
            </CardTitle>
            {(login || disabled) && (
              <CardDescription className="leading-6">
                {t(disabled || 'migratedSignIn')}
              </CardDescription>
            )}
          </CardHeader>
          <CardContent className="space-y-5 px-0">
            {!disabled && (
              <ActionForm action={action} submitLabel={t(login ? 'login' : title)}>
                {login ? (
                  <>
                    <Field
                      name="username"
                      type="text"
                      label={t('username')}
                      autoComplete="username"
                      autoCapitalize="none"
                    />
                    <Field name="password" type="password" autoComplete="current-password" />
                    {otp && <OTP />}
                  </>
                ) : (
                  <>
                    <Username />
                    <NewPassword />
                  </>
                )}
                {challenge &&
                  createElement('altcha-widget', {
                    key: nonce + i18n.language,
                    name: 'captcha',
                    challenge: '/api/v1/challenge',
                    configuration: JSON.stringify({ hideFooter: true }),
                    language: i18n.language.toLowerCase(),
                    theme: document.documentElement.classList.contains('dark') ? 'dark' : 'light',
                  })}
              </ActionForm>
            )}
            {(!login || config.registration) && (
              <div className="flex flex-wrap items-center justify-center gap-1.5 border-t pt-5 text-sm text-muted-foreground">
                {login ? t('noAccount') : t('hasAccount')}
                <Link className="font-medium text-primary hover:underline" to={login ? '/register' : '/login'}>
                  {t(login ? 'register' : 'login')}
                </Link>
              </div>
            )}
          </CardContent>
        </div>
        <div
          aria-hidden
          className="relative hidden min-h-[420px] overflow-hidden border-l bg-linear-to-br from-[#dbf6f1] to-[#a5e1ef] md:block dark:from-[#123637] dark:to-[#19435d]"
        >
          <Landscape
            viewBox="230 -25 340 345"
            preserveAspectRatio="xMidYMax slice"
            className="absolute inset-0 size-full dark:brightness-75 dark:hue-rotate-[22deg]"
          />
          <div className="pointer-events-none absolute inset-0 bg-linear-to-t from-[#123637]/15 via-transparent to-transparent dark:from-black/30" />
        </div>
      </Card>
    </div>
  )
}
