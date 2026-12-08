import { afterEach, expect, test } from 'bun:test'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import type { Teamspace } from '@orbit/api/generated/types.gen'
import { ApiProblem } from '@orbit/api/problem'
import { queryKeys } from '@/api/queryKeys'
import { PRIVATE_SPACE, teamspaceSpace } from '@/features/docs/pageTree'
import {
  isPrivateSpace,
  isPrivateTeamspace,
  teamspaceAccessError,
  teamspaceAccessKey,
  useAddTeamspaceMembers,
  useRemoveTeamspaceMember,
  useSetTeamspacePrivate,
  useTeamspaceAccess,
  type ZacaTeamspace,
} from './teamspaceAccess'

const originalFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = originalFetch
})

const teamspace = (id: string, name: string, position: number, isPrivate?: boolean): ZacaTeamspace => ({
  id, workspace_id: 'workspace-1', project_id: null, name, icon: null, position, version: 1, is_default: position === 0,
  created_at: '2026-09-25T10:00:00Z', updated_at: '2026-09-25T10:00:00Z',
  ...(isPrivate === undefined ? {} : { private: isPrivate }),
})

const problem = (status: number, code: string) =>
  Response.json(
    { type: 'about:blank', title: 'Problem', status, code, detail: code, instance: '/teamspaces', request_id: 'request-1' },
    { status, headers: { 'content-type': 'application/problem+json' } },
  )

type Call = { method: string; path: string; search: string; body: unknown }

function mockFetch(handler: (call: Call) => Response | Promise<Response>) {
  const calls: Call[] = []
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    const url = new URL(request.url)
    const text = await request.text()
    const call = { method: request.method, path: url.pathname, search: url.search, body: text ? JSON.parse(text) : undefined }
    calls.push(call)
    return handler(call)
  }) as unknown as typeof fetch
  return calls
}

function setupClient() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } })
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return { client, wrapper }
}

const listKey = queryKeys.teamspaces('workspace-1')
const accessKey = teamspaceAccessKey('workspace-1', 't2')
const base = '/api/v1/workspaces/workspace-1/teamspaces'
const member = (userId: string) => ({ teamspace_id: 't2', user_id: userId, created_at: '2026-09-25T10:00:00Z' })

test('a teamspace is private only when the server says so; the personal Private space never counts', () => {
  const teamspaces: Teamspace[] = [teamspace('t1', 'General', 0), teamspace('t2', 'Design', 1, true), teamspace('t3', 'Ops', 2, false)]
  expect(teamspaces.map(isPrivateTeamspace)).toEqual([false, true, false])
  expect(isPrivateSpace(teamspaceSpace('t2'), teamspaces)).toBeTrue()
  expect(isPrivateSpace(teamspaceSpace('t1'), teamspaces)).toBeFalse()
  expect(isPrivateSpace(teamspaceSpace('missing'), teamspaces)).toBeFalse()
  expect(isPrivateSpace(PRIVATE_SPACE, teamspaces)).toBeFalse()
  expect(isPrivateSpace(teamspaceSpace('t2'), undefined)).toBeFalse()
})

test('the access query reads the access endpoint; its key lives under the workspace prefix', async () => {
  const calls = mockFetch(() => Response.json({ private: true, members: [member('u1')] }))
  const { wrapper } = setupClient()
  const view = renderHook(() => useTeamspaceAccess('workspace-1', 't2'), { wrapper })
  await waitFor(() => expect(view.result.current.data?.members.map((item) => item.user_id)).toEqual(['u1']))
  expect(view.result.current.data?.private).toBeTrue()
  expect(calls[0]).toMatchObject({ method: 'GET', path: `${base}/t2/access` })
  expect(accessKey.slice(0, 2)).toEqual(['workspace', 'workspace-1'])
})

test('the access query does not run while disabled', async () => {
  const calls = mockFetch(() => Response.json({ private: false, members: [] }))
  const { wrapper } = setupClient()
  renderHook(() => useTeamspaceAccess('workspace-1', 't2', false), { wrapper })
  await act(async () => {})
  expect(calls).toHaveLength(0)
})

test('making it private PUTs { private: true } and marks the cached teamspace private at once', async () => {
  const calls = mockFetch((call) =>
    call.method === 'PUT' ? Response.json({ private: true, members: [] }) : new Promise<Response>(() => {}),
  )
  const { client, wrapper } = setupClient()
  client.setQueryData(listKey, [teamspace('t1', 'General', 0), teamspace('t2', 'Design', 1)])
  const view = renderHook(() => useSetTeamspacePrivate('workspace-1', 't2'), { wrapper })
  await act(async () => {
    await view.result.current.mutateAsync(true)
  })
  expect(calls.find((call) => call.method === 'PUT')).toMatchObject({ path: `${base}/t2/access`, body: { private: true } })
  expect(client.getQueryData<ZacaTeamspace[]>(listKey)?.map((item) => item.private ?? null)).toEqual([null, true])
  expect(client.getQueryData<unknown>(accessKey)).toEqual({ private: true, members: [] })
})

test('the default teamspace cannot be made private: the refusal reads as a sentence and the cache keeps the flag', async () => {
  mockFetch((call) => (call.method === 'PUT' ? problem(422, 'teamspace_default_private') : new Promise<Response>(() => {})))
  const { client, wrapper } = setupClient()
  client.setQueryData(listKey, [teamspace('t1', 'General', 0)])
  const view = renderHook(() => useSetTeamspacePrivate('workspace-1', 't1'), { wrapper })
  let error: unknown
  await act(async () => {
    error = await view.result.current.mutateAsync(true).catch((caught: unknown) => caught)
  })
  expect(error).toBeInstanceOf(ApiProblem)
  expect(teamspaceAccessError(error)).toBe('The default teamspace stays open to the workspace.')
  expect(isPrivateTeamspace(client.getQueryData<Teamspace[]>(listKey)![0])).toBeFalse()
})

test('adding people posts one member per user id', async () => {
  const calls = mockFetch((call) =>
    call.method === 'POST' ? Response.json(member(String(call.body && (call.body as { user_id: string }).user_id)), { status: 201 }) : Response.json({ private: true, members: [] }),
  )
  const { wrapper } = setupClient()
  const view = renderHook(() => useAddTeamspaceMembers('workspace-1', 't2'), { wrapper })
  await act(async () => {
    await view.result.current.mutateAsync(['u1', 'u2'])
  })
  const posts = calls.filter((call) => call.method === 'POST')
  expect(posts.map((call) => call.path)).toEqual([`${base}/t2/members`, `${base}/t2/members`])
  expect(posts.map((call) => call.body)).toEqual([{ user_id: 'u1' }, { user_id: 'u2' }])
})

test('removing a member deletes their row', async () => {
  const calls = mockFetch((call) => (call.method === 'DELETE' ? new Response(null, { status: 204 }) : Response.json({ private: true, members: [] })))
  const { wrapper } = setupClient()
  const view = renderHook(() => useRemoveTeamspaceMember('workspace-1', 't2'), { wrapper })
  await act(async () => {
    await view.result.current.mutateAsync('u1')
  })
  expect(calls.find((call) => call.method === 'DELETE')).toMatchObject({ path: `${base}/t2/members/u1` })
})

test('error sentences', () => {
  const problemOf = (status: number, code: string) =>
    new ApiProblem({ type: 'about:blank', title: 'x', status, code, detail: 'x', instance: '/', request_id: 'r' })
  expect(teamspaceAccessError(problemOf(403, 'workspace_action_forbidden'))).toContain('who see this teamspace')
  expect(teamspaceAccessError(problemOf(404, 'teamspace_not_found'))).toBe('This teamspace no longer exists.')
  expect(teamspaceAccessError(new Error('offline'))).toBe('Couldn’t change who can see this teamspace. Try again.')
})
