import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  createApiClient,
  type Application,
  type CreateApplicationRequest,
  type CreateRepoConnectionRequest,
  type DeleteApplicationRequest,
  type DeleteRepoConnectionRequest,
  type RepoConnection,
  type UpdateApplicationRequest,
  type UpdateRepoConnectionRequest,
} from "@plateau/api/plateau/devops/v1"
import { ApplicationName } from "@plateau/api/plateau/devops/v1/application.crud"
import type { Location } from "@plateau/api/plateau/location/v1"
import {
  OrganizationMemberFields,
  ProjectMemberFields,
} from "@plateau/api/plateau/resourcemanager/v1/membership.crud"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { createTransport } from "@servora/proto-utils/client"
import { buildFilter } from "@servora/proto-utils/crud"

import { consoleHttpClient, createResourceManagerApi, handleIfUnauthenticated } from "@/api/client"
import { resolveConsoleError } from "@/api/errors"
import {
  consoleQueryKeys,
  useCurrentUserQuery,
  useOrganizationQuery,
  useProjectQuery,
} from "@/api/queries"
import { availableLocations } from "@/features/cloudrun/quota"
import { canManageServices, isTemporaryReadError } from "@/features/cloudrun/service-model"

export function createDevOpsApi(signal?: AbortSignal) {
  return createApiClient(createTransport(consoleHttpClient, { signal }))
}

export const devopsKeys = {
  locations: (project: string) => ["devops", project, "locations"] as const,
  repoConnections: (project: string) => ["devops", project, "repoConnections"] as const,
  applications: (project: string) => ["devops", project, "applications"] as const,
  application: (name: string) => ["devops", "application", name] as const,
}

function onRequestError(error: unknown): never {
  handleIfUnauthenticated(error)
  throw error
}

export function useDevOpsLocations(projectId: string) {
  const parent = ProjectName.format({ project: projectId })
  return useQuery({
    queryKey: devopsKeys.locations(projectId),
    staleTime: 60_000,
    queryFn: async ({ signal }) => {
      const { locationService } = createDevOpsApi(signal)
      const locations: Location[] = []
      let pageToken: string | undefined
      do {
        const page = await locationService
          .ListLocations({ parent, pageSize: 100, pageToken })
          .catch(onRequestError)
        locations.push(...(page.locations ?? []))
        pageToken = page.nextPageToken || undefined
      } while (pageToken)
      return availableLocations(locations, projectId)
    },
  })
}

export function useRepoConnections(projectId: string) {
  const parent = ProjectName.format({ project: projectId })
  return useQuery({
    queryKey: devopsKeys.repoConnections(projectId),
    queryFn: async ({ signal }) => {
      const { repoConnectionService } = createDevOpsApi(signal)
      const items: RepoConnection[] = []
      let pageToken: string | undefined
      do {
        const page = await repoConnectionService
          .ListRepoConnections({ parent, pageSize: 100, pageToken })
          .catch(onRequestError)
        items.push(...(page.repoConnections ?? []))
        pageToken = page.nextPageToken || undefined
      } while (pageToken)
      return items
    },
    refetchInterval: ({ state }) => {
      const hasReconciling = state.data?.some((item) => item.reconciling)
      return hasReconciling && (!state.error || isTemporaryReadError(state.error)) ? 2500 : false
    },
  })
}

export function useApplications(projectId: string) {
  const parent = ProjectName.format({ project: projectId })
  return useQuery({
    queryKey: devopsKeys.applications(projectId),
    queryFn: async ({ signal }) => {
      const { applicationService } = createDevOpsApi(signal)
      const items: Application[] = []
      let pageToken: string | undefined
      do {
        const page = await applicationService
          .ListApplications({ parent, pageSize: 100, pageToken })
          .catch(onRequestError)
        items.push(...(page.applications ?? []))
        pageToken = page.nextPageToken || undefined
      } while (pageToken)
      return items
    },
    refetchInterval: ({ state }) => {
      const hasReconciling = state.data?.some((item) => item.reconciling)
      return hasReconciling && (!state.error || isTemporaryReadError(state.error)) ? 2500 : false
    },
  })
}

export function useApplication(projectId: string, applicationId: string) {
  const name = ApplicationName.format({ project: projectId, application: applicationId })
  return useQuery({
    queryKey: devopsKeys.application(name),
    queryFn: ({ signal }) =>
      createDevOpsApi(signal)
        .applicationService.GetApplication({ name })
        .catch(onRequestError),
    refetchInterval: ({ state }) =>
      state.data?.reconciling && (!state.error || isTemporaryReadError(state.error)) ? 2500 : false,
  })
}

export function useDevOpsWriter(projectId: string) {
  const client = useQueryClient()
  const project = useProjectQuery(projectId)
  const orgId = OrganizationName.tryParse(project.data?.parent ?? "")?.organization
  const organization = useOrganizationQuery(orgId)
  const user = useCurrentUserQuery()
  const userId = user.data?.sub ?? ""
  const enabled =
    !!userId &&
    user.isSuccess &&
    project.data?.state === "PROJECT_STATE_ACTIVE" &&
    organization.data?.state === "ORGANIZATION_STATE_ACTIVE"
  const personalOwner =
    organization.data?.kind === "ORGANIZATION_KIND_PERSONAL" &&
    organization.data.ownerUserId === userId

  const membership = useQuery({
    queryKey: [...consoleQueryKeys.organizationMembers(orgId ?? ""), userId],
    enabled: enabled && !personalOwner,
    staleTime: 15_000,
    queryFn: async ({ signal }) => {
      const response = await createResourceManagerApi(signal)
        .membershipService.ListOrganizationMembers({
          parent: project.data?.parent,
          pageSize: 1,
          filter: buildFilter(OrganizationMemberFields, {
            field: OrganizationMemberFields.userId,
            operator: "=",
            value: userId,
          }),
        })
        .catch(onRequestError)
      return response.organizationMembers?.[0]?.role ?? null
    },
  })

  const binding = useQuery({
    queryKey: [...consoleQueryKeys.projectMembers(projectId), userId],
    enabled: enabled && !personalOwner,
    staleTime: 15_000,
    queryFn: async ({ signal }) => {
      const response = await createResourceManagerApi(signal)
        .membershipService.ListProjectMembers({
          parent: project.data?.name,
          pageSize: 2,
          filter: buildFilter(ProjectMemberFields, {
            field: ProjectMemberFields.actorId,
            operator: "=",
            value: userId,
          }),
        })
        .catch(onRequestError)
      return (
        response.projectMembers?.find(
          (member) => member.actorType === "MEMBER_ACTOR_TYPE_HUMAN"
        ) ?? null
      )
    },
  })

  const permitted =
    enabled &&
    (personalOwner ||
      canManageServices(
        userId,
        membership.isSuccess ? (membership.data ?? undefined) : undefined,
        binding.isSuccess ? (binding.data ?? undefined) : undefined
      ))
  const writable =
    permitted &&
    project.isSuccess &&
    organization.isSuccess &&
    organization.data.state === "ORGANIZATION_STATE_ACTIVE"

  async function runWrite<Result>(execute: () => Promise<Result>): Promise<Result> {
    try {
      return await execute()
    } catch (error) {
      toast.error(resolveConsoleError(error).message)
      onRequestError(error)
    }
  }

  return {
    writable,
    async createRepoConnection(request: CreateRepoConnectionRequest) {
      const created = await runWrite(() =>
        createDevOpsApi().repoConnectionService.CreateRepoConnection(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.repoConnections(projectId) })
      return created
    },
    async updateRepoConnection(request: UpdateRepoConnectionRequest) {
      const updated = await runWrite(() =>
        createDevOpsApi().repoConnectionService.UpdateRepoConnection(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.repoConnections(projectId) })
      return updated
    },
    async deleteRepoConnection(request: DeleteRepoConnectionRequest) {
      await runWrite(() =>
        createDevOpsApi().repoConnectionService.DeleteRepoConnection(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.repoConnections(projectId) })
    },
    async createApplication(request: CreateApplicationRequest) {
      const created = await runWrite(() =>
        createDevOpsApi().applicationService.CreateApplication(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.applications(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.repoConnections(projectId) })
      return created
    },
    async updateApplication(request: UpdateApplicationRequest) {
      const updated = await runWrite(() =>
        createDevOpsApi().applicationService.UpdateApplication(request)
      )
      if (updated.name) {
        client.setQueryData(devopsKeys.application(updated.name), updated)
      }
      void client.invalidateQueries({ queryKey: devopsKeys.applications(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.repoConnections(projectId) })
      return updated
    },
    async deleteApplication(request: DeleteApplicationRequest) {
      await runWrite(() =>
        createDevOpsApi().applicationService.DeleteApplication(request)
      )
      if (request.name) {
        client.removeQueries({ queryKey: devopsKeys.application(request.name) })
      }
      void client.invalidateQueries({ queryKey: devopsKeys.applications(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.repoConnections(projectId) })
    },
  }
}
