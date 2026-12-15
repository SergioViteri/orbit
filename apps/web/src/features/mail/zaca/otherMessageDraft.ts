// Zacatrus: a Reply or Forward from the menu of one message names it, and the thread keeps one draft for each
// member. When that draft answers another message the server does not reuse it: 409 `draft_other_message`.
import { ApiProblem } from '@orbit/api/problem'

/** The thread's draft answers another message than the one asked for. */
export const isOtherMessageDraft = (error: unknown) => error instanceof ApiProblem && error.status === 409 && error.code === 'draft_other_message'

export const OTHER_MESSAGE_DRAFT = 'You already have a draft in this thread for another message. Send or delete it first.'
