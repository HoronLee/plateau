"use client"

import type { ExternalIdentity } from "@plateau/api/plateau/iam/account/v1"
import type { ExternalIdentityProvider } from "@plateau/api/plateau/iam/authn/v1"
import {
  Clock,
  Link2,
  LoaderCircle,
  LogOut,
  Trash2,
  Unlink,
} from "lucide-react"
import { useRouter } from "next/navigation"
import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type FormEvent,
} from "react"

import { AccountCard, AccountShell } from "@/components/account-shell"
import {
  PasswordField,
  SubmitButton,
  TextField,
} from "@/components/form-controls"
import { IdpIcon } from "@/components/idp-buttons"
import { StatusMessage } from "@/components/status-message"
import { Button } from "@/components/ui/button"
import { useProfile } from "@/hooks/use-profile"
import { useSensitiveValue } from "@/hooks/use-sensitive-value"
import { useSingleFlight } from "@/hooks/use-single-flight"
import {
  isAccountInvalidState,
  isInvalidConfirmEmail,
  isInvalidPassword,
  isLastLoginMethod,
  isReauthRequired,
  isUnauthenticated,
  parseSecurityIdpCallback,
  requestErrorMessage,
} from "@/lib/errors"
import { createIamApi } from "@/lib/iam-api"
import {
  buildIdpLinkStartUrl,
  canUnlinkExternalIdentity,
  emailsMatchForConfirmation,
  resolveIdpDisplayName,
} from "@/lib/idp"
import { formatDateTime } from "@/lib/oidc-display"
import { validateEmail, validatePassword } from "@/lib/validation"

type ExternalIdentitiesLoadState =
  | { status: "loading" }
  | {
      status: "ready"
      identities: ExternalIdentity[]
      availableProviders: ExternalIdentityProvider[]
    }
  | { status: "error"; message: string }

function formatExternalAccountSummary(identity: ExternalIdentity): string {
  const name = identity.externalName?.trim()
  const email = identity.externalEmail?.trim()
  if (name && email && name !== email) {
    return `${name} · ${email}`
  }
  if (email) return email
  if (name) return name
  return identity.externalSubject?.trim() || "已关联外部身份"
}

export default function AccountSecurityPage() {
  const router = useRouter()
  const confirmCheckboxId = useId()
  const confirmErrorId = `${confirmCheckboxId}-error`
  const { state, reload } = useProfile()
  const currentPassword = useSensitiveValue()
  const newPassword = useSensitiveValue()
  const confirmation = useSensitiveValue()
  const deletePassword = useSensitiveValue()
  const { pending, run } = useSingleFlight()

  const [errors, setErrors] = useState<{
    current?: string
    next?: string
    confirmation?: string
  }>({})
  const [message, setMessage] = useState<{
    tone: "error" | "success"
    text: string
  } | null>(null)

  const [identitiesRevision, setIdentitiesRevision] = useState(0)
  const identitiesResolversRef = useRef<Array<() => void>>([])
  const [identitiesState, setIdentitiesState] =
    useState<ExternalIdentitiesLoadState>({
      status: "loading",
    })
  const [confirmingUnlinkIdpId, setConfirmingUnlinkIdpId] = useState<
    string | null
  >(null)
  const [linkingIdpId, setLinkingIdpId] = useState<string | null>(null)
  const [idpFeedback, setIdpFeedback] = useState<{
    tone: "error" | "success" | "info"
    text: string
  } | null>(null)

  const [deleteOpen, setDeleteOpen] = useState(false)
  const [deleteConfirmed, setDeleteConfirmed] = useState(false)
  const [deleteConfirmEmail, setDeleteConfirmEmail] = useState("")
  const [deleteReauthRequired, setDeleteReauthRequired] = useState(false)
  const [deleteErrors, setDeleteErrors] = useState<{
    confirmed?: string
    password?: string
    email?: string
  }>({})
  const [deleteMessage, setDeleteMessage] = useState<string | null>(null)

  const flushIdentitiesResolvers = useCallback(() => {
    const resolvers = identitiesResolversRef.current.splice(0)
    for (const resolve of resolvers) {
      resolve()
    }
  }, [])

  useEffect(() => {
    const controller = new AbortController()
    const params = new URLSearchParams(window.location.search)
    const rawCallback = parseSecurityIdpCallback(params)

    if (params.has("linked") || params.has("link_error")) {
      params.delete("linked")
      params.delete("link_error")
      const nextQuery = params.toString()
      window.history.replaceState(
        window.history.state,
        "",
        nextQuery
          ? `${window.location.pathname}?${nextQuery}${window.location.hash}`
          : `${window.location.pathname}${window.location.hash}`
      )
    }

    void createIamApi(controller.signal)
      .account.ListExternalIdentities({})
      .then(
        (response) => {
          if (controller.signal.aborted) return
          const identities = response.identities ?? []
          const availableProviders = response.availableProviders ?? []
          setIdentitiesState({
            status: "ready",
            identities,
            availableProviders,
          })
          if (rawCallback) {
            if (rawCallback.linkedIdpId) {
              const matched = identities.find(
                (item) => item.idpId === rawCallback.linkedIdpId
              )
              const resolved = parseSecurityIdpCallback(
                `linked=${encodeURIComponent(rawCallback.linkedIdpId)}`,
                matched ? resolveIdpDisplayName(matched) : null
              )
              if (resolved) {
                setIdpFeedback({ tone: resolved.tone, text: resolved.text })
              }
            } else {
              setIdpFeedback({
                tone: rawCallback.tone,
                text: rawCallback.text,
              })
            }
          }
          flushIdentitiesResolvers()
        },
        (err: unknown) => {
          if (controller.signal.aborted) return
          if (isUnauthenticated(err)) {
            flushIdentitiesResolvers()
            router.replace("/login/")
            return
          }
          if (rawCallback) {
            setIdpFeedback({ tone: rawCallback.tone, text: rawCallback.text })
          }
          setIdentitiesState({
            status: "error",
            message: requestErrorMessage(
              err,
              "无法读取第三方登录绑定列表，请重试"
            ),
          })
          flushIdentitiesResolvers()
        }
      )

    const handlePageShow = (event: PageTransitionEvent) => {
      if (!event.persisted) return
      setLinkingIdpId(null)
      setIdentitiesState({ status: "loading" })
      setIdentitiesRevision((current) => current + 1)
    }
    window.addEventListener("pageshow", handlePageShow)

    return () => {
      controller.abort()
      window.removeEventListener("pageshow", handlePageShow)
    }
  }, [flushIdentitiesResolvers, identitiesRevision, router])

  useEffect(() => {
    return () => {
      flushIdentitiesResolvers()
    }
  }, [flushIdentitiesResolvers])

  function reloadIdentities(showLoading = false): Promise<void> {
    if (showLoading) {
      setIdentitiesState({ status: "loading" })
    }
    setIdentitiesRevision((current) => current + 1)
    return new Promise<void>((resolve) => {
      identitiesResolversRef.current.push(resolve)
    })
  }

  const isBusy = pending || linkingIdpId !== null

  async function changePassword(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (isBusy) return

    const nextErrors = {
      current:
        validatePassword(currentPassword.current.current, "当前密码") ??
        undefined,
      next:
        validatePassword(newPassword.current.current, "新密码") ?? undefined,
      confirmation: !confirmation.current.current
        ? "请再次输入新密码"
        : confirmation.current.current !== newPassword.current.current
          ? "两次输入的新密码不一致"
          : undefined,
    }
    setErrors(nextErrors)
    setMessage(null)
    if (nextErrors.current || nextErrors.next || nextErrors.confirmation) return

    const submittedCurrent = currentPassword.current.current
    const submittedNext = newPassword.current.current
    const result = await run((signal) =>
      createIamApi(signal).account.ChangePassword({
        currentPassword: submittedCurrent,
        newPassword: submittedNext,
      })
    )
    currentPassword.clear()
    newPassword.clear()
    confirmation.clear()
    deletePassword.clear()

    if (result.status === "success") {
      setMessage({ tone: "success", text: "密码已更新，当前登录保持有效。" })
      return
    }
    if (result.status !== "failure") return
    if (isUnauthenticated(result.error)) {
      router.replace("/login/")
      return
    }
    if (isInvalidPassword(result.error)) {
      setMessage({
        tone: "error",
        text: "当前密码不正确，或新密码不符合要求。",
      })
      return
    }
    setMessage({
      tone: "error",
      text: requestErrorMessage(result.error, "密码未更新，请重新输入后重试"),
    })
  }

  async function setInitialPassword(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (isBusy) return

    const nextErrors = {
      next:
        validatePassword(newPassword.current.current, "新密码") ?? undefined,
      confirmation: !confirmation.current.current
        ? "请再次输入新密码"
        : confirmation.current.current !== newPassword.current.current
          ? "两次输入的新密码不一致"
          : undefined,
    }
    setErrors(nextErrors)
    setMessage(null)
    if (nextErrors.next || nextErrors.confirmation) return

    const submittedNext = newPassword.current.current
    const result = await run((signal) =>
      createIamApi(signal).account.SetPassword({
        newPassword: submittedNext,
      })
    )
    currentPassword.clear()
    newPassword.clear()
    confirmation.clear()
    deletePassword.clear()

    if (result.status === "success") {
      await reload()
      setMessage({
        tone: "success",
        text: "初始登录密码已设置，现在可同时使用邮箱密码与第三方账号登录。",
      })
      return
    }
    if (result.status !== "failure") return
    if (isUnauthenticated(result.error)) {
      router.replace("/login/")
      return
    }
    if (isAccountInvalidState(result.error)) {
      await reload()
      setMessage({
        tone: "success",
        text: "当前账户已设置登录密码，页面状态已刷新。",
      })
      return
    }
    if (isInvalidPassword(result.error)) {
      setMessage({
        tone: "error",
        text: "新密码不符合要求，请使用 8 至 128 个字符。",
      })
      return
    }
    setMessage({
      tone: "error",
      text: requestErrorMessage(result.error, "密码设置未完成，请重试"),
    })
  }

  function startLinkProvider(provider: ExternalIdentityProvider) {
    const idpId = provider.idpId?.trim()
    if (isBusy || !idpId) return
    setIdpFeedback(null)
    setConfirmingUnlinkIdpId(null)
    setLinkingIdpId(idpId)
    window.location.assign(buildIdpLinkStartUrl(idpId))
  }

  async function unlinkIdentity(identity: ExternalIdentity) {
    const idpId = identity.idpId?.trim()
    if (isBusy || !idpId) return

    const providerName = resolveIdpDisplayName(identity)
    setIdpFeedback(null)

    const result = await run((signal) =>
      createIamApi(signal).account.UnlinkExternalIdentity({ idpId })
    )

    if (result.status === "success") {
      setConfirmingUnlinkIdpId(null)
      await reloadIdentities(false)
      setIdpFeedback({
        tone: "success",
        text: `已解除与「${providerName}」的账号关联。`,
      })
      return
    }

    if (result.status !== "failure") return

    if (isUnauthenticated(result.error)) {
      router.replace("/login/")
      return
    }
    if (isLastLoginMethod(result.error)) {
      setConfirmingUnlinkIdpId(null)
      await Promise.all([reload(), reloadIdentities(false)])
      setIdpFeedback({
        tone: "error",
        text: "这是您唯一的登录方式，请先设置登录密码或关联其他第三方账号后再解绑",
      })
      return
    }
    setIdpFeedback({
      tone: "error",
      text: requestErrorMessage(
        result.error,
        `无法解绑「${providerName}」，请稍后重试`
      ),
    })
  }

  async function logout() {
    if (isBusy) return
    setMessage(null)
    const result = await run((signal) =>
      createIamApi(signal).session.Logout({})
    )
    currentPassword.clear()
    newPassword.clear()
    confirmation.clear()
    deletePassword.clear()

    if (result.status === "success") {
      window.location.assign("/login/")
      return
    }
    if (result.status !== "failure") return
    if (isUnauthenticated(result.error)) {
      window.location.assign("/login/")
      return
    }
    setMessage({
      tone: "error",
      text: requestErrorMessage(
        result.error,
        "无法确认是否已退出，请保持此页面并重试"
      ),
    })
  }

  function openDeleteConfirmation() {
    if (isBusy) return
    deletePassword.clear()
    setDeleteConfirmEmail("")
    setDeleteReauthRequired(false)
    setDeleteConfirmed(false)
    setDeleteErrors({})
    setDeleteMessage(null)
    setDeleteOpen(true)
  }

  function cancelDeleteConfirmation() {
    if (isBusy) return
    deletePassword.clear()
    setDeleteConfirmEmail("")
    setDeleteReauthRequired(false)
    setDeleteConfirmed(false)
    setDeleteErrors({})
    setDeleteMessage(null)
    setDeleteOpen(false)
  }

  async function deleteAccount(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (isBusy || state.status !== "ready") return

    const hasPassword = state.hasPassword
    const accountEmail = state.user.email?.trim() || ""

    let emailError: string | undefined
    if (!hasPassword) {
      const typedEmail = deleteConfirmEmail.trim()
      if (!typedEmail) {
        emailError = "请输入当前账户邮箱"
      } else {
        const formatErr = validateEmail(typedEmail)
        if (formatErr) {
          emailError = formatErr
        } else if (
          accountEmail &&
          !emailsMatchForConfirmation(typedEmail, accountEmail)
        ) {
          emailError = "输入的确认邮箱与当前账户邮箱不一致"
        }
      }
    }

    const nextDeleteErrors = {
      confirmed: deleteConfirmed ? undefined : "请先勾选确认删除账户的影响",
      password: hasPassword
        ? (validatePassword(deletePassword.current.current, "当前密码") ??
          undefined)
        : undefined,
      email: emailError,
    }
    setDeleteErrors(nextDeleteErrors)
    setDeleteMessage(null)
    setDeleteReauthRequired(false)
    setMessage(null)
    if (
      nextDeleteErrors.confirmed ||
      nextDeleteErrors.password ||
      nextDeleteErrors.email
    ) {
      return
    }

    const submittedCurrent = deletePassword.current.current
    const submittedEmail = deleteConfirmEmail.trim()
    const result = await run((signal) =>
      createIamApi(signal).account.DeleteAccount(
        hasPassword
          ? { currentPassword: submittedCurrent }
          : { confirmEmail: submittedEmail }
      )
    )
    currentPassword.clear()
    newPassword.clear()
    confirmation.clear()
    deletePassword.clear()

    if (result.status === "success") {
      window.location.assign("/login/")
      return
    }
    if (result.status !== "failure") return
    if (isUnauthenticated(result.error)) {
      window.location.assign("/login/")
      return
    }
    if (isInvalidPassword(result.error)) {
      setDeleteErrors({ password: "当前密码不正确" })
      return
    }
    if (isInvalidConfirmEmail(result.error)) {
      setDeleteErrors({ email: "输入的确认邮箱与当前账户邮箱不一致" })
      return
    }
    if (isReauthRequired(result.error)) {
      setDeleteReauthRequired(true)
      setDeleteMessage(
        "为保障安全，注销无密码账户需在最近 10 分钟内完成过登录验证"
      )
      return
    }
    setDeleteMessage(
      requestErrorMessage(
        result.error,
        "无法确认是否已完成删除，请刷新或重新确认账户状态"
      )
    )
  }

  if (state.status === "loading" || state.status === "unauthenticated") {
    return (
      <AccountShell
        title="安全性与登录"
        description="管理用于登录 Plateau 账户的密码、第三方关联身份、当前设备会话以及账户生命周期操作。"
      >
        <div className="rounded-2xl border bg-card p-6 shadow-2xs">
          <p className="text-sm text-muted-foreground" role="status">
            正在确认账户状态…
          </p>
        </div>
      </AccountShell>
    )
  }

  if (state.status === "error") {
    return (
      <AccountShell
        title="安全性与登录"
        description="管理用于登录 Plateau 账户的密码、第三方关联身份、当前设备会话以及账户生命周期操作。"
      >
        <div className="rounded-2xl border bg-card p-6 shadow-2xs">
          <StatusMessage tone="error">{state.message}</StatusMessage>
          <Button className="mt-4 h-10" onClick={() => void reload()}>
            重新加载
          </Button>
        </div>
      </AccountShell>
    )
  }

  const { hasPassword } = state

  return (
    <AccountShell
      title="安全性与登录"
      description="管理用于登录 Plateau 账户的密码、第三方关联身份、当前设备会话以及账户生命周期操作。"
      user={state.user}
      email={state.user.email}
    >
      {message ? (
        <StatusMessage tone={message.tone}>{message.text}</StatusMessage>
      ) : null}

      <AccountCard
        id="password"
        title={
          hasPassword ? "登录密码 — 修改当前密码" : "登录密码 — 设置初始密码"
        }
        description={
          hasPassword
            ? "修改密码后当前设备登录继续有效，其他设备的登录与第三方授权会话将立即失效。"
            : "设置密码后可同时使用邮箱密码与第三方账号登录，当前设备会话将继续保持有效。"
        }
      >
        {hasPassword ? (
          <form
            key="change-password-form"
            className="grid gap-5 px-5 py-5 sm:px-6 sm:py-6"
            onSubmit={changePassword}
            noValidate
            aria-busy={isBusy}
          >
            <PasswordField
              label="当前密码"
              name="current-password"
              autoComplete="current-password"
              value={currentPassword.value}
              error={errors.current}
              disabled={isBusy}
              onChange={(event) => currentPassword.setValue(event.target.value)}
              required
            />
            <PasswordField
              label="新密码"
              name="new-password"
              autoComplete="new-password"
              value={newPassword.value}
              error={errors.next}
              hint="使用 8 至 128 个字符"
              disabled={isBusy}
              onChange={(event) => newPassword.setValue(event.target.value)}
              required
            />
            <PasswordField
              label="确认新密码"
              name="new-password-confirmation"
              autoComplete="new-password"
              value={confirmation.value}
              error={errors.confirmation}
              disabled={isBusy}
              onChange={(event) => confirmation.setValue(event.target.value)}
              required
            />
            <div>
              <SubmitButton
                pending={pending}
                disabled={isBusy}
                className="sm:w-fit sm:px-6"
              >
                更新密码
              </SubmitButton>
            </div>
          </form>
        ) : (
          <form
            key="set-initial-password-form"
            className="grid gap-5 px-5 py-5 sm:px-6 sm:py-6"
            onSubmit={setInitialPassword}
            noValidate
            aria-busy={isBusy}
          >
            <StatusMessage tone="info">
              您当前通过第三方账号登录，尚未设置本地密码。设置密码后，您可同时使用邮箱密码与已关联的第三方账号登录。
            </StatusMessage>
            <PasswordField
              label="新密码"
              name="new-password"
              autoComplete="new-password"
              value={newPassword.value}
              error={errors.next}
              hint="使用 8 至 128 个字符"
              disabled={isBusy}
              onChange={(event) => newPassword.setValue(event.target.value)}
              required
            />
            <PasswordField
              label="确认新密码"
              name="new-password-confirmation"
              autoComplete="new-password"
              value={confirmation.value}
              error={errors.confirmation}
              disabled={isBusy}
              onChange={(event) => confirmation.setValue(event.target.value)}
              required
            />
            <div>
              <SubmitButton
                pending={pending}
                disabled={isBusy}
                className="sm:w-fit sm:px-6"
              >
                设置登录密码
              </SubmitButton>
            </div>
          </form>
        )}
      </AccountCard>

      <AccountCard
        id="external-identities"
        title="第三方登录账号 — 关联外部身份"
        description="将外部身份提供商账号关联至您的 Plateau 账户，以便使用第三方身份一键安全登录。"
        badge={
          identitiesState.status === "ready" &&
          identitiesState.identities.length > 0 ? (
            <span className="inline-flex items-center rounded-full border bg-muted/60 px-2.5 py-0.5 text-xs font-medium text-muted-foreground">
              已关联 {identitiesState.identities.length} 个账号
            </span>
          ) : undefined
        }
      >
        <div className="divide-y">
          {idpFeedback ? (
            <div className="px-5 py-4 sm:px-6">
              <StatusMessage tone={idpFeedback.tone}>
                {idpFeedback.text}
              </StatusMessage>
            </div>
          ) : null}

          {identitiesState.status === "loading" ? (
            <div className="px-5 py-6 sm:px-6">
              <p className="text-sm text-muted-foreground" role="status">
                正在加载第三方登录绑定状态…
              </p>
            </div>
          ) : identitiesState.status === "error" ? (
            <div className="px-5 py-6 sm:px-6">
              <StatusMessage tone="error">
                {identitiesState.message}
              </StatusMessage>
              <Button
                type="button"
                variant="outline"
                className="mt-4 h-9"
                disabled={isBusy}
                onClick={() => void reloadIdentities(true)}
              >
                重新加载
              </Button>
            </div>
          ) : identitiesState.identities.length === 0 &&
            identitiesState.availableProviders.length === 0 ? (
            <div className="px-5 py-8 text-sm text-muted-foreground sm:px-6">
              当前平台暂未开放可用的第三方登录方式。
            </div>
          ) : (
            <>
              {identitiesState.identities.length > 0 ? (
                <ul className="divide-y" aria-label="已关联的第三方账号">
                  {identitiesState.identities.map((identity, index) => {
                    const idpId = identity.idpId?.trim() || ""
                    const itemKey = idpId || `identity-${index}`
                    const providerName = resolveIdpDisplayName(identity)
                    const isDisabledProvider =
                      identity.idpStatus === "IDENTITY_PROVIDER_STATUS_DISABLED"
                    const allowUnlink = canUnlinkExternalIdentity(
                      hasPassword,
                      identitiesState.identities.length
                    )
                    const isConfirming =
                      Boolean(idpId) &&
                      allowUnlink &&
                      confirmingUnlinkIdpId === idpId
                    const lastUsedAt = formatDateTime(identity.lastLoginTime)
                    const createdAt = formatDateTime(identity.createTime)

                    return (
                      <li key={itemKey} className="px-5 py-5 sm:px-6">
                        <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
                          <div className="flex min-w-0 items-start gap-3.5">
                            <IdpIcon provider={identity} size="md" />
                            <div className="min-w-0 flex-1 space-y-1.5">
                              <div className="flex flex-wrap items-center gap-2">
                                <h3 className="text-base font-semibold text-foreground">
                                  {providerName}
                                </h3>
                                {isDisabledProvider ? (
                                  <span className="inline-flex items-center rounded-full border border-amber-500/35 bg-amber-500/10 px-2 py-0.5 text-xs font-medium text-amber-700 dark:text-amber-400">
                                    已停用
                                  </span>
                                ) : null}
                              </div>

                              <p className="truncate text-sm text-muted-foreground">
                                {formatExternalAccountSummary(identity)}
                              </p>

                              {lastUsedAt || createdAt ? (
                                <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
                                  <Clock
                                    className="size-3.5 shrink-0"
                                    aria-hidden="true"
                                  />
                                  <span>
                                    {lastUsedAt
                                      ? `最近使用：${lastUsedAt}`
                                      : `关联时间：${createdAt}`}
                                  </span>
                                </p>
                              ) : null}

                              {!allowUnlink ? (
                                <p className="pt-0.5 text-xs leading-5 text-muted-foreground">
                                  这是您当前唯一的登录方式，为防止账户锁死暂不可解绑。请先在上方设置初始登录密码，或关联其他第三方账号。
                                </p>
                              ) : null}
                            </div>
                          </div>

                          {idpId && !isConfirming ? (
                            <div className="shrink-0">
                              <Button
                                type="button"
                                variant="outline"
                                className="h-9 w-full sm:w-auto"
                                disabled={isBusy || !allowUnlink}
                                onClick={() => {
                                  setIdpFeedback(null)
                                  setConfirmingUnlinkIdpId(idpId)
                                }}
                              >
                                <Unlink className="size-4" aria-hidden="true" />
                                解绑
                              </Button>
                            </div>
                          ) : null}
                        </div>

                        {isConfirming ? (
                          <div
                            className="mt-4 rounded-xl border border-destructive/30 bg-destructive/5 p-4"
                            role="region"
                            aria-label={`确认解绑 ${providerName}`}
                            aria-busy={isBusy}
                          >
                            <p className="text-sm leading-6 text-foreground">
                              解绑后，您将无法再使用{" "}
                              <strong className="font-semibold">
                                {providerName}
                              </strong>{" "}
                              直接登录当前 Plateau 账户。
                            </p>
                            <div className="mt-3.5 flex flex-col gap-2.5 sm:flex-row">
                              <Button
                                type="button"
                                variant="destructive"
                                className="h-9 sm:w-auto"
                                disabled={isBusy}
                                onClick={() => void unlinkIdentity(identity)}
                              >
                                {pending ? (
                                  <LoaderCircle
                                    className="animate-spin"
                                    aria-hidden="true"
                                  />
                                ) : null}
                                确认解绑
                              </Button>
                              <Button
                                type="button"
                                variant="outline"
                                className="h-9 sm:w-auto"
                                disabled={isBusy}
                                onClick={() => setConfirmingUnlinkIdpId(null)}
                              >
                                取消
                              </Button>
                            </div>
                          </div>
                        ) : null}
                      </li>
                    )
                  })}
                </ul>
              ) : null}

              {identitiesState.availableProviders.filter((item) =>
                Boolean(item.idpId?.trim())
              ).length > 0 ? (
                <div className="px-5 py-5 sm:px-6">
                  {identitiesState.identities.length > 0 ? (
                    <h3 className="mb-3.5 text-xs font-medium tracking-wide text-muted-foreground uppercase">
                      可关联的第三方账号
                    </h3>
                  ) : null}
                  <ul className="grid gap-3" aria-label="可关联的第三方账号">
                    {identitiesState.availableProviders
                      .filter((item) => Boolean(item.idpId?.trim()))
                      .map((provider) => {
                        const idpId = provider.idpId!.trim()
                        const providerName = resolveIdpDisplayName(provider)
                        const isProviderLinking = linkingIdpId === idpId

                        return (
                          <li
                            key={idpId}
                            className="flex flex-col gap-3 rounded-xl border bg-muted/20 p-3.5 sm:flex-row sm:items-center sm:justify-between"
                          >
                            <div className="flex min-w-0 items-center gap-3">
                              <IdpIcon provider={provider} size="md" />
                              <div className="min-w-0">
                                <p className="truncate text-sm font-semibold text-foreground">
                                  {providerName}
                                </p>
                                <p className="text-xs text-muted-foreground">
                                  关联后可使用该账号一键登录
                                </p>
                              </div>
                            </div>
                            <Button
                              type="button"
                              variant="outline"
                              className="h-9 w-full shrink-0 sm:w-auto"
                              disabled={isBusy}
                              onClick={() => startLinkProvider(provider)}
                            >
                              {isProviderLinking ? (
                                <LoaderCircle
                                  className="size-4 animate-spin"
                                  aria-hidden="true"
                                />
                              ) : (
                                <Link2 className="size-4" aria-hidden="true" />
                              )}
                              关联账号
                            </Button>
                          </li>
                        )
                      })}
                  </ul>
                </div>
              ) : null}
            </>
          )}
        </div>
      </AccountCard>

      <AccountCard
        id="session"
        title="会话管理 — 退出当前设备登录"
        description="结束当前浏览器的登录会话。仅在服务端确认注销成功后，页面才会返回登录入口。"
      >
        <div className="flex flex-col gap-4 px-5 py-5 sm:flex-row sm:items-center sm:justify-between sm:px-6">
          <div className="space-y-1">
            <p className="text-sm font-medium text-foreground">
              当前浏览器会话
            </p>
            <p className="text-sm text-muted-foreground">
              已登录账号：{state.user.email || "当前用户"}
            </p>
          </div>
          <Button
            type="button"
            variant="outline"
            className="h-10 sm:w-fit"
            disabled={isBusy}
            onClick={() => void logout()}
          >
            {pending ? (
              <LoaderCircle className="animate-spin" aria-hidden="true" />
            ) : (
              <LogOut aria-hidden="true" />
            )}
            退出当前设备登录
          </Button>
        </div>
      </AccountCard>

      <AccountCard
        id="delete-account"
        tone="danger"
        title="危险区域 — 删除账户"
        description="删除账户将立即退出所有设备并撤销全部登录与授权会话。删除后该邮箱仍保持占用，无法用于重新注册；自助删除不会永久擦除账户数据，仅平台管理员可恢复。"
      >
        <div className="px-5 py-5 sm:px-6 sm:py-6">
          {!deleteOpen ? (
            <Button
              type="button"
              variant="destructive"
              className="h-10"
              disabled={isBusy}
              onClick={openDeleteConfirmation}
            >
              <Trash2 aria-hidden="true" />
              删除账户
            </Button>
          ) : (
            <form
              className="grid gap-5"
              onSubmit={deleteAccount}
              noValidate
              aria-busy={isBusy}
            >
              {deleteMessage ? (
                <div className="grid gap-3">
                  <StatusMessage tone="error">{deleteMessage}</StatusMessage>
                  {deleteReauthRequired ? (
                    <div>
                      <Button
                        type="button"
                        variant="outline"
                        className="h-9 sm:w-fit"
                        disabled={isBusy}
                        onClick={() => void logout()}
                      >
                        <LogOut className="size-4" aria-hidden="true" />
                        退出并重新登录
                      </Button>
                    </div>
                  ) : null}
                </div>
              ) : null}
              <div className="grid gap-2">
                <label
                  htmlFor={confirmCheckboxId}
                  className="flex items-start gap-2.5 text-sm leading-6"
                >
                  <input
                    id={confirmCheckboxId}
                    type="checkbox"
                    checked={deleteConfirmed}
                    disabled={isBusy}
                    aria-invalid={Boolean(deleteErrors.confirmed)}
                    aria-describedby={
                      deleteErrors.confirmed ? confirmErrorId : undefined
                    }
                    onChange={(event) => {
                      setDeleteConfirmed(event.target.checked)
                      if (event.target.checked && deleteErrors.confirmed) {
                        setDeleteErrors((current) => ({
                          ...current,
                          confirmed: undefined,
                        }))
                      }
                    }}
                    className="mt-1 size-4 shrink-0 rounded border-input accent-destructive outline-none focus-visible:ring-3 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50"
                  />
                  <span>
                    我已知晓删除账户会立即退出所有设备、邮箱继续保留占用，且仅可由平台管理员恢复。
                  </span>
                </label>
                {deleteErrors.confirmed ? (
                  <p
                    id={confirmErrorId}
                    className="text-sm text-destructive"
                    role="alert"
                  >
                    {deleteErrors.confirmed}
                  </p>
                ) : null}
              </div>
              {hasPassword ? (
                <PasswordField
                  label="当前密码"
                  name="delete-current-password"
                  autoComplete="current-password"
                  value={deletePassword.value}
                  error={deleteErrors.password}
                  disabled={isBusy}
                  onChange={(event) => {
                    if (deleteErrors.password) {
                      setDeleteErrors((current) => ({
                        ...current,
                        password: undefined,
                      }))
                    }
                    deletePassword.setValue(event.target.value)
                  }}
                  required
                />
              ) : (
                <TextField
                  label="当前账户邮箱"
                  name="delete-confirm-email"
                  type="email"
                  inputMode="email"
                  autoComplete="email"
                  placeholder={state.user.email || undefined}
                  hint={
                    state.user.email
                      ? `请输入 ${state.user.email} 以确认删除当前账户`
                      : "请输入当前账户主邮箱以确认删除"
                  }
                  value={deleteConfirmEmail}
                  error={deleteErrors.email}
                  disabled={isBusy}
                  onChange={(event) => {
                    if (deleteErrors.email) {
                      setDeleteErrors((current) => ({
                        ...current,
                        email: undefined,
                      }))
                    }
                    setDeleteConfirmEmail(event.target.value)
                  }}
                  required
                />
              )}
              <div className="flex flex-col gap-3 sm:flex-row">
                <SubmitButton
                  variant="destructive"
                  pending={pending}
                  disabled={isBusy || !deleteConfirmed}
                  className="sm:w-fit"
                >
                  确认删除账户
                </SubmitButton>
                <Button
                  type="button"
                  variant="outline"
                  className="h-10 sm:w-fit"
                  disabled={isBusy}
                  onClick={cancelDeleteConfirmation}
                >
                  取消
                </Button>
              </div>
            </form>
          )}
        </div>
      </AccountCard>
    </AccountShell>
  )
}
