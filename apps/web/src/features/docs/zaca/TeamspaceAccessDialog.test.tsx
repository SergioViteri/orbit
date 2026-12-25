import { afterEach, expect, test } from 'bun:test'
import { QueryClient } from '@tanstack/react-query'
import { waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Teamspace } from '@orbit/api/generated/types.gen'
import { queryKeys } from '@/api/queryKeys'
import type { User } from '@/features/workspaces/models'
import { renderWithWorkspace } from '@/test/renderWithWorkspace'
import { TeamspaceAccessDialog } from './TeamspaceAccessDialog'
import type { ZacaTeamspace } from './teamspaceAccess'

const originalFetch = globalThis.fetch
afterEach(() => {
  globalThis.fetch = originalFetch
})

const teamspace = (id: string, name: string, position: number, isPrivate = false): ZacaTeamspace => ({
  id, workspace_id: 'workspace-1', project_id: null, name, icon: null, position, version: 1, is_default: position === 0,
  created_at: '2026-09-25T10:00:00Z', updated_at: '2026-09-25T10:00:00Z', private: isPrivate,
})

const user = (id: string, name: string, role: User['role'] = 'Member'): User => ({
  id, membershipId: `m-${id}`, name, handle: name.toLowerCase(), email: `${name.toLowerCase()}@example.com`, role, color: '#888',
  avatarUrl: null, title: '', roleIds: [], version: 1, can: { changeRole: false, remove: false, transferOwnership: false }, suspended: false, customRole: null,
})

type Call = { method: string; path: string; body: unknown }

/** Answers the access routes; anything else (background refetches of the seeded cache) stays pending. */
function mockFetch(access: { private: boolean; members: Array<{ user_id: string }> }) {
  const calls: Call[] = []
  globalThis.fetch = (async (input: RequestInfo | URL) => {
    const request = input as Request
    const url = new URL(request.url)
    const text = await request.text()
    calls.push({ method: request.method, path: url.pathname, body: text ? JSON.parse(text) : undefined })
    if (request.method === 'GET' && url.pathname.endsWith('/access')) {
      return Response.json({ private: access.private, members: access.members.map((m) => ({ teamspace_id: 't2', created_at: '2026-09-25T10:00:00Z', ...m })) })
    }
    if (request.method === 'DELETE') return new Response(null, { status: 204 })
    return new Promise<Response>(() => {})
  }) as unknown as typeof fetch
  return calls
}

function seededClient(currentUser: User, team: User[]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } } })
  client.setQueryData(queryKeys.currentUser, currentUser)
  client.setQueryData(queryKeys.members('workspace-1'), team)
  return client
}

test('the default teamspace cannot be made private: the choice is disabled and the note says why', async () => {
  mockFetch({ private: false, members: [] })
  const ana = user('u1', 'Ana', 'Owner')
  const view = renderWithWorkspace(
    <TeamspaceAccessDialog workspaceId="workspace-1" teamspace={teamspace('t1', 'General', 0) as Teamspace} open onOpenChange={() => {}} />,
    { role: 'owner', client: seededClient(ana, [ana]) },
  )
  expect(await view.findByRole('heading', { name: 'General access' })).toBeTruthy()
  const privateChoice = view.getByRole('button', { name: /^Private/ })
  expect(privateChoice.hasAttribute('disabled') || privateChoice.getAttribute('aria-disabled') === 'true').toBeTrue()
  expect(view.getByRole('button', { name: /^Workspace/ }).getAttribute('aria-pressed')).toBe('true')
  expect(view.getByText('The default teamspace stays open to the workspace.')).toBeTruthy()
  // open to the workspace: no member list, no Add people
  expect(view.queryByRole('list', { name: 'Teamspace members' })).toBeNull()
  expect(view.queryByRole('button', { name: 'Add people' })).toBeNull()
})

test('a private teamspace lists its members; a member may leave, others are removed with one DELETE', async () => {
  const calls = mockFetch({ private: true, members: [{ user_id: 'u1' }, { user_id: 'u2' }] })
  const ana = user('u1', 'Ana')
  const bea = user('u2', 'Bea')
  const view = renderWithWorkspace(
    <TeamspaceAccessDialog workspaceId="workspace-1" teamspace={teamspace('t2', 'Design', 1, true) as Teamspace} open onOpenChange={() => {}} />,
    { role: 'member', client: seededClient(ana, [ana, bea, user('u3', 'Cai')]) },
  )
  const list = await view.findByRole('list', { name: 'Teamspace members' })
  const items = within(list).getAllByRole('listitem')
  expect(items).toHaveLength(2)
  expect(within(items[0]).getByText('Ana (you)')).toBeTruthy()
  expect(within(items[0]).getByText('@ana')).toBeTruthy()
  expect(within(items[1]).getByText('Bea')).toBeTruthy()
  expect(view.getByRole('button', { name: /^Private/ }).getAttribute('aria-pressed')).toBe('true')
  expect(view.getByRole('button', { name: 'Add people' })).toBeTruthy()
  expect(within(list).getByRole('button', { name: 'Leave teamspace' })).toBeTruthy()

  await userEvent.click(within(list).getByRole('button', { name: 'Remove Bea' }))
  await waitFor(() => expect(calls.some((call) => call.method === 'DELETE')).toBeTrue())
  expect(calls.find((call) => call.method === 'DELETE')).toMatchObject({ path: '/api/v1/workspaces/workspace-1/teamspaces/t2/members/u2' })
})

test('an owner is never offered Leave: owners see every teamspace', async () => {
  mockFetch({ private: true, members: [{ user_id: 'u1' }] })
  const ana = user('u1', 'Ana', 'Owner')
  const view = renderWithWorkspace(
    <TeamspaceAccessDialog workspaceId="workspace-1" teamspace={teamspace('t2', 'Design', 1, true) as Teamspace} open onOpenChange={() => {}} />,
    { role: 'owner', client: seededClient(ana, [ana]) },
  )
  const list = await view.findByRole('list', { name: 'Teamspace members' })
  expect(within(list).getByRole('button', { name: 'Remove Ana' })).toBeTruthy()
  expect(within(list).queryByRole('button', { name: 'Leave teamspace' })).toBeNull()
})
