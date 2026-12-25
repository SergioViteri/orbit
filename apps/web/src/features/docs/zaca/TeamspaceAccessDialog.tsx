import { useState } from 'react'
import { useNavigate } from 'react-router'
import { UserAdd } from 'reicon-react'
import type { Teamspace } from '@orbit/api/generated/types.gen'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import { UserAvatar } from '@/components/common/UserAvatar'
import { confirmAction } from '@/components/common/confirmAction'
import { useCurrentUser } from '@/features/auth/api'
import { MemberPicker } from '@/features/chat/components/dialogs/MemberPicker'
import { pickablePeople } from '@/features/chat/components/dialogs/channelLib'
import { useTeamMembers } from '@/features/workspaces/api'
import { useWorkspace } from '@/features/workspaces/workspaceContext'
import {
  isPrivateTeamspace,
  teamspaceAccessError,
  useAddTeamspaceMembers,
  useRemoveTeamspaceMember,
  useSetTeamspacePrivate,
  useTeamspaceAccess,
} from './teamspaceAccess'
import { TeamspaceVisibilityChoice } from './TeamspaceVisibilityChoice'

/**
 * Who sees a teamspace: Workspace or Private, saved on choice, and the people listed on a private one (owners and
 * admins see it without being listed). Leaving a teamspace you cannot see otherwise takes you back to Docs.
 */
export function TeamspaceAccessDialog({
  workspaceId,
  teamspace,
  open,
  onOpenChange,
}: {
  workspaceId: string
  teamspace: Teamspace
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { workspace } = useWorkspace()
  const navigate = useNavigate()
  const currentUserId = useCurrentUser().data?.id ?? null
  const access = useTeamspaceAccess(workspaceId, teamspace.id, open)
  const team = useTeamMembers(workspaceId).data ?? []
  const setPrivate = useSetTeamspacePrivate(workspaceId, teamspace.id)
  const addMembers = useAddTeamspaceMembers(workspaceId, teamspace.id)
  const removeMember = useRemoveTeamspaceMember(workspaceId, teamspace.id)
  const [adding, setAdding] = useState(false)
  const [selectedIds, setSelectedIds] = useState<string[]>([])
  const seesEveryTeamspace = workspace.role === 'owner' || workspace.role === 'admin'
  const savedPrivate = access.data?.private ?? isPrivateTeamspace(teamspace)
  const isPrivate = setPrivate.isPending ? (setPrivate.variables ?? savedPrivate) : savedPrivate
  const memberIds = access.data?.members.map((member) => member.user_id) ?? []
  const listed = memberIds.flatMap((id) => team.find((person) => person.id === id) ?? []).sort((a, b) => a.name.localeCompare(b.name))

  const choose = (next: boolean) => {
    if (next === savedPrivate || setPrivate.isPending) return
    setPrivate.mutate(next)
  }

  const remove = async (userId: string) => {
    const leaving = userId === currentUserId && !seesEveryTeamspace
    if (
      leaving &&
      !(await confirmAction({
        title: 'Leave this teamspace?',
        description: `You will no longer see "${teamspace.name}" or its pages until someone adds you again.`,
        confirmLabel: 'Leave teamspace',
        danger: true,
      }))
    )
      return
    removeMember.mutate(userId, {
      onSuccess: () => {
        if (leaving) {
          onOpenChange(false)
          navigate('/docs')
        }
      },
    })
  }

  const add = () => {
    if (selectedIds.length === 0 || addMembers.isPending) return
    addMembers.mutate(selectedIds, {
      onSuccess: () => {
        setAdding(false)
        setSelectedIds([])
      },
    })
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>{teamspace.name} access</DialogTitle>
          <DialogDescription>Who can see this teamspace and its pages.</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-4">
          <TeamspaceVisibilityChoice isPrivate={isPrivate} disabled={setPrivate.isPending} privateDisabled={teamspace.is_default} onChange={choose} />
          {teamspace.is_default ? <p className="text-xs text-muted-foreground">The default teamspace stays open to the workspace.</p> : null}
          {setPrivate.isError ? <p role="alert" className="text-xs text-destructive">{teamspaceAccessError(setPrivate.error)}</p> : null}
          {isPrivate && savedPrivate ? (
            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-3">
                <span className="text-xs text-muted-foreground">Workspace owners and admins always see it, also when they are not listed.</span>
                <Popover open={adding} onOpenChange={(next) => { setAdding(next); if (!next) setSelectedIds([]) }}>
                  <PopoverTrigger render={<Button variant="outline" size="sm" className="shrink-0"><UserAdd className="size-3.5" />Add people</Button>} />
                  <PopoverContent align="end" className="w-80">
                    <MemberPicker autoFocus label={`Add people to ${teamspace.name}`} people={pickablePeople(team, null, memberIds)} selectedIds={selectedIds} onChange={setSelectedIds} />
                    <Button disabled={selectedIds.length === 0 || addMembers.isPending} onClick={add}>
                      {selectedIds.length > 1 ? `Add ${selectedIds.length} people` : 'Add people'}
                    </Button>
                  </PopoverContent>
                </Popover>
              </div>
              {access.isPending ? (
                <p role="status" className="text-sm text-muted-foreground">Loading members…</p>
              ) : access.isError ? (
                <p role="alert" className="text-sm text-destructive">The members could not be loaded. <Button variant="ghost" size="xs" onClick={() => void access.refetch()}>Retry</Button></p>
              ) : listed.length === 0 ? (
                <p className="text-sm text-muted-foreground">Nobody is listed yet. Add the people who should see this teamspace.</p>
              ) : (
                <ul aria-label="Teamspace members" className="flex flex-col divide-y divide-border">
                  {listed.map((person) => (
                    <li key={person.id} className="flex items-center gap-3 py-2">
                      <UserAvatar user={person} size={28} />
                      <span className="flex min-w-0 flex-1 flex-col">
                        <span className="truncate text-sm font-medium text-foreground">{person.id === currentUserId ? `${person.name} (you)` : person.name}</span>
                        <span className="truncate text-xs text-muted-foreground">@{person.handle}</span>
                      </span>
                      <Button variant="ghost" size="sm" className="text-muted-foreground" aria-label={person.id === currentUserId && !seesEveryTeamspace ? 'Leave teamspace' : `Remove ${person.name}`} disabled={removeMember.isPending} onClick={() => void remove(person.id)}>
                        {person.id === currentUserId && !seesEveryTeamspace ? 'Leave' : 'Remove'}
                      </Button>
                    </li>
                  ))}
                </ul>
              )}
              {addMembers.isError ? <p role="alert" className="text-xs text-destructive">Couldn’t add these people. Guests and suspended members cannot join a teamspace.</p> : null}
              {removeMember.isError ? <p role="alert" className="text-xs text-destructive">Couldn’t remove this person. Try again.</p> : null}
            </div>
          ) : null}
        </div>
      </DialogContent>
    </Dialog>
  )
}
