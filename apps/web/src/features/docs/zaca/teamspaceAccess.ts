// Private teamspaces (Zacatrus server patch). The routes below are not in the generated SDK yet, so this module
// declares them the way `sdk.gen.ts` does and the hooks call them with the app's `apiClient`.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { apiClient } from '@/api/client'
import { client } from '@orbit/api/generated/client.gen'
import type { Options } from '@orbit/api/generated/sdk.gen'
import type { TaskProblem, Teamspace } from '@orbit/api/generated/types.gen'
import { ApiProblem } from '@orbit/api/problem'
import { queryKeys } from '@/api/queryKeys'
import { spaceTeamspaceId, type SpaceKey } from '@/features/docs/pageTree'

/** A teamspace as the server sends it: `private` is not in the generated contract, so it is read through this type. */
export type ZacaTeamspace = Teamspace & { private?: boolean }

/** True when only the listed members (plus workspace owners and admins) see the teamspace and its pages. */
export function isPrivateTeamspace(teamspace: Teamspace): boolean {
  return (teamspace as ZacaTeamspace).private === true
}

/** Whether `space` is a private teamspace. The personal Private space is not one (it has its own lock). */
export function isPrivateSpace(space: SpaceKey, teamspaces: readonly Teamspace[] | undefined): boolean {
  const teamspaceId = spaceTeamspaceId(space)
  if (teamspaceId === null) return false
  const teamspace = teamspaces?.find((item) => item.id === teamspaceId)
  return teamspace ? isPrivateTeamspace(teamspace) : false
}

export type TeamspaceMember = {
  teamspace_id: string
  user_id: string
  created_at: string
}

export type TeamspaceAccess = {
  private: boolean
  members: Array<TeamspaceMember>
}

export type TeamspaceAccessBody = {
  private: boolean
}

export type TeamspaceMemberBody = {
  user_id: string
}

type TeamspacePath = {
  workspace_id: string
  teamspace_id: string
}

type TeamspaceErrors = {
  400: TaskProblem
  401: TaskProblem
  403: TaskProblem
  404: TaskProblem
}

export type GetTeamspaceAccessData = {
  body?: never
  path: TeamspacePath
  query?: never
  url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/access'
}

export type GetTeamspaceAccessResponses = {
  200: TeamspaceAccess
}

export type PutTeamspaceAccessData = {
  body: TeamspaceAccessBody
  path: TeamspacePath
  query?: never
  url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/access'
}

export type PutTeamspaceAccessResponses = {
  200: TeamspaceAccess
}

/** `teamspace_default_private` (422): the default teamspace cannot be made private. */
export type PutTeamspaceAccessErrors = TeamspaceErrors & {
  409: TaskProblem
  422: TaskProblem
}

export type AddTeamspaceMemberData = {
  body: TeamspaceMemberBody
  path: TeamspacePath
  query?: never
  url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/members'
}

export type AddTeamspaceMemberResponses = {
  201: TeamspaceMember
}

export type RemoveTeamspaceMemberData = {
  body?: never
  path: TeamspacePath & { user_id: string }
  query?: never
  url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/members/{user_id}'
}

export type RemoveTeamspaceMemberResponses = {
  204: void
}

/**
 * Whether the teamspace is private and who is listed on it. Any member who sees the teamspace may read it.
 */
export const getTeamspaceAccess = <ThrowOnError extends boolean = false>(options: Options<GetTeamspaceAccessData, ThrowOnError>) => (options.client ?? client).get<GetTeamspaceAccessResponses, TeamspaceErrors, ThrowOnError>({
    security: [{
            in: 'cookie',
            name: '__Host-orbit_session',
            type: 'apiKey'
        }],
    url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/access',
    ...options
});

/**
 * Makes the teamspace private or open to the workspace. The default teamspace stays open (`teamspace_default_private`).
 */
export const putTeamspaceAccess = <ThrowOnError extends boolean = false>(options: Options<PutTeamspaceAccessData, ThrowOnError>) => (options.client ?? client).put<PutTeamspaceAccessResponses, PutTeamspaceAccessErrors, ThrowOnError>({
    security: [{
            in: 'cookie',
            name: '__Host-orbit_session',
            type: 'apiKey'
        }],
    url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/access',
    ...options,
    headers: {
        'Content-Type': 'application/json',
        ...options.headers
    }
});

/**
 * Adds a member. Anyone who sees the teamspace may.
 */
export const addTeamspaceMember = <ThrowOnError extends boolean = false>(options: Options<AddTeamspaceMemberData, ThrowOnError>) => (options.client ?? client).post<AddTeamspaceMemberResponses, TeamspaceErrors, ThrowOnError>({
    security: [{
            in: 'cookie',
            name: '__Host-orbit_session',
            type: 'apiKey'
        }],
    url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/members',
    ...options,
    headers: {
        'Content-Type': 'application/json',
        ...options.headers
    }
});

/**
 * Removes a member, who then no longer sees the teamspace while it is private.
 */
export const removeTeamspaceMember = <ThrowOnError extends boolean = false>(options: Options<RemoveTeamspaceMemberData, ThrowOnError>) => (options.client ?? client).delete<RemoveTeamspaceMemberResponses, TeamspaceErrors, ThrowOnError>({
    security: [{
            in: 'cookie',
            name: '__Host-orbit_session',
            type: 'apiKey'
        }],
    url: '/api/v1/workspaces/{workspace_id}/teamspaces/{teamspace_id}/members/{user_id}',
    ...options
});

/** Under the workspace prefix, so the realtime refresh reaches it like the teamspace list. */
export const teamspaceAccessKey = (workspaceId: string, teamspaceId: string) =>
  ['workspace', workspaceId, 'zaca-teamspace-access', teamspaceId] as const

/** A user-facing sentence for a failed change of who sees a teamspace. */
export function teamspaceAccessError(error: unknown): string {
  if (error instanceof ApiProblem) {
    if (error.code === 'teamspace_default_private') return 'The default teamspace stays open to the workspace.'
    if (error.status === 403) return 'Only people who see this teamspace can change who sees it.'
    if (error.status === 404) return 'This teamspace no longer exists.'
    if (error.status === 409) return 'This teamspace changed. Try again.'
  }
  return 'Couldn’t change who can see this teamspace. Try again.'
}

export function useTeamspaceAccess(workspaceId: string, teamspaceId: string, enabled = true) {
  return useQuery({
    queryKey: teamspaceAccessKey(workspaceId, teamspaceId),
    enabled,
    queryFn: async () => {
      const { data } = await getTeamspaceAccess({ client: apiClient, path: { workspace_id: workspaceId, teamspace_id: teamspaceId }, throwOnError: true })
      if (!data) throw new Error('Teamspace access response was empty.')
      return data
    },
  })
}

/** `PUT …/access`; the teamspace list gets the new flag at once (the sidebar lock) and is refetched. */
export function useSetTeamspacePrivate(workspaceId: string, teamspaceId: string) {
  const queryClient = useQueryClient()
  const accessKey = teamspaceAccessKey(workspaceId, teamspaceId)
  const listKey = queryKeys.teamspaces(workspaceId)
  return useMutation<TeamspaceAccess, Error, boolean>({
    mutationFn: async (isPrivate) => {
      const { data } = await putTeamspaceAccess({
        client: apiClient,
        path: { workspace_id: workspaceId, teamspace_id: teamspaceId },
        body: { private: isPrivate },
        throwOnError: true,
      })
      if (!data) throw new Error('Teamspace access response was empty.')
      return data
    },
    onSuccess: (access) => {
      queryClient.setQueryData(accessKey, access)
      queryClient.setQueryData(listKey, (current: ZacaTeamspace[] | undefined) =>
        current?.map((item) => (item.id === teamspaceId ? { ...item, private: access.private } : item)),
      )
      void queryClient.invalidateQueries({ queryKey: accessKey })
      void queryClient.invalidateQueries({ queryKey: listKey })
    },
  })
}

/** One `POST …/members` per user id. */
export function useAddTeamspaceMembers(workspaceId: string, teamspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation<void, Error, string[]>({
    mutationFn: async (userIds) => {
      await Promise.all(
        userIds.map((userId) =>
          addTeamspaceMember({
            client: apiClient,
            path: { workspace_id: workspaceId, teamspace_id: teamspaceId },
            body: { user_id: userId },
            throwOnError: true,
          }),
        ),
      )
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: teamspaceAccessKey(workspaceId, teamspaceId) })
      void queryClient.invalidateQueries({ queryKey: queryKeys.teamspaces(workspaceId) })
    },
  })
}

/** Removing yourself can hide the teamspace and its pages from you, so the teamspace list and the page tree are refetched too. */
export function useRemoveTeamspaceMember(workspaceId: string, teamspaceId: string) {
  const queryClient = useQueryClient()
  return useMutation<void, Error, string>({
    mutationFn: async (userId) => {
      await removeTeamspaceMember({
        client: apiClient,
        path: { workspace_id: workspaceId, teamspace_id: teamspaceId, user_id: userId },
        throwOnError: true,
      })
    },
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: teamspaceAccessKey(workspaceId, teamspaceId) })
      void queryClient.invalidateQueries({ queryKey: queryKeys.teamspaces(workspaceId) })
      void queryClient.invalidateQueries({ queryKey: queryKeys.pages.all(workspaceId) })
    },
  })
}
