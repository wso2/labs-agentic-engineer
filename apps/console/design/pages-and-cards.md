# Pages, Cards and their routes

The console's screens are **Pages** with **Cards** over them (`CONTEXT.md`,
"Console"). Each is a route; the route tree is what draws one over the other.

```
routes/_dashboard/
  route.tsx                  the Dashboard, the org's base Page (pathless)
    index.tsx                  /                       no card
    settings.tsx               /settings?section=ai    Settings card
routes/skills/
  route.tsx                  the Skills Page          /skills
    $name.tsx                  /skills/go              Skill card
    new.tsx                    /skills/new             Skill card, new
routes/resources/
  route.tsx                  the Resources Page       /resources
    $name.tsx                  /resources/maps?project=p  Resource card
    new.tsx                    /resources/new          Resource card, new
routes/projects/$projectName/
  route.tsx                  the project: build picker host, build notes, ?chat=open
  _overview/route.tsx        the overview Page (pathless)
    index.tsx                  /projects/$p            no card
    spec.tsx                   /projects/$p/spec       Spec card
    design.tsx                 /projects/$p/design     Design card (?art=, ?review=)
    prototype.tsx              /projects/$p/prototype  redirects to the Design card's prototype
    questions.tsx              /projects/$p/questions  Questions card
  builds/route.tsx           build history           /projects/$p/builds
    $version.tsx               /projects/$p/builds/v2  Build card
  validations/route.tsx      the Validation ledger   /projects/$p/validations
    $version.tsx               /projects/$p/validations/v2  Validation card
  deploy/route.tsx           the Deploy Page         /projects/$p/deploy
    $env/configure.tsx         /projects/$p/deploy/staging/configure  Configure card
    $env/sign-in.tsx           /projects/$p/deploy/development/sign-in  Sign-in setup card (?section=addresses)
  issues/route.tsx           the Issues Page         /projects/$p/issues
    $number.tsx                /projects/$p/issues/14  Issue card
    questions.tsx              /projects/$p/issues/questions  Questions card (the Issues chat's; an issue's with ?issue=14)
```

- **A Page is a layout route.** It renders `PageWithCards` around its content:
  the page as the base layer (`BasePage`) and an `<Outlet />` for its Cards.
  The page stays mounted under an open card, covered by its scrim and inert.
- **A Card is a child route of its Page**. Closing it (X, Escape, the scrim)
  navigates to the Page it is over. A card that ends a build's wait (Configure,
  Sign-in setup) and was opened from that build's notice closes back to its
  Build card instead (`?from=<version>`, ADR-0006).
- **The org's Pages** are the Dashboard (pathless, below), Projects, Skills
  and Resources; Skills and Resources are layout routes like a project's
  Pages, each its own address with no leaf.
- **The overview and the Dashboard are pathless** (`_overview`,
  `_dashboard`), so their cards keep short addresses (`/projects/$p/spec`,
  `/settings`); each Page's own address needs its `index.tsx` leaf. The
  Dashboard's leaf is also where an org with no projects is sent on to New
  project, so that only happens at `/`, never under Settings.
- **Every card is drawn by `CardFrame`** (`features/shell/components/`): the
  scrim, the frame, the header and close (X, Escape, the scrim), told where
  closing goes. A project's cards go through `CardOverlay`, which reads that
  from the tables below; an org card (Settings, a Skill, a Resource) closes
  to its Page itself.
- **`features/shell/scope.ts` holds the tables**: which route IDs are Pages
  (`PAGE_ROUTES`, and `ORG_PAGE_ROUTES` for the org's), which are Cards
  (`CARD_ROUTES` and `ORG_CARD_ROUTES`, both read by `cardOfRoute`), and the
  Page each Card is over (`pageOfCard`; `ORG_CARD_PAGE`). The rail's active
  item, the chat's thread (`chatFor`), the Turn scope and `CardOverlay`'s
  close all read them, so a new Card is a route file plus its rows there; a new project
  Page also needs its path in `CardOverlay`'s `PAGE_PATH`.
- **A card with a draft guards it**: `LeaveGuard` (`features/shell/`) asks
  before any navigation off the card while the draft is dirty (close,
  Escape, the scrim, the rail, back) and before a reload. Leaving on purpose,
  after a Save or a Delete, navigates with `ignoreBlocker`.
- **A Panel is not a route**: a Dialog owned by its Page or Card (the build
  picker, Try it, Delete project, Settings' Rotate token and Disconnect,
  Skills' Import, a Skill's Delete, a Resource's Delete and Promote to
  organization). It
  has no address and leaves the chat as it was. Try it has two owners: the
  Deploy Page opens it for an environment, every component serving there; the
  overview's components open it for one component, on the first environment
  it serves in (where its newest version runs, `componentTry`), with a switch
  to the others. Delete project is opened from the overview's menu.

A Build card is a version's, over build history (the ledger of versions);
closing it goes back there. The overview's track opens the newest version's
Build card from its Build leg, and the build picker opens the version it
started. A Validation card is a version's too, over the Validation ledger:
its attempts, the chosen one by feature, Fix and Revalidate. The Build card
links to it, and a failing build's next step is "See what failed", there.
Neither sets a Turn scope: no agent works on one build or one validation yet,
so the chat stays on the whole product.

The Configure and Sign-in setup cards set no Turn scope: no agent can change an environment yet,
so `turnScopeFor` and `chatTopic` read them as the whole product. The Settings
card sets none either: it is the org's, and the org's chat is inert. It is
opened from the rail (the Settings icon above the user menu), not from the
Dashboard, and keeps its section in the address (`?section=github|ai|usage`).

The Issues Page lists the project's GitHub issues (incidents the SRE agent
filed, the platform's own, people's), those that need attention first. It
has a chat of its own, a branch of the project's main chat. The chat panel
holds one thread, the page's (ADR-0003): with no card open (`chatFor`
reads the Page and Card as the Issues area's chat) that is the Issues agent's
chat, in place of the main chat. Its breadcrumb reads **<org> › <Project> ›
Issues**; the project crumb goes back to the overview and the main chat.
Create Issue, a hand-off's Open Issues, Reopen and the threads menu all go to
the page. When the user leaves the Issues page the main chat gets its From
Issues note. The Issues chat's thread and running turn are its alone, about
"the project's issues", with no spec room and no Turn scope (the composer's
scope is not sent; `areaTurnBody` sends the words alone, and the thread names its chat). The Issues agent files
issues, so its turn ending re-reads the issue list. When it files #N, a
**Continue on #N · Open** line follows its reply (read from the `create_issue`
result, in the stream and in the history); Open goes to that issue's card.

An Issue card is over the Page (the Issues chat's thread and any running turn
are kept in its store while the card is open; an unsent draft is not). An open
issue has an agent of its own on a thread of its own (the Issues area focused
on the issue, `issueChat(n)`, use case `issue-<n>`; one chat store per issue,
`chatStoreFor(issueChat(n))`), which the panel holds on its card, breadcrumb
**<org> › <Project> › Issues › #N** (Issues goes back to the Issues chat). Its turn
ending re-reads the issue list and that issue's detail, so a comment, an edit
or a close shows at once. A closed issue has none: closing an issue removes its
thread, the card says **This issue is closed.** and the panel holds the main chat.
An open issue the coding agent has not taken on can be handed to it from the
card. Taken on is what aep-api's adoption leaves: the issue armed (`aep`),
not halted (`aep:halted`; a halted issue can be handed over again, which
clears the halt), and in a version's milestone (`milestoneNumber` on the
issue list), so it holds across a reload. **Hand to the coding agent** opens a
picker of the design's components (`design/dependencies`, one entry per
component; no design, no components), **Hand it over** calls
`promote-from-issue` with the one picked, and the card says **Handed to the
coding agent.** until the issue list reads it taken on; from then the card
says which version works it — the version ledger's entry for the issue's
milestone, linked to its Build card, where the coding agent's log is (the
issue's own task log is empty: a coding run's log is the build's). A 409 (no
deployed version, the issue closed, a kind the coding agent does not take on)
shows the server's words in the picker. The card offers no button for the
kinds it can tell the platform works another way (validation, provision,
development, a configuration-only incident).
Whether it is open is the issue list's word, or the server's 409
`issue_closed` on resolving or sending to its thread (`closedIssues.ts`, which
stands until the list shows it closed too); when the issue in view turns from
open to closed, its chat goes, the main chat takes the panel and gets **Issue #N was closed;
its chat was removed.**, a local line never sent to the agent, posted only while
the chat panel is mounted. Closed, the issue's chat is forgotten in this tab
(`forgetIssueChat`), so a reopen starts on a fresh, empty thread, and the card's
header says closed too while the list lags. The threads menu lists each issue
chat that holds something (opened in this tab).

The Issues chat's questions (ADR-0002) are answered on a Questions card of
their own over this Page (`issues/questions`, `chatFor` reads it as the
Issues area's chat), so a question asked here never points to the overview or
answers the main chat; a send closes back to the Issues Page. An issue's chat's
questions (its agent confirms every change on one: the change is the confirm
option's description) are answered on the same card naming the issue
(`issues/questions?issue=N`, the issue's chat), which opens by itself only on
that issue's card and closes back to it, on a send or its X (`CardOverlay`'s
`back`). The Dashboard's Alerts
link straight to Issue cards: they are every project's issues that need
attention (`features/issues/useAlerts.ts` asks each project, as no read
answers for the org), and the rail's logo counts those that need a person.

The Skills Page lists the org's skills (`features/skills/`): search, a kind
filter, the Disabled and Update to review tags; Import (a Panel for an
AgentSkills tarball) and Take updates (N), which refreshes every skill the
platform moved and the org never edited (the `update` state of
`/skills/updates`). A Skill card edits one skill as one draft: the name
(typed once, for a new skill; fixed after), the one-line description and the
markdown body in a Tiptap editor with the Spec editor's look (`proseSx`) and
no room. Save writes the whole SKILL.md: the frontmatter is never put through
the editor, only its `description` line is rewritten, and a body nobody
edited goes back byte for byte (`model/skillDraft.ts`). New skill is the same
card empty at `/skills/new`; its first Save creates the skill (so a skill
cannot be named `new`). A skill in conflict (both the org and the platform
changed it) is tagged and says so; reviewing the platform's version needs the
API to return it, which it does not yet. The card sets no Turn scope: there
is no skill agent yet, so the org's chat stays inert beside it.

The Resources Page is one list of everything a project can depend on
(`features/resources/`), filtered by kind: Platform (the platform's resource
types), External (the organization's Registered External resources, and the
Project External resources each project holds, tagged "In <project>") and
From projects (other projects' endpoints, which have no Page of their own).
Names collide across kinds and projects, so a Resource card's address keeps
the kind and project in its search where the name alone is not enough
(`model/resources.ts`, `resourceAddress`): none for a registered resource,
`?project=` for a project's own, `?kind=platform`, `?kind=endpoint&project=`.
A registered resource's card is the one the organization edits, one draft and
one Save (register at `/resources/new`, update after; its resource docs go
back untouched, since an update without them drops them); a platform type and
an endpoint are read-only; a project's own resource is read-only with Promote
to organization, a Panel for the consumption instructions and any values not
carried over from the project, after which the card opens on the registered,
editable record. No Resource card sets a Turn scope (there is no resource
agent). The Design card's component view links each dependency that reuses a
registered resource to its card (`registeredResourcesOf`, from the
dependency's `resource.ref`).
