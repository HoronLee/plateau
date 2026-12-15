import { useEffect, useMemo, useRef } from "react"
import { useInfiniteQuery, useQuery, useQueryClient, type InfiniteData, type QueryClient, type UseInfiniteQueryResult } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  createApiClient,
  type CreateServiceRequest,
  type ListRevisionsResponse,
  type Revision,
  type Service,
  type UpdateServiceRequest,
} from "@plateau/api/plateau/cloudrun/v1"
import { RevisionName } from "@plateau/api/plateau/cloudrun/v1/revision.crud"
import { ServiceName } from "@plateau/api/plateau/cloudrun/v1/service.crud"
import type { Location } from "@plateau/api/plateau/location/v1"
import { LocationName } from "@plateau/api/plateau/location/v1/location.crud"
import { OrganizationMemberFields, ProjectMemberFields } from "@plateau/api/plateau/resourcemanager/v1/membership.crud"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { createTransport, type SSEOptions } from "@servora/proto-utils/client"
import { buildFilter } from "@servora/proto-utils/crud"

import { consoleHttpClient, createResourceManagerApi, handleIfUnauthenticated } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import { consoleQueryKeys, useCurrentUserQuery, useOrganizationQuery, useProjectQuery } from "@/api/queries"
import { availableLocations } from "./quota"
import { canManageServices, isDeploying, isTemporaryReadError } from "./service-model"
import { revisionHistory } from "./traffic"

export function createCloudRunApi(signal?: AbortSignal, sse?: SSEOptions) {
  return createApiClient(createTransport(consoleHttpClient, { signal, sse }))
}

const keys = {
  lists: (project: string) => ["cloudrun", project, "services"] as const,
  service: (name: string) => ["cloudrun", "service", name] as const,
  children: (name: string) => [...keys.service(name), "children"] as const,
}

export function refreshRevisionStatus(client: QueryClient, name: string) {
  const parent = ServiceName.format(RevisionName.parse(name))
  void client.invalidateQueries({ queryKey: keys.children(parent) })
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

function updating(service?: Service) {
  return service?.reconciling || isDeploying(service?.latestDeployment?.phase)
}

export function useService(name?: string, poll = false) {
  const client = useQueryClient()
  const query = useQuery({
    queryKey: keys.service(name ?? ""),
    enabled: !!name,
    gcTime: 0,
    queryFn: ({ signal }) => createCloudRunApi(signal).serviceService.GetService({ name })
      .catch(onRequestError),
    refetchInterval: ({ state }) =>
      poll && updating(state.data) && (!state.error || isTemporaryReadError(state.error)) ? 2500 : false,
  })
  const reconciling = updating(query.data)
  const pending = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (name && pending.current === name && query.isSuccess) {
      void client.invalidateQueries({ queryKey: keys.children(name) }, { cancelRefetch: false })
      if (!reconciling) {
        void client.invalidateQueries({ queryKey: keys.lists(ServiceName.parse(name).project) })
      }
    }
    pending.current = poll && reconciling ? name : undefined
  }, [client, name, poll, query.dataUpdatedAt, query.isSuccess, reconciling])
  return query
}

export function useRevisions(serviceName: string) {
  return useInfiniteQuery({
    ...pagination,
    queryKey: [...keys.children(serviceName), "revisions"],
    gcTime: 0,
    queryFn: ({ signal, pageParam }) => createCloudRunApi(signal).revisionService
      .ListRevisions({ parent: serviceName, pageSize: 25, pageToken: pageParam || undefined })
      .catch(onRequestError),
  })
}

export interface RevisionHistory {
  serviceName: string
  query: UseInfiniteQueryResult<InfiniteData<ListRevisionsResponse>>
  revisions: ReadonlyMap<string, Revision>
}

export function useRevisionHistory(serviceName: string): RevisionHistory {
  const query = useRevisions(serviceName)
  const revisions = useMemo(() => revisionHistory({ name: serviceName }, query.data?.pages), [serviceName, query.data])
  return { serviceName, query, revisions }
}

export function useRevision(name?: string) {
  const client = useQueryClient()
  const parent = name ? ServiceName.format(RevisionName.parse(name)) : ""
  return useQuery({
    queryKey: [...keys.children(parent), "revision", name],
    enabled: Boolean(name),
    gcTime: 0,
    queryFn: ({ signal }) => createCloudRunApi(signal).revisionService.GetRevision({ name })
      .catch(onRequestError),
    refetchInterval: ({ state }) => {
      if (!isDeploying(state.data?.deployment?.phase)) return false
      if (state.error && !isTemporaryReadError(state.error)) return false
      // While the service is reconciling its own refresh already invalidates child queries.
      return updating(client.getQueryData<Service>(keys.service(parent))) ? false : 2500
    },
  })
}

export function useServiceEvents(parent: string, filter: string | null) {
  return useInfiniteQuery({
    ...pagination,
    queryKey: [...keys.children(parent), "events", filter],
    enabled: filter !== null,
    gcTime: 0,
    queryFn: ({ signal, pageParam }) => createCloudRunApi(signal).serviceService
      .ListServiceEvents({ parent, filter: filter || undefined, pageToken: pageParam || undefined, pageSize: 100 })
      .catch(onRequestError),
  })
}

export function useServiceWriter(projectId: string) {
  const client = useQueryClient()
  const project = useProjectQuery(projectId)
  const orgId = OrganizationName.tryParse(project.data?.parent ?? "")?.organization
  const organization = useOrganizationQuery(orgId)
  const user = useCurrentUserQuery()
  const userId = user.data?.sub ?? ""
  const enabled = !!userId && user.isSuccess && project.data?.state === "PROJECT_STATE_ACTIVE" &&
    organization.data?.state === "ORGANIZATION_STATE_ACTIVE"
  const personalOwner = organization.data?.kind === "ORGANIZATION_KIND_PERSONAL" && organization.data.ownerUserId === userId
  const membership = useQuery({
    queryKey: [...consoleQueryKeys.organizationMembers(orgId ?? ""), userId],
    enabled: enabled && !personalOwner,
    staleTime: 15_000,
    queryFn: async ({ signal }) => {
      const response = await createResourceManagerApi(signal).membershipService.ListOrganizationMembers({
        parent: project.data?.parent, pageSize: 1,
        filter: buildFilter(OrganizationMemberFields, { field: OrganizationMemberFields.userId, operator: "=", value: userId }),
      }).catch(onRequestError)
      return response.organizationMembers?.[0]?.role ?? null
    },
  })
  const binding = useQuery({
    queryKey: [...consoleQueryKeys.projectMembers(projectId), userId],
    enabled: enabled && !personalOwner,
    staleTime: 15_000,
    queryFn: async ({ signal }) => {
      const response = await createResourceManagerApi(signal).membershipService.ListProjectMembers({
        parent: project.data?.name, pageSize: 2,
        filter: buildFilter(ProjectMemberFields, { field: ProjectMemberFields.actorId, operator: "=", value: userId }),
      }).catch(onRequestError)
      return response.projectMembers?.find((member) => member.actorType === "MEMBER_ACTOR_TYPE_HUMAN") ?? null
    },
  })
  const permitted = enabled && (personalOwner || canManageServices(userId,
    membership.isSuccess ? membership.data ?? undefined : undefined,
    binding.isSuccess ? binding.data ?? undefined : undefined))
  const canWrite = (current: typeof organization) => permitted && project.isSuccess &&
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
