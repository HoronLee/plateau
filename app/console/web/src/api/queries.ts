import { useQuery } from "@tanstack/react-query"
import type {
  Organization,
  Project,
  ServiceAccount,
} from "@plateau/api/plateau/resourcemanager/v1"

import { OrganizationName } from "@plateau/api/plateau/resourcemanager/v1/organization.crud"
import { ProjectName } from "@plateau/api/plateau/resourcemanager/v1/project.crud"

import {
  createResourceManagerApi,
  fetchCurrentUserInfo,
  handleIfUnauthenticated,
} from "@/api/client"

export const consoleQueryKeys = {
  currentUser: ["currentUser"] as const,
  organizations: (showDeleted = false) =>
    ["organizations", { showDeleted }] as const,
  organization: (orgId: string) => ["organization", orgId] as const,
  organizationMembers: (orgId: string) =>
    ["organizationMembers", orgId] as const,
  projects: (orgId: string, showDeleted = false) =>
    ["projects", orgId, { showDeleted }] as const,
  project: (projectId: string) => ["project", projectId] as const,
  projectMembers: (projectId: string) =>
    ["projectMembers", projectId] as const,
  serviceAccounts: (projectId: string) =>
    ["serviceAccounts", projectId] as const,
  orgServiceAccounts: (orgId: string) =>
    ["orgServiceAccounts", orgId] as const,
  serviceAccountKeys: (saName: string) =>
    ["serviceAccountKeys", saName] as const,
}

export function useCurrentUserQuery() {
  return useQuery({
    queryKey: consoleQueryKeys.currentUser,
    queryFn: async ({ signal }) => {
      try {
        return await fetchCurrentUserInfo(signal)
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
    placeholderData: (previousData) => previousData,
    staleTime: 60_000,
    retry: false,
  })
}

export function useOrganizationsQuery(showDeleted = false) {
  return useQuery({
    queryKey: consoleQueryKeys.organizations(showDeleted),
    queryFn: async ({ signal }): Promise<Organization[]> => {
      try {
        const res = await createResourceManagerApi(
          signal
        ).organizationService.ListOrganizations({
          pageSize: 200,
          showDeleted,
        })
        return res.organizations ?? []
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
    staleTime: 15_000,
  })
}

export function useOrganizationQuery(orgId?: string) {
  return useQuery({
    queryKey: consoleQueryKeys.organization(orgId ?? ""),
    enabled: Boolean(orgId),
    queryFn: async ({ signal }): Promise<Organization> => {
      try {
        return await createResourceManagerApi(
          signal
        ).organizationService.GetOrganization({
          name: OrganizationName.format({ organization: orgId! }),
        })
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
    staleTime: 15_000,
  })
}

export function useProjectsQuery(orgId?: string, showDeleted = false) {
  return useQuery({
    queryKey: consoleQueryKeys.projects(orgId ?? "", showDeleted),
    enabled: Boolean(orgId),
    queryFn: async ({ signal }): Promise<Project[]> => {
      try {
        const res = await createResourceManagerApi(
          signal
        ).projectService.ListProjects({
          parent: OrganizationName.format({ organization: orgId! }),
          pageSize: 200,
          showDeleted,
        })
        return res.projects ?? []
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
    staleTime: 15_000,
  })
}

export function useProjectQuery(projectId?: string) {
  return useQuery({
    queryKey: consoleQueryKeys.project(projectId ?? ""),
    enabled: Boolean(projectId),
    queryFn: async ({ signal }): Promise<Project> => {
      try {
        return await createResourceManagerApi(
          signal
        ).projectService.GetProject({
          name: ProjectName.format({ project: projectId! }),
        })
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
    staleTime: 15_000,
  })
}

export function useOrganizationMembersQuery(orgId?: string) {
  return useQuery({
    queryKey: consoleQueryKeys.organizationMembers(orgId ?? ""),
    enabled: Boolean(orgId),
    queryFn: async ({ signal }) => {
      try {
        const res = await createResourceManagerApi(
          signal
        ).membershipService.ListOrganizationMembers({
          parent: OrganizationName.format({ organization: orgId! }),
          pageSize: 200,
        })
        return res.organizationMembers ?? []
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
  })
}

export function useProjectMembersQuery(projectId?: string) {
  return useQuery({
    queryKey: consoleQueryKeys.projectMembers(projectId ?? ""),
    enabled: Boolean(projectId),
    queryFn: async ({ signal }) => {
      try {
        const res = await createResourceManagerApi(
          signal
        ).membershipService.ListProjectMembers({
          parent: ProjectName.format({ project: projectId! }),
          pageSize: 200,
        })
        return res.projectMembers ?? []
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
  })
}

export function useServiceAccountsQuery(projectId?: string) {
  return useQuery({
    queryKey: consoleQueryKeys.serviceAccounts(projectId ?? ""),
    enabled: Boolean(projectId),
    queryFn: async ({ signal }): Promise<ServiceAccount[]> => {
      try {
        const res = await createResourceManagerApi(
          signal
        ).serviceAccountService.ListServiceAccounts({
          parent: ProjectName.format({ project: projectId! }),
          pageSize: 200,
        })
        return res.serviceAccounts ?? []
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
  })
}

export function useOrgServiceAccountsQuery(
  orgId?: string,
  projects?: Project[]
) {
  const activeProjectIds = (projects ?? [])
    .filter((p) => p.state !== "PROJECT_STATE_DELETED" && p.projectId)
    .map((p) => p.projectId!)

  return useQuery({
    queryKey: [...consoleQueryKeys.orgServiceAccounts(orgId ?? ""), activeProjectIds] as const,
    enabled: Boolean(orgId) && activeProjectIds.length > 0,
    queryFn: async ({ signal }) => {
      const api = createResourceManagerApi(signal)
      const results = await Promise.all(
        activeProjectIds.map(async (pid) => {
          try {
            const res = await api.serviceAccountService.ListServiceAccounts({
              parent: ProjectName.format({ project: pid }),
              pageSize: 200,
            })
            return (res.serviceAccounts ?? []).map((sa) => ({
              ...sa,
              projectId: pid,
            }))
          } catch {
            return []
          }
        })
      )
      return results.flat()
    },
    staleTime: 15_000,
  })
}

export function useServiceAccountKeysQuery(serviceAccountName?: string) {
  return useQuery({
    queryKey: consoleQueryKeys.serviceAccountKeys(serviceAccountName ?? ""),
    enabled: Boolean(serviceAccountName),
    queryFn: async ({ signal }) => {
      try {
        const res = await createResourceManagerApi(
          signal
        ).serviceAccountService.ListServiceAccountKeys({
          parent: serviceAccountName!,
          pageSize: 100,
        })
        return res.keys ?? []
      } catch (err) {
        handleIfUnauthenticated(err)
        throw err
      }
    },
  })
}
