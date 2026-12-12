import { useEffect, useRef } from "react"
import { useInfiniteQuery, useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  createApiClient,
  type CreateServiceRequest,
  type Service,
  type UpdateServiceRequest,
} from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import type { Location } from "@plateau/api/plateau/location/v1"
import { LocationName } from "@plateau/api/plateau/location/v1/location.crud"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { createTransport } from "@servora/proto-utils/client"

import { consoleHttpClient, handleIfUnauthenticated } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import { useOrganizationQuery, useProjectQuery } from "@/api/queries"
import { availableLocations } from "./quota"

export function createCloudRunApi(signal?: AbortSignal) {
  return createApiClient(createTransport(consoleHttpClient, { signal }))
}

const keys = {
  lists: (project: string) => ["cloudrun", project, "services"] as const,
  service: (name: string) => ["cloudrun", "service", name] as const,
  children: (name: string) => [...keys.service(name), "children"] as const,
}

function onRequestError(error: unknown): never {
  handleIfUnauthenticated(error)
  throw error
}

export function useLocations(project: string) {
  const parent = ProjectName.format({ project })
  return useQuery({
    queryKey: ["cloudrun", project, "locations"],
    staleTime: 60_000,
    queryFn: async ({ signal }) => {
      const { locationService } = createCloudRunApi(signal)
      const locations: Location[] = []
      let pageToken: string | undefined
      do {
        const page = await locationService.ListLocations({ parent, pageToken, pageSize: 100 })
          .catch(onRequestError)
        locations.push(...(page.locations ?? []))
        pageToken = page.nextPageToken
      } while (pageToken)
      return availableLocations(locations, project)
    },
  })
}

const pagination = {
  initialPageParam: "",
  getNextPageParam: (lastPage: { nextPageToken?: string }) => lastPage.nextPageToken || undefined,
}

export function useServices(project: string, location: string) {
  const parent = LocationName.format({ project, location })
  return useInfiniteQuery({
    ...pagination,
    queryKey: [...keys.lists(project), parent],
    queryFn: ({ signal, pageParam }) => createCloudRunApi(signal).serviceService
      .ListServices({ parent, pageSize: 25, pageToken: pageParam || undefined })
      .catch(onRequestError),
  })
}

export function useService(name?: string, poll = false) {
  const client = useQueryClient()
  const query = useQuery({
    queryKey: keys.service(name ?? ""),
    enabled: !!name,
    queryFn: ({ signal }) => createCloudRunApi(signal).serviceService.GetService({ name })
      .catch(onRequestError),
    refetchInterval: ({ state }) =>
      poll && state.status === "success" && state.data?.reconciling ? 2500 : false,
  })
  const reconciling = query.data?.reconciling === true
  const pending = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (name && pending.current === name && !reconciling) {
      void client.invalidateQueries({ queryKey: keys.children(name) })
      void client.invalidateQueries({ queryKey: keys.lists(ServiceName.parse(name).project) })
    }
    pending.current = reconciling ? name : undefined
  }, [client, name, reconciling])
  return query
}

export function useRevisions(serviceName: string) {
  return useInfiniteQuery({
    ...pagination,
    queryKey: [...keys.children(serviceName), "revisions"],
    queryFn: ({ signal, pageParam }) => createCloudRunApi(signal).revisionService
      .ListRevisions({ parent: serviceName, pageSize: 25, pageToken: pageParam || undefined })
      .catch(onRequestError),
  })
}

export function useRevision(name?: string) {
  const parent = name ? ServiceName.format(RevisionName.parse(name)) : ""
  return useQuery({
    queryKey: [...keys.children(parent), "revision", name],
    enabled: Boolean(name),
    queryFn: ({ signal }) => createCloudRunApi(signal).revisionService.GetRevision({ name })
      .catch(onRequestError),
  })
}

export function useServiceEvents(parent: string) {
  return useQuery({
    queryKey: [...keys.children(parent), "events"],
    queryFn: ({ signal }) => createCloudRunApi(signal).serviceService.ListServiceEvents({ parent })
      .catch(onRequestError),
  })
}

export function useServiceWriter(projectId: string) {
  const client = useQueryClient()
  const project = useProjectQuery(projectId)
  const orgId = OrganizationName.tryParse(project.data?.parent ?? "")?.organization
  const organization = useOrganizationQuery(orgId)
  const canWrite = (current: typeof organization) => project.isSuccess && project.data.state === "PROJECT_STATE_ACTIVE" &&
    current.isSuccess && current.data.state === "ORGANIZATION_STATE_ACTIVE"
  const writable = canWrite(organization)

  async function write<Result>(execute: () => Promise<Result>) {
    try {
      if (writable) {
        const current = await organization.refetch({ cancelRefetch: false, throwOnError: true })
        if (canWrite(current)) return await execute()
      }
    } catch (error) {
      toast.error(resolveConsoleError(error).message)
      onRequestError(error)
    }
    throw new Error("当前项目不可写。")
  }

  async function save(execute: () => Promise<Service>) {
    const service = await write(execute)
    const name = service.name!
    await client.cancelQueries({ queryKey: keys.service(name), exact: true })
    client.setQueryData(keys.service(name), service)
    void client.invalidateQueries({ queryKey: keys.lists(projectId) })
    void client.invalidateQueries({ queryKey: keys.children(name) })
    return service
  }

  return {
    writable,
    create: (request: CreateServiceRequest) =>
      save(() => createCloudRunApi().serviceService.CreateService(request)),
    update: (request: UpdateServiceRequest) =>
      save(() => createCloudRunApi().serviceService.UpdateService(request)),
    async remove({ name, etag }: Service) {
      await write(() => createCloudRunApi().serviceService.DeleteService({ name, etag }))
      client.removeQueries({ queryKey: keys.service(name!) })
      void client.invalidateQueries({ queryKey: keys.lists(projectId) })
    },
  }
}
