"use client"

import type {
  AuthFlow,
  ExternalIdentityProvider,
} from "@plateau/api/plateau/identity/v1"
import { AuthnErrorReason } from "@plateau/api/plateau/identity/v1/authn_service.errors"
import Link from "next/link"
import { useCallback, useEffect, useState, type FormEvent } from "react"

import { AppLogo } from "@/components/app-logo"
import { AuthShell } from "@/components/auth-shell"
import {
  PasswordField,
  SubmitButton,
  TextField,
} from "@/components/form-controls"
import { IdpButtonGroup, IdpIcon } from "@/components/idp-buttons"
import { StatusMessage } from "@/components/status-message"
import { Button } from "@/components/ui/button"
import { useSensitiveValue } from "@/hooks/use-sensitive-value"
import { useSingleFlight } from "@/hooks/use-single-flight"
import {
  authnErrorReason,
  isInvalidPassword,
  parseLoginIdpError,
  requestErrorMessage,
} from "@/lib/errors"
import { createIdentityApi } from "@/lib/identity-api"
import { buildIdpLoginStartUrl, resolveIdpDisplayName } from "@/lib/idp"
import { resolveOidcClientName } from "@/lib/oidc-display"
import { cn } from "@/lib/utils"
import { validateEmail, validatePassword } from "@/lib/validation"

function syncFlowUrl(flowId?: string) {
  const nextUrl = flowId
    ? `${window.location.pathname}?flow=${encodeURIComponent(flowId)}`
    : window.location.pathname
  window.history.replaceState(window.history.state, "", nextUrl)
}

function expiredOrInvalidNotice(reason: AuthnErrorReason | null): string {
  switch (reason) {
    case AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED:
      return "登录流程已超时，请重新输入凭据继续。"
    case AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_INVALIDATED:
      return "账户或凭据状态已变更，请重新登录。"
    case AuthnErrorReason.AUTHN_ERROR_REASON_OIDC_REQUEST_INVALID:
      return "原应用授权请求已失效或过期，已切换为独立账户登录；如需授权原应用请返回该应用重新发起登录。"
    default:
      return "原登录流程已结束或不可用，请重新登录。"
  }
}

export default function LoginPage() {
  const password = useSensitiveValue()
  const linkPassword = useSensitiveValue()
  const newPassword = useSensitiveValue()
  const confirmation = useSensitiveValue()
  const { pending, run } = useSingleFlight()

  const [revision, setRevision] = useState(0)
  const [ready, setReady] = useState(false)
  const [flow, setFlow] = useState<AuthFlow | null>(null)
  const [oidcInvalid, setOidcInvalid] = useState(false)
  const [loadError, setLoadError] = useState<string | null>(null)
  const [redirectingIdpId, setRedirectingIdpId] = useState<string | null>(null)
  const [email, setEmail] = useState("")
  const [loginErrors, setLoginErrors] = useState<{
    email?: string
    password?: string
  }>({})
  const [confirmLinkError, setConfirmLinkError] = useState<string | undefined>(
    undefined
  )
  const [updateErrors, setUpdateErrors] = useState<{
    newPassword?: string
    confirmation?: string
  }>({})
  const [message, setMessage] = useState<string | null>(null)
  const [messageTone, setMessageTone] = useState<"error" | "info">("error")

  const { clear: clearPassword } = password
  const { clear: clearLinkPassword } = linkPassword
  const { clear: clearNewPassword } = newPassword
  const { clear: clearConfirmation } = confirmation

  const clearSensitiveInputs = useCallback(() => {
    clearPassword()
    clearLinkPassword()
    clearNewPassword()
    clearConfirmation()
  }, [clearConfirmation, clearLinkPassword, clearNewPassword, clearPassword])

  const applyAuthFlow = useCallback((nextFlow: AuthFlow): boolean => {
    if (nextFlow.state === "AUTH_FLOW_STATE_COMPLETED") {
      window.location.replace(nextFlow.continueUrl || "/account/")
      return true
    }
    if (nextFlow.flowId) {
      syncFlowUrl(nextFlow.flowId)
    }
    setFlow(nextFlow)
    setOidcInvalid(false)
    setLoadError(null)
    return false
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    const api = createIdentityApi(controller.signal)

    async function bootstrapFlow() {
      const params = new URLSearchParams(window.location.search)
      const urlFlowId = params.get("flow")?.trim() || ""
      const urlRequestId = params.get("request_id")?.trim() || ""
      const idpNotice = parseLoginIdpError(params)

      if (params.has("idp_error")) {
        params.delete("idp_error")
        const nextQuery = params.toString()
        window.history.replaceState(
          window.history.state,
          "",
          nextQuery
            ? `${window.location.pathname}?${nextQuery}`
            : window.location.pathname
        )
      }

      if (urlFlowId) {
        try {
          const { flow: existing } = await api.authn.GetAuthFlow({
            flowId: urlFlowId,
          })
          if (controller.signal.aborted || !existing) return
          if (applyAuthFlow(existing)) return
          if (idpNotice) {
            setMessageTone(idpNotice.tone)
            setMessage(idpNotice.message)
          }
          setReady(true)
          return
        } catch (err) {
          if (controller.signal.aborted) return
          const reason = authnErrorReason(err)
          if (
            reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND ||
            reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED ||
            reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_INVALIDATED ||
            reason === AuthnErrorReason.AUTHN_ERROR_REASON_OIDC_REQUEST_INVALID
          ) {
            try {
              const { flow: fallback } = await api.authn.CreateAuthFlow({})
              if (controller.signal.aborted || !fallback) return
              if (applyAuthFlow(fallback)) return
              if (idpNotice) {
                setMessageTone(idpNotice.tone)
                setMessage(idpNotice.message)
              } else {
                setMessageTone("info")
                setMessage(expiredOrInvalidNotice(reason))
              }
              setReady(true)
              return
            } catch (fallbackErr) {
              if (controller.signal.aborted) return
              setLoadError(
                requestErrorMessage(
                  fallbackErr,
                  "无法初始化登录流程，请刷新重试"
                )
              )
              setReady(true)
              return
            }
          }
          setLoadError(
            requestErrorMessage(err, "无法加载登录流程，请刷新页面重试")
          )
          setReady(true)
          return
        }
      }

      if (urlRequestId) {
        try {
          const { flow: created } = await api.authn.CreateAuthFlow({
            oidcRequestId: urlRequestId,
          })
          if (controller.signal.aborted || !created) return
          if (applyAuthFlow(created)) return
          if (idpNotice) {
            setMessageTone(idpNotice.tone)
            setMessage(idpNotice.message)
          }
          setReady(true)
          return
        } catch (err) {
          if (controller.signal.aborted) return
          if (
            authnErrorReason(err) ===
            AuthnErrorReason.AUTHN_ERROR_REASON_OIDC_REQUEST_INVALID
          ) {
            syncFlowUrl()
            setFlow(null)
            setOidcInvalid(true)
            setLoadError(null)
            setReady(true)
            return
          }
          setLoadError(
            requestErrorMessage(err, "无法初始化授权登录流程，请稍后重试")
          )
          setReady(true)
          return
        }
      }

      try {
        const { flow: created } = await api.authn.CreateAuthFlow({})
        if (controller.signal.aborted || !created) return
        if (applyAuthFlow(created)) return
        if (idpNotice) {
          setMessageTone(idpNotice.tone)
          setMessage(idpNotice.message)
        }
        setReady(true)
      } catch (err) {
        if (controller.signal.aborted) return
        setLoadError(requestErrorMessage(err, "无法初始化登录流程，请稍后重试"))
        setReady(true)
      }
    }

    void bootstrapFlow()

    const handlePageShow = (event: PageTransitionEvent) => {
      if (!event.persisted) return
      clearSensitiveInputs()
      setRedirectingIdpId(null)
      setReady(false)
      setRevision((current) => current + 1)
    }
    window.addEventListener("pageshow", handlePageShow)

    return () => {
      controller.abort()
      window.removeEventListener("pageshow", handlePageShow)
    }
  }, [applyAuthFlow, clearSensitiveInputs, revision])

  async function recoverFlowAfterError(
    signal: AbortSignal,
    currentFlowId: string,
    reason: AuthnErrorReason | null,
    preferReset: boolean
  ): Promise<{ redirected: boolean; notice: string }> {
    const api = createIdentityApi(signal)
    if (preferReset && currentFlowId) {
      try {
        const { flow: resetFlow } = await api.authn.ResetAuthFlow({
          flowId: currentFlowId,
        })
        if (resetFlow) {
          const redirected = applyAuthFlow(resetFlow)
          return {
            redirected,
            notice:
              reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED
                ? "单步验证已超时，请重新输入邮箱和密码继续。"
                : "账户或凭据状态已变更，请重新输入凭据登录。",
          }
        }
      } catch {
        // Fall through to standalone CreateAuthFlow fallback.
      }
    }
    const { flow: fresh } = await api.authn.CreateAuthFlow({})
    if (fresh) {
      const redirected = applyAuthFlow(fresh)
      return { redirected, notice: expiredOrInvalidNotice(reason) }
    }
    return { redirected: false, notice: expiredOrInvalidNotice(reason) }
  }

  async function startStandaloneLogin() {
    if (pending || redirectingIdpId) return
    clearSensitiveInputs()
    setLoginErrors({})
    setConfirmLinkError(undefined)
    setUpdateErrors({})
    setMessage(null)

    const result = await run((signal) =>
      createIdentityApi(signal).authn.CreateAuthFlow({})
    )
    if (result.status === "success" && result.value.flow) {
      applyAuthFlow(result.value.flow)
      return
    }
    if (result.status === "failure") {
      setLoadError(
        requestErrorMessage(result.error, "无法创建独立登录流程，请稍后重试")
      )
    }
  }

  function startIdpLogin(provider: ExternalIdentityProvider) {
    const idpId = provider.idpId?.trim()
    if (pending || redirectingIdpId || !flow?.flowId || !idpId) return
    clearSensitiveInputs()
    setLoginErrors({})
    setConfirmLinkError(undefined)
    setMessage(null)
    setRedirectingIdpId(idpId)
    window.location.assign(buildIdpLoginStartUrl(idpId, flow.flowId))
  }

  async function submitPassword(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending || redirectingIdpId || !flow?.flowId) return

    const nextErrors = {
      email: validateEmail(email) ?? undefined,
      password: validatePassword(password.current.current) ?? undefined,
    }
    setLoginErrors(nextErrors)
    setMessage(null)
    if (nextErrors.email || nextErrors.password) return

    const currentFlowId = flow.flowId
    const normalizedEmail = email.trim()
    const submittedPassword = password.current.current

    const result = await run(async (signal) => {
      const api = createIdentityApi(signal)
      try {
        const response = await api.authn.SubmitPassword({
          flowId: currentFlowId,
          email: normalizedEmail,
          password: submittedPassword,
        })
        return { kind: "ok" as const, flow: response.flow }
      } catch (err) {
        const reason = authnErrorReason(err)
        if (
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_INVALIDATED ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_OIDC_REQUEST_INVALID
        ) {
          const recovered = await recoverFlowAfterError(
            signal,
            currentFlowId,
            reason,
            false
          )
          return { kind: "recovered" as const, ...recovered }
        }
        throw err
      }
    })
    password.clear()

    if (result.status === "success") {
      if (result.value.kind === "recovered") {
        if (result.value.redirected) return
        setLoginErrors({})
        setMessageTone("info")
        setMessage(result.value.notice)
        return
      }
      if (result.value.flow) {
        linkPassword.clear()
        newPassword.clear()
        confirmation.clear()
        setLoginErrors({})
        setConfirmLinkError(undefined)
        setUpdateErrors({})
        setMessage(null)
        applyAuthFlow(result.value.flow)
      }
      return
    }
    if (result.status !== "failure") return

    if (
      authnErrorReason(result.error) ===
      AuthnErrorReason.AUTHN_ERROR_REASON_INVALID_CREDENTIALS
    ) {
      setMessageTone("error")
      setMessage("邮箱或密码错误，请检查后重试")
      return
    }
    setMessageTone("error")
    setMessage(requestErrorMessage(result.error, "登录未完成，请重试"))
  }

  async function submitConfirmIdpLink(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending || redirectingIdpId || !flow?.flowId) return

    const submittedPassword = linkPassword.current.current
    const pwdError =
      validatePassword(submittedPassword, "当前密码") ?? undefined
    setConfirmLinkError(pwdError)
    setMessage(null)
    if (pwdError) return

    const currentFlowId = flow.flowId
    const result = await run(async (signal) => {
      const api = createIdentityApi(signal)
      try {
        const response = await api.authn.ConfirmIdpLink({
          flowId: currentFlowId,
          password: submittedPassword,
        })
        return { kind: "ok" as const, flow: response.flow }
      } catch (err) {
        const reason = authnErrorReason(err)
        if (
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_INVALIDATED ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_OIDC_REQUEST_INVALID
        ) {
          const recovered = await recoverFlowAfterError(
            signal,
            currentFlowId,
            reason,
            reason !== AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND &&
              reason !==
                AuthnErrorReason.AUTHN_ERROR_REASON_OIDC_REQUEST_INVALID
          )
          return { kind: "recovered" as const, ...recovered }
        }
        throw err
      }
    })
    linkPassword.clear()

    if (result.status === "success") {
      if (result.value.kind === "recovered") {
        if (result.value.redirected) return
        setConfirmLinkError(undefined)
        setLoginErrors({})
        setMessageTone("error")
        setMessage(result.value.notice)
        return
      }
      if (result.value.flow) {
        setConfirmLinkError(undefined)
        setMessage(null)
        applyAuthFlow(result.value.flow)
      }
      return
    }
    if (result.status !== "failure") return

    if (
      authnErrorReason(result.error) ===
        AuthnErrorReason.AUTHN_ERROR_REASON_INVALID_CREDENTIALS ||
      isInvalidPassword(result.error)
    ) {
      setMessageTone("error")
      setMessage("当前密码错误，请检查后重试")
      return
    }
    setMessageTone("error")
    setMessage(
      requestErrorMessage(result.error, "验证密码并关联未完成，请稍后重试")
    )
  }

  async function submitUpdatePassword(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (pending || redirectingIdpId || !flow?.flowId) return

    const nextVal = newPassword.current.current
    const confirmVal = confirmation.current.current
    const nextErrors = {
      newPassword: validatePassword(nextVal, "新密码") ?? undefined,
      confirmation: !confirmVal
        ? "请再次输入新密码"
        : confirmVal !== nextVal
          ? "两次输入的密码不一致"
          : undefined,
    }
    setUpdateErrors(nextErrors)
    setMessage(null)
    if (nextErrors.newPassword || nextErrors.confirmation) return

    const currentFlowId = flow.flowId
    const result = await run(async (signal) => {
      const api = createIdentityApi(signal)
      try {
        const response = await api.authn.CompleteUpdatePassword({
          flowId: currentFlowId,
          newPassword: nextVal,
        })
        return { kind: "ok" as const, flow: response.flow }
      } catch (err) {
        const reason = authnErrorReason(err)
        if (
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_INVALIDATED ||
          reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND
        ) {
          const recovered = await recoverFlowAfterError(
            signal,
            currentFlowId,
            reason,
            reason !== AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND
          )
          return { kind: "recovered" as const, ...recovered }
        }
        throw err
      }
    })
    newPassword.clear()
    confirmation.clear()

    if (result.status === "success") {
      if (result.value.kind === "recovered") {
        if (result.value.redirected) return
        setUpdateErrors({})
        setLoginErrors({})
        setMessageTone("error")
        setMessage(result.value.notice)
        return
      }
      if (result.value.flow) {
        setUpdateErrors({})
        setMessage(null)
        applyAuthFlow(result.value.flow)
      }
      return
    }
    if (result.status !== "failure") return

    if (
      authnErrorReason(result.error) ===
      AuthnErrorReason.AUTHN_ERROR_REASON_INVALID_PASSWORD
    ) {
      setMessageTone("error")
      setMessage("新密码须为 8 至 128 个字符，且不能与当前密码相同")
      return
    }
    setMessageTone("error")
    setMessage(requestErrorMessage(result.error, "密码更新未完成，请稍后重试"))
  }

  async function switchAccount() {
    if (pending || redirectingIdpId || !flow?.flowId) return
    clearSensitiveInputs()
    setLoginErrors({})
    setConfirmLinkError(undefined)
    setUpdateErrors({})
    setMessage(null)

    const currentFlowId = flow.flowId
    const result = await run(async (signal) => {
      const api = createIdentityApi(signal)
      try {
        const { flow: resetFlow } = await api.authn.ResetAuthFlow({
          flowId: currentFlowId,
        })
        return { flow: resetFlow, notice: null as string | null }
      } catch (err) {
        const reason = authnErrorReason(err)
        const { flow: fresh } = await api.authn.CreateAuthFlow({})
        return { flow: fresh, notice: expiredOrInvalidNotice(reason) }
      }
    })

    if (result.status === "success" && result.value.flow) {
      setEmail("")
      if (applyAuthFlow(result.value.flow)) return
      if (result.value.notice) {
        setMessageTone("info")
        setMessage(result.value.notice)
      }
      return
    }
    if (result.status === "failure") {
      setMessageTone("error")
      setMessage(requestErrorMessage(result.error, "无法切换账户，请刷新重试"))
    }
  }

  async function cancelLogin() {
    if (pending || redirectingIdpId || !flow?.flowId) return
    clearSensitiveInputs()
    setLoginErrors({})
    setConfirmLinkError(undefined)
    setUpdateErrors({})
    setMessage(null)

    const currentFlowId = flow.flowId
    const hasOidc = Boolean(flow.oidc?.clientId)
    const result = await run(async (signal) => {
      const api = createIdentityApi(signal)
      const cancelled = await api.authn.CancelAuthFlow({
        flowId: currentFlowId,
      })
      if (cancelled.redirectUri) {
        return { redirectUri: cancelled.redirectUri, nextFlow: null }
      }
      const { flow: fresh } = await api.authn.CreateAuthFlow({})
      return { redirectUri: "", nextFlow: fresh ?? null }
    })

    if (result.status === "success") {
      if (result.value.redirectUri) {
        window.location.replace(result.value.redirectUri)
        return
      }
      setEmail("")
      if (result.value.nextFlow) {
        applyAuthFlow(result.value.nextFlow)
      }
      if (hasOidc) {
        setMessageTone("info")
        setMessage("已取消原应用授权登录。")
      }
      return
    }
    if (result.status === "failure") {
      const reason = authnErrorReason(result.error)
      if (
        reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_EXPIRED ||
        reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_NOT_FOUND ||
        reason === AuthnErrorReason.AUTHN_ERROR_REASON_FLOW_INVALIDATED
      ) {
        await startStandaloneLogin()
        return
      }
      setMessageTone("error")
      setMessage(requestErrorMessage(result.error, "取消登录未完成，请重试"))
    }
  }

  if (!ready) {
    return (
      <AuthShell title="登录" description="正在准备安全登录…">
        <p className="text-sm text-muted-foreground" role="status">
          请稍候
        </p>
      </AuthShell>
    )
  }

  if (oidcInvalid) {
    return (
      <AuthShell
        title="授权请求已失效"
        description="当前应用发起的登录握手不存在、已完成或已过期。"
      >
        <div className="grid gap-5">
          <StatusMessage tone="info">
            请返回发起登录的应用重新点击登录；如果只需管理个人账户，可直接前往独立登录。
          </StatusMessage>
          <Button
            type="button"
            size="lg"
            className="h-10 w-full"
            disabled={pending}
            onClick={startStandaloneLogin}
          >
            前往独立登录
          </Button>
        </div>
      </AuthShell>
    )
  }

  if (loadError || !flow) {
    return (
      <AuthShell title="登录" description="暂时无法启动登录流程。">
        <div className="grid gap-5">
          <StatusMessage tone="error">
            {loadError || "登录流程状态异常，请重新尝试。"}
          </StatusMessage>
          <Button
            type="button"
            size="lg"
            className="h-10 w-full"
            disabled={pending}
            onClick={() => {
              setLoadError(null)
              setReady(false)
              setRevision((current) => current + 1)
            }}
          >
            重试
          </Button>
        </div>
      </AuthShell>
    )
  }

  const isBusy = pending || redirectingIdpId !== null
  const oidcClientId = flow.oidc?.clientId
  const oidcAppName = oidcClientId
    ? resolveOidcClientName(flow.oidc, oidcClientId)
    : ""
  const oidcBadge = oidcClientId ? (
    <AppLogo src={flow.oidc?.logoUri} name={oidcAppName} size="md" />
  ) : undefined

  if (flow.state === "AUTH_FLOW_STATE_CONFIRM_IDP_LINK") {
    const pendingProvider = flow.pendingIdpLink
    const pendingProviderName = resolveIdpDisplayName(pendingProvider)

    return (
      <AuthShell
        badge={oidcBadge}
        title="确认关联已有账户"
        description={
          oidcClientId ? (
            <>
              验证一次本地密码即可将{" "}
              <strong className="font-semibold text-foreground">
                {pendingProviderName}
              </strong>{" "}
              关联至当前账户，并继续前往{" "}
              <strong className="font-semibold text-foreground">
                {oidcAppName}
              </strong>
              。
            </>
          ) : (
            <>
              验证一次本地密码即可将{" "}
              <strong className="font-semibold text-foreground">
                {pendingProviderName}
              </strong>{" "}
              关联至当前账户并继续登录。
            </>
          )
        }
      >
        <form
          key={`confirm-idp-link-${flow.flowId}`}
          className="grid gap-5"
          onSubmit={submitConfirmIdpLink}
          noValidate
          aria-busy={isBusy}
        >
          {message ? (
            <StatusMessage tone={messageTone}>{message}</StatusMessage>
          ) : null}
          {flow.email || pendingProvider ? (
            <div className="grid gap-3 rounded-lg border bg-muted/40 px-3.5 py-3">
              {flow.email ? (
                <div className="grid gap-1">
                  <span className="text-xs text-muted-foreground">
                    匹配账户邮箱
                  </span>
                  <span className="truncate text-sm font-medium text-foreground">
                    {flow.email}
                  </span>
                </div>
              ) : null}
              {pendingProvider ? (
                <div
                  className={cn(
                    "flex items-center gap-2.5",
                    flow.email && "border-t border-border/70 pt-2.5"
                  )}
                >
                  <IdpIcon provider={pendingProvider} size="sm" />
                  <div className="min-w-0">
                    <div className="text-xs text-muted-foreground">
                      待关联外部身份
                    </div>
                    <div className="truncate text-sm font-medium text-foreground">
                      {pendingProviderName}
                    </div>
                  </div>
                </div>
              ) : null}
            </div>
          ) : null}
          <PasswordField
            label="当前密码"
            name="current-password"
            autoComplete="current-password"
            value={linkPassword.value}
            error={confirmLinkError}
            disabled={isBusy}
            onChange={(event) => {
              if (confirmLinkError) setConfirmLinkError(undefined)
              linkPassword.setValue(event.target.value)
            }}
            required
          />
          <div className="flex justify-end">
            <Link
              href="/forgot-password/"
              className="rounded text-sm underline underline-offset-4 outline-none focus-visible:ring-3 focus-visible:ring-ring"
            >
              忘记密码？
            </Link>
          </div>
          <div className="grid gap-3">
            <SubmitButton pending={pending} disabled={isBusy}>
              验证密码并关联登录
            </SubmitButton>
            <div className="grid grid-cols-2 gap-3">
              <Button
                type="button"
                variant="outline"
                size="lg"
                className="h-10 w-full"
                disabled={isBusy}
                onClick={switchAccount}
              >
                切换账号
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="lg"
                className="h-10 w-full"
                disabled={isBusy}
                onClick={cancelLogin}
              >
                取消登录
              </Button>
            </div>
          </div>
        </form>
      </AuthShell>
    )
  }

  if (flow.state === "AUTH_FLOW_STATE_REQUIRED_ACTION") {
    const isUpdatePassword =
      flow.nextRequiredAction === "USER_REQUIRED_ACTION_UPDATE_PASSWORD"

    if (!isUpdatePassword) {
      return (
        <AuthShell
          badge={oidcBadge}
          title="需要完成账户操作"
          description="当前账户存在待处理的登录要求。"
        >
          <div className="grid gap-4">
            <StatusMessage tone="error">
              当前账户包含暂不支持在此页面完成的登录要求，请联系管理员处理。
            </StatusMessage>
            <Button
              type="button"
              variant="outline"
              size="lg"
              className="h-10 w-full"
              disabled={isBusy}
              onClick={switchAccount}
            >
              切换账号
            </Button>
            <Button
              type="button"
              variant="ghost"
              size="lg"
              className="h-10 w-full"
              disabled={isBusy}
              onClick={cancelLogin}
            >
              取消登录
            </Button>
          </div>
        </AuthShell>
      )
    }

    return (
      <AuthShell
        badge={oidcBadge}
        title="修改初始密码"
        description={
          oidcClientId ? (
            <>
              当前账户需先设置新密码，完成后将继续前往{" "}
              <strong className="font-semibold text-foreground">
                {oidcAppName}
              </strong>
              。
            </>
          ) : (
            "为保障账户安全，首次登录需设置新密码。"
          )
        }
      >
        <form
          key={`update-password-${flow.flowId}`}
          className="grid gap-5"
          onSubmit={submitUpdatePassword}
          noValidate
          aria-busy={isBusy}
        >
          {message ? (
            <StatusMessage tone={messageTone}>{message}</StatusMessage>
          ) : null}
          {flow.email ? (
            <div className="grid gap-1.5 rounded-lg border bg-muted/40 px-3.5 py-2.5">
              <span className="text-xs text-muted-foreground">
                当前登录邮箱
              </span>
              <span className="truncate text-sm font-medium text-foreground">
                {flow.email}
              </span>
            </div>
          ) : null}
          <PasswordField
            label="新密码"
            name="new-password"
            autoComplete="new-password"
            value={newPassword.value}
            error={updateErrors.newPassword}
            hint="使用 8 至 128 个字符，且不能与当前密码相同"
            disabled={isBusy}
            onChange={(event) => newPassword.setValue(event.target.value)}
            required
          />
          <PasswordField
            label="确认新密码"
            name="new-password-confirmation"
            autoComplete="new-password"
            value={confirmation.value}
            error={updateErrors.confirmation}
            disabled={isBusy}
            onChange={(event) => confirmation.setValue(event.target.value)}
            required
          />
          <div className="grid gap-3">
            <SubmitButton pending={pending} disabled={isBusy}>
              更新密码并继续
            </SubmitButton>
            <div className="grid grid-cols-2 gap-3">
              <Button
                type="button"
                variant="outline"
                size="lg"
                className="h-10 w-full"
                disabled={isBusy}
                onClick={switchAccount}
              >
                切换账号
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="lg"
                className="h-10 w-full"
                disabled={isBusy}
                onClick={cancelLogin}
              >
                取消登录
              </Button>
            </div>
          </div>
        </form>
      </AuthShell>
    )
  }

  return (
    <AuthShell
      badge={oidcBadge}
      title="登录"
      description={
        oidcClientId ? (
          <>
            登录以继续前往{" "}
            <strong className="font-semibold text-foreground">
              {oidcAppName}
            </strong>
          </>
        ) : (
          "使用您的邮箱和密码继续。"
        )
      }
      footer={
        <>
          还没有账户？{" "}
          <Link
            href="/register/"
            className="text-foreground underline underline-offset-4"
          >
            创建账户
          </Link>
        </>
      }
    >
      {message ? (
        <div className="mb-5">
          <StatusMessage tone={messageTone}>{message}</StatusMessage>
        </div>
      ) : null}
      <IdpButtonGroup
        providers={flow.identityProviders ?? []}
        action="login"
        dividerText="或使用邮箱登录"
        disabled={isBusy}
        loadingIdpId={redirectingIdpId}
        onSelect={startIdpLogin}
      />
      <form
        key={`authenticate-${flow.flowId}`}
        className="grid gap-5"
        onSubmit={submitPassword}
        noValidate
        aria-busy={isBusy}
      >
        <TextField
          label="邮箱"
          name="email"
          type="email"
          inputMode="email"
          autoComplete="email"
          value={email}
          error={loginErrors.email}
          disabled={isBusy}
          onChange={(event) => setEmail(event.target.value)}
          required
        />
        <PasswordField
          label="密码"
          name="password"
          autoComplete="current-password"
          value={password.value}
          error={loginErrors.password}
          disabled={isBusy}
          onChange={(event) => password.setValue(event.target.value)}
          required
        />
        <div className="flex justify-end">
          <Link
            href="/forgot-password/"
            className="rounded text-sm underline underline-offset-4 outline-none focus-visible:ring-3 focus-visible:ring-ring"
          >
            忘记密码？
          </Link>
        </div>
        <div className="grid gap-3">
          <SubmitButton pending={pending} disabled={isBusy}>
            登录
          </SubmitButton>
          {oidcClientId ? (
            <Button
              type="button"
              variant="outline"
              size="lg"
              className="h-10 w-full"
              disabled={isBusy}
              onClick={cancelLogin}
            >
              取消登录
            </Button>
          ) : null}
        </div>
      </form>
      <p className="mt-5 text-sm leading-6 text-muted-foreground">
        {oidcClientId
          ? "取消登录将安全返回原应用。"
          : "如果需要登录其他应用，请从目标应用发起登录。"}
      </p>
    </AuthShell>
  )
}
