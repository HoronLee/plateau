"use client"

import type { plateauiamuserv1_User } from "@plateau/api/plateau/iam/account/v1"
import {
  createContext,
  createElement,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react"
import { useRouter } from "next/navigation"

import { isUnauthenticated, requestErrorMessage } from "@/lib/errors"
import { createIamApi } from "@/lib/iam-api"

export type ProfileState =
  | { status: "loading"; user: null; message: null }
  | {
      status: "ready"
      user: plateauiamuserv1_User
      hasPassword: boolean
      message: null
    }
  | { status: "error"; user: null; message: string }
  | { status: "unauthenticated"; user: null; message: null }

export interface ProfileController {
  state: ProfileState
  reload(): Promise<void>
  setUser(user: plateauiamuserv1_User): void
}

const AccountProfileContext = createContext<ProfileController | null>(null)

function useStandaloneProfile(enabled: boolean): ProfileController {
  const router = useRouter()
  const [revision, setRevision] = useState(0)
  const reloadResolversRef = useRef<Array<() => void>>([])
  const [state, setState] = useState<ProfileState>({
    status: "loading",
    user: null,
    message: null,
  })

  const flushReloadResolvers = useCallback(() => {
    const resolvers = reloadResolversRef.current.splice(0)
    for (const resolve of resolvers) {
      resolve()
    }
  }, [])

  useEffect(() => {
    if (!enabled) {
      flushReloadResolvers()
      return
    }
    const controller = new AbortController()
    void createIamApi(controller.signal)
      .account.GetProfile({})
      .then(
        (response) => {
          if (controller.signal.aborted) return
          setState(
            response.user
              ? {
                  status: "ready",
                  user: response.user,
                  hasPassword: Boolean(response.hasPassword),
                  message: null,
                }
              : {
                  status: "error",
                  user: null,
                  message: "账户资料响应不完整，请重试",
                }
          )
          flushReloadResolvers()
        },
        (error: unknown) => {
          if (controller.signal.aborted) return
          if (isUnauthenticated(error)) {
            setState({ status: "unauthenticated", user: null, message: null })
            flushReloadResolvers()
            router.replace("/login/")
            return
          }
          setState({
            status: "error",
            user: null,
            message: requestErrorMessage(error, "无法读取账户资料，请重试"),
          })
          flushReloadResolvers()
        }
      )

    const handlePageShow = (event: PageTransitionEvent) => {
      if (!event.persisted) return
      setState({ status: "loading", user: null, message: null })
      setRevision((current) => current + 1)
    }
    window.addEventListener("pageshow", handlePageShow)

    return () => {
      controller.abort()
      window.removeEventListener("pageshow", handlePageShow)
    }
  }, [enabled, flushReloadResolvers, router, revision])

  useEffect(() => {
    return () => {
      flushReloadResolvers()
    }
  }, [flushReloadResolvers])

  const reload = useCallback((): Promise<void> => {
    setState((current) =>
      current.status === "ready"
        ? current
        : { status: "loading", user: null, message: null }
    )
    setRevision((current) => current + 1)
    return new Promise<void>((resolve) => {
      reloadResolversRef.current.push(resolve)
    })
  }, [])

  const setUser = useCallback((user: plateauiamuserv1_User) => {
    setState((current) => ({
      status: "ready",
      user,
      hasPassword: current.status === "ready" ? current.hasPassword : false,
      message: null,
    }))
  }, [])

  return useMemo(
    () => ({
      state,
      reload,
      setUser,
    }),
    [reload, setUser, state]
  )
}

export function AccountProfileProvider({ children }: { children: ReactNode }) {
  const controller = useStandaloneProfile(true)
  return createElement(
    AccountProfileContext.Provider,
    { value: controller },
    children
  )
}

export function useProfile(): ProfileController {
  const shared = useContext(AccountProfileContext)
  const fallback = useStandaloneProfile(shared === null)
  return shared ?? fallback
}
