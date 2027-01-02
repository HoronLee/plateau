import { useQuery, useQueryClient } from "@tanstack/react-query"
import { toast } from "sonner"
import {
  createApiClient,
  type Application,
  type CreateApplicationRequest,
  type CreateEnvRequest,
  type CreateRepoConnRequest,
  type DeleteApplicationRequest,
  type DeleteEnvRequest,
  type DeleteRepoConnRequest,
  type Deployment,
  type DiscoverReposRequest,
  type Env,
  type InspectDeploymentResourceResponse,
  type Pipeline,
  type PipelineRunState,
  type RepoConn,
  type RepoRefSummary,
  type SetupRepoWebhookRequest,
  type StarterPipelinePreset,
  type UpdateApplicationRequest,
  type UpdateEnvRequest,
  type UpdateRepoConnRequest,
} from "@plateau/api/plateau/devops/v1"
import { ApplicationName } from "@plateau/api/plateau/devops/v1/application.crud"
import { DeploymentName } from "@plateau/api/plateau/devops/v1/deployment.crud"
import { PipelineRunName } from "@plateau/api/plateau/devops/v1/pipeline_run.crud"
import { RepoConnName } from "@plateau/api/plateau/devops/v1/repo_conn.crud"
import type { Location } from "@plateau/api/plateau/location/v1"
import {
  OrganizationMemberFields,
  ProjectMemberFields,
} from "@plateau/api/plateau/resourcemanager/v1/membership.crud"
import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"
import { createTransport, type SSEOptions } from "@servora/proto-utils/client"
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
import { isDeploymentTransient } from "./deployment-status"

export function createDevOpsApi(signal?: AbortSignal, sse?: SSEOptions) {
  return createApiClient(createTransport(consoleHttpClient, { signal, sse }))
}

export const devopsKeys = {
  locations: (project: string) => ["devops", project, "locations"] as const,
  repoConns: (project: string) => ["devops", project, "repoConns"] as const,
  envs: (project: string) => ["devops", project, "envs"] as const,
  applications: (project: string) => ["devops", project, "applications"] as const,
  application: (name: string) => ["devops", "application", name] as const,
  pipelines: (project: string, params: { repoConnId?: string; applicationId?: string; ref?: string }) =>
    ["devops", project, "pipelines", params] as const,
  pipeline: (name: string, ref?: string) => ["devops", "pipeline", name, ref ?? ""] as const,
  starterPipeline: (application: string, preset: StarterPipelinePreset) =>
    ["devops", "starterPipeline", application, preset] as const,
  pipelineRuns: (project: string, params: PipelineRunsQueryParams) =>
    ["devops", project, "pipelineRuns", params] as const,
  pipelineRun: (name: string) => ["devops", "pipelineRun", name] as const,
  artifactRepos: (project: string, params: ArtifactReposQueryParams) =>
    ["devops", project, "artifactRepos", params] as const,
  applicationArtifacts: (
    project: string,
    applicationId: string,
    params: ApplicationArtifactsQueryParams
  ) => ["devops", project, "applicationArtifacts", applicationId, params] as const,
  deployments: (
    project: string,
    params: { applicationId?: string; env?: string }
  ) => ["devops", project, "deployments", params] as const,
  deployment: (name: string) => ["devops", "deployment", name] as const,
  deploymentResource: (
    name: string,
    group: string,
    kind: string,
    resourceName: string
  ) => ["devops", "deploymentResource", name, group, kind, resourceName] as const,
}

export interface ArtifactReposQueryParams {
  query?: string
  pageSize?: number
  pageToken?: string
}

export interface ApplicationArtifactsQueryParams {
  query?: string
  pageSize?: number
  pageToken?: string
}

export interface PipelineRunsQueryParams {
  applicationId?: string
  repoConnId?: string
  pipelineName?: string
  state?: PipelineRunState
  targetBranch?: string
  pageSize?: number
  pageToken?: string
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

export function useRepoConns(projectId: string) {
  const parent = ProjectName.format({ project: projectId })
  return useQuery({
    queryKey: devopsKeys.repoConns(projectId),
    queryFn: async ({ signal }) => {
      const { repoConnService } = createDevOpsApi(signal)
      const items: RepoConn[] = []
      let pageToken: string | undefined
      do {
        const page = await repoConnService
          .ListRepoConns({ parent, pageSize: 100, pageToken })
          .catch(onRequestError)
        items.push(...(page.repoConns ?? []))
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

export function useEnvs(projectId: string) {
  const parent = ProjectName.format({ project: projectId })
  return useQuery({
    queryKey: devopsKeys.envs(projectId),
    queryFn: async ({ signal }) => {
      const { envService } = createDevOpsApi(signal)
      const items: Env[] = []
      let pageToken: string | undefined
      do {
        const page = await envService
          .ListEnvs({ parent, pageSize: 100, pageToken })
          .catch(onRequestError)
        items.push(...(page.envs ?? []))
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

export function useApplication(projectId?: string, applicationId?: string) {
  const name = projectId && applicationId
    ? ApplicationName.format({ project: projectId, application: applicationId })
    : ""
  return useQuery({
    queryKey: devopsKeys.application(name),
    enabled: Boolean(name),
    staleTime: 15_000,
    queryFn: ({ signal }) =>
      createDevOpsApi(signal)
        .applicationService.GetApplication({ name })
        .catch(onRequestError),
    refetchInterval: ({ state }) =>
      state.data?.reconciling && (!state.error || isTemporaryReadError(state.error)) ? 2500 : false,
  })
}

export function usePipelines(
  projectId: string,
  params: { repoConnId?: string; applicationId?: string; ref?: string; enabled?: boolean } = {}
) {
  const repoConnSegment = params.repoConnId?.trim() || "-"
  const parent = RepoConnName.format({
    project: projectId,
    repo_conn: repoConnSegment,
  })
  const keyParams = {
    repoConnId: params.repoConnId?.trim() || undefined,
    applicationId: params.applicationId?.trim() || undefined,
    ref: params.ref?.trim() || undefined,
  }
  return useQuery({
    queryKey: devopsKeys.pipelines(projectId, keyParams),
    enabled: params.enabled ?? true,
    staleTime: 15_000,
    queryFn: async ({ signal }) => {
      const { pipelineService } = createDevOpsApi(signal)
      const pipelines: Pipeline[] = []
      let repoRefs: RepoRefSummary[] = []
      let pageToken: string | undefined
      do {
        const page = await pipelineService
          .ListPipelines({
            parent,
            applicationId: keyParams.applicationId,
            ref: keyParams.ref,
            pageSize: 100,
            pageToken,
          })
          .catch(onRequestError)
        pipelines.push(...(page.pipelines ?? []))
        if (!pageToken) {
          repoRefs = page.repoRefs ?? []
        }
        pageToken = page.nextPageToken || undefined
      } while (pageToken)
      return { pipelines, repoRefs }
    },
  })
}

export function usePipeline(name: string | undefined, ref?: string) {
  return useQuery({
    queryKey: devopsKeys.pipeline(name ?? "", ref),
    enabled: Boolean(name),
    staleTime: 15_000,
    queryFn: ({ signal }) =>
      createDevOpsApi(signal)
        .pipelineService.GetPipeline({ name: name!, ref: ref?.trim() || undefined })
        .catch(onRequestError),
  })
}

export function useStarterPipeline(
  projectId: string,
  applicationId: string | undefined,
  preset: StarterPipelinePreset,
  enabled = true
) {
  const application = applicationId
    ? ApplicationName.format({ project: projectId, application: applicationId })
    : ""
  return useQuery({
    queryKey: devopsKeys.starterPipeline(application, preset),
    enabled: enabled && Boolean(application),
    staleTime: 30_000,
    queryFn: ({ signal }) =>
      createDevOpsApi(signal)
        .pipelineService.GetStarterPipeline({ application, preset })
        .catch(onRequestError),
  })
}

export function usePipelineRuns(
  projectId: string,
  params: PipelineRunsQueryParams & { enabled?: boolean } = {}
) {
  const parent = ProjectName.format({ project: projectId })
  const keyParams: PipelineRunsQueryParams = {
    applicationId: params.applicationId?.trim() || undefined,
    repoConnId: params.repoConnId?.trim() || undefined,
    pipelineName: params.pipelineName?.trim() || undefined,
    state: params.state,
    targetBranch: params.targetBranch?.trim() || undefined,
    pageSize: params.pageSize ?? 50,
    pageToken: params.pageToken,
  }
  return useQuery({
    queryKey: devopsKeys.pipelineRuns(projectId, keyParams),
    enabled: params.enabled ?? true,
    queryFn: async ({ signal }) => {
      const resp = await createDevOpsApi(signal)
        .pipelineRunService.ListPipelineRuns({ parent, ...keyParams })
        .catch(onRequestError)
      return {
        pipelineRuns: resp.pipelineRuns ?? [],
        nextPageToken: resp.nextPageToken ?? "",
        resultsDegraded: Boolean(resp.resultsDegraded),
      }
    },
    refetchInterval: ({ state }) => {
      const hasActive = state.data?.pipelineRuns.some(
        (run) =>
          run.state === "PIPELINE_RUN_STATE_QUEUED" ||
          run.state === "PIPELINE_RUN_STATE_RUNNING"
      )
      return hasActive && (!state.error || isTemporaryReadError(state.error)) ? 3000 : false
    },
  })
}

export function usePipelineRun(projectId?: string, runId?: string) {
  const name =
    projectId && runId
      ? PipelineRunName.format({ project: projectId, pipeline_run: runId })
      : ""
  return useQuery({
    queryKey: devopsKeys.pipelineRun(name),
    enabled: Boolean(name),
    queryFn: ({ signal }) =>
      createDevOpsApi(signal)
        .pipelineRunService.GetPipelineRun({ name })
        .catch(onRequestError),
    refetchInterval: ({ state }) => {
      const active =
        state.data?.state === "PIPELINE_RUN_STATE_QUEUED" ||
        state.data?.state === "PIPELINE_RUN_STATE_RUNNING"
      return active && (!state.error || isTemporaryReadError(state.error)) ? 3000 : false
    },
  })
}

export function useArtifactRepos(
  projectId: string,
  params: ArtifactReposQueryParams & { enabled?: boolean } = {}
) {
  const parent = ProjectName.format({ project: projectId })
  const keyParams: ArtifactReposQueryParams = {
    query: params.query?.trim() || undefined,
    pageSize: params.pageSize ?? 50,
    pageToken: params.pageToken,
  }
  return useQuery({
    queryKey: devopsKeys.artifactRepos(projectId, keyParams),
    enabled: params.enabled ?? true,
    staleTime: 15_000,
    queryFn: async ({ signal }) => {
      const resp = await createDevOpsApi(signal)
        .artifactService.ListArtifactRepos({ parent, ...keyParams })
        .catch(onRequestError)
      return {
        repos: resp.repos ?? [],
        nextPageToken: resp.nextPageToken ?? "",
        registryDegraded: Boolean(resp.registryDegraded),
        registryUrl: resp.registryUrl ?? "",
      }
    },
  })
}

export function useApplicationArtifacts(
  projectId: string,
  applicationId: string,
  params: ApplicationArtifactsQueryParams & { enabled?: boolean } = {}
) {
  const parent = ApplicationName.format({
    project: projectId,
    application: applicationId,
  })
  const keyParams: ApplicationArtifactsQueryParams = {
    query: params.query?.trim() || undefined,
    pageSize: params.pageSize ?? 25,
    pageToken: params.pageToken,
  }
  return useQuery({
    queryKey: devopsKeys.applicationArtifacts(projectId, applicationId, keyParams),
    enabled: (params.enabled ?? true) && Boolean(projectId && applicationId),
    staleTime: 15_000,
    queryFn: async ({ signal }) => {
      const resp = await createDevOpsApi(signal)
        .artifactService.ListArtifacts({ parent, ...keyParams })
        .catch(onRequestError)
      return {
        artifacts: resp.artifacts ?? [],
        nextPageToken: resp.nextPageToken ?? "",
        repo: resp.repo ?? "",
        registryWebUrl: resp.registryWebUrl ?? "",
        registryExternal: Boolean(resp.registryExternal),
        registryDegraded: Boolean(resp.registryDegraded),
      }
    },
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
    async createRepoConn(request: CreateRepoConnRequest) {
      const created = await runWrite(() =>
        createDevOpsApi().repoConnService.CreateRepoConn(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.repoConns(projectId) })
      return created
    },
    async updateRepoConn(request: UpdateRepoConnRequest) {
      const updated = await runWrite(() =>
        createDevOpsApi().repoConnService.UpdateRepoConn(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.repoConns(projectId) })
      return updated
    },
    async deleteRepoConn(request: DeleteRepoConnRequest) {
      await runWrite(() =>
        createDevOpsApi().repoConnService.DeleteRepoConn(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.repoConns(projectId) })
    },
    async discoverRepos(request: DiscoverReposRequest) {
      const resp = await runWrite(() =>
        createDevOpsApi().repoConnService.DiscoverRepos(request)
      )
      return resp.repos ?? []
    },
    async setupRepoWebhook(request: SetupRepoWebhookRequest) {
      const updated = await runWrite(() =>
        createDevOpsApi().repoConnService.SetupRepoWebhook(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.repoConns(projectId) })
      return updated
    },
    async createEnv(request: CreateEnvRequest) {
      const created = await runWrite(() =>
        createDevOpsApi().envService.CreateEnv(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.envs(projectId) })
      return created
    },
    async updateEnv(request: UpdateEnvRequest) {
      const updated = await runWrite(() =>
        createDevOpsApi().envService.UpdateEnv(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.envs(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.applications(projectId) })
      return updated
    },
    async deleteEnv(request: DeleteEnvRequest) {
      await runWrite(() =>
        createDevOpsApi().envService.DeleteEnv(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.envs(projectId) })
    },
    async createApplication(request: CreateApplicationRequest) {
      const created = await runWrite(() =>
        createDevOpsApi().applicationService.CreateApplication(request)
      )
      void client.invalidateQueries({ queryKey: devopsKeys.applications(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.repoConns(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.envs(projectId) })
      void client.invalidateQueries({ queryKey: ["devops", projectId, "deployments"] })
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
      void client.invalidateQueries({ queryKey: devopsKeys.repoConns(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.envs(projectId) })
      void client.invalidateQueries({ queryKey: ["devops", projectId, "deployments"] })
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
      void client.invalidateQueries({ queryKey: devopsKeys.repoConns(projectId) })
      void client.invalidateQueries({ queryKey: devopsKeys.envs(projectId) })
      void client.invalidateQueries({ queryKey: ["devops", projectId, "deployments"] })
    },
  }
}

export function useDeployments(
  projectId: string,
  params: { applicationId?: string; env?: string; enabled?: boolean } = {}
) {
  const applicationSegment = params.applicationId?.trim() || "-"
  const parent = ApplicationName.format({
    project: projectId,
    application: applicationSegment,
  })
  const keyParams = {
    applicationId: params.applicationId?.trim() || undefined,
    env: params.env?.trim() || undefined,
  }
  return useQuery({
    queryKey: devopsKeys.deployments(projectId, keyParams),
    enabled: (params.enabled ?? true) && Boolean(projectId),
    queryFn: async ({ signal }) => {
      const { deploymentService } = createDevOpsApi(signal)
      const items: Deployment[] = []
      let pageToken: string | undefined
      do {
        const page = await deploymentService
          .ListDeployments({
            parent,
            env: keyParams.env,
            pageSize: 200,
            pageToken,
          })
          .catch(onRequestError)
        items.push(...(page.deployments ?? []))
        pageToken = page.nextPageToken || undefined
      } while (pageToken)
      return items
    },
    refetchIntervalInBackground: false,
    refetchInterval: ({ state }) => {
      if (state.error && !isTemporaryReadError(state.error)) return false
      return state.data?.some(isDeploymentTransient) ? 5_000 : 15_000
    },
  })
}

export function useDeployment(
  projectId?: string,
  applicationId?: string,
  envId?: string
) {
  const name =
    projectId && applicationId && envId
      ? DeploymentName.format({
          project: projectId,
          application: applicationId,
          deployment: envId,
        })
      : ""
  return useQuery({
    queryKey: devopsKeys.deployment(name),
    enabled: Boolean(name),
    queryFn: ({ signal }) =>
      createDevOpsApi(signal)
        .deploymentService.GetDeployment({ name })
        .catch(onRequestError),
    refetchIntervalInBackground: false,
    refetchInterval: ({ state }) => {
      if (state.error && !isTemporaryReadError(state.error)) return false
      return isDeploymentTransient(state.data) ? 5_000 : 15_000
    },
  })
}

export function useDeploymentResourceInspect(
  deploymentName?: string,
  target?: { group?: string; kind: string; resourceName: string },
  enabled = true
) {
  const group = target?.group?.trim() ?? ""
  const kind = target?.kind?.trim() ?? ""
  const resourceName = target?.resourceName?.trim() ?? ""
  return useQuery<InspectDeploymentResourceResponse>({
    queryKey: devopsKeys.deploymentResource(
      deploymentName ?? "",
      group,
      kind,
      resourceName
    ),
    enabled: enabled && Boolean(deploymentName && kind && resourceName),
    queryFn: ({ signal }) =>
      createDevOpsApi(signal)
        .deploymentService.InspectDeploymentResource({
          name: deploymentName!,
          group: group || undefined,
          kind,
          resourceName,
        })
        .catch(onRequestError),
  })
}
