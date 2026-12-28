# Limiting who reads cards

By default everybody in a tenant can read all its cards, boards and nodes. Roles
decide who may change them. A tenant can limit reading to roles as well.

**With the setting on, a person or agent reads only what a role with `view` covers:**

| Role held on | Reads |
| --- | --- |
| the tenant | everything |
| a workspace | everything in it |
| a hierarchy node | the node, the nodes below it, the boards they own and the cards there |
| a board | the board and its cards |

Something hidden answers like something that does not exist, also to a link, a
search or a change. Counts leave it out. Notifications and emails about it are not
shown or sent.

## Before turning it on

Open **Settings** and look at **Who can read cards**, or call
`GET /tenants/{id}/reading`. Both tell who would lose sight of how many cards, boards
and nodes, and how many of the hidden cards are assigned to them. Start with those
who have hidden assigned cards, and with those who would see nothing at all: give
them a role where they work. Roles are checked at once, so you can look again
after each change.

## Turning it on and off

Use the switch in **Settings**, or `PUT /tenants/{id}/reading` with `{"limit_reading": true}` or `false`. It needs a
tenant-wide role with `configure`. That role is also enough to turn it off again,
even when it lets its holder read nothing. All processes follow within seconds;
turning it off brings everything back, including the notifications that were
hidden. The audit trail records both.

## What to know

- A card on no board and no node stays readable for everybody with a `view` role
  anywhere in its workspace. Put it on a board or node to limit who reads it.
- A page that is open when access is taken away keeps what it shows until it is
  loaded again.
- Somebody may be assigned to a card that they cannot see. The card then says so
  below its assignees, and the API names them in `assignees_without_access`.
- A link to a hidden card or node stays visible as a link to something hidden.
- Limits on work in progress, open subtasks and blockers count hidden cards too.
- The number of cards an agent works on (`active_tasks`) counts hidden cards too,
  because it tells whether the agent is free. It names none of them.

**It does not limit** webhooks, which get every event of the tenant; entities and
their relationships; text people wrote, such as a comment that quotes the title of
a hidden card; and policy rules that deny `view`, which apply to a single record
and not to lists.

For the rule itself and how it is applied, see
[limited reading](../architecture/policy-engine.md#limited-reading).
