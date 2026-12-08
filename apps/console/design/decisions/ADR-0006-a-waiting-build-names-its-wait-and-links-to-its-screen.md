# ADR-0006 — A waiting build names its wait and links to the screen that ends it

**Status:** Accepted · 2026-12-07 · from feature
[#1007](https://github.com/wso2/labs-agentic-engineer/issues/1007) (Sign-in
setup), which adds the second and third kind of wait.

## Context

Some builds stop because only a person can give what comes next. The first
such wait is the deploy gate: the run is built, and every remaining blocker is
a value of an external dependency. The run reports it as `waitingReason:
external-values`, the build card says *Waiting for configuration*, its notice
links to the environment's Configure card, and saving the values there lets
the run go on by itself (`features/builds/model/explain.ts`,
`routes/projects/$projectName/deploy/$env/configure.tsx`). That pattern was
never written down.

Feature #1007 adds two more waits for an install whose environment IdP is run
by its own admin: one at build, for what the admin creates on the IdP
(`idp-objects`), and one after a web app's first deploy, for the app's
addresses on the client (`idp-addresses`). More will follow. Without a rule,
each new wait could invent its own way to tell the person and its own way to
continue.

## Decision

1. **A run that waits for a person says why.** The run's `waitingReason` names
   the wait. Empty means the ordinary pause between cycles, which needs no
   explanation. Each reason is one value of the contract's enum.
2. **Each reason has one screen that ends it.** The build card's notice names
   the wait in words, says what the person must give, and links to that
   screen. The person never looks for it.
3. **Submitting that screen is the only action.** The console sends no
   separate "resume". The platform sees what was given and resumes the run by
   itself, and the notice says so. A run that is cancelled while it waits
   loses nothing the person entered: it stays for the next build.
4. **The screen closes back to the build that linked it.** The notice's
   link carries the version (`?from=<version>`), and closing the screen goes
   back to that Build card, so the person returns to the build they were
   following. Opened from anywhere else, the screen closes to the Page it is
   over, as every card does.
5. **The screen is reachable without the wait when its values can change
   later** (a password, a client id), from the place in the console those
   values belong to. The wait links to the same screen, not to a copy.
6. **A new reason comes with all four parts at once:** the enum value in the
   contract, the notice's words, the screen, and a mock scenario for the
   wait.

## Consequences

- The build card's notice follows the run's reason. A reason the console does
  not know yet shows a plain "Waiting" notice with no link, never an error.
- Each new wait adds an entry to the lexicon of build notices.
- Copy and placement of each notice are the feature's; this ADR fixes only the
  shape.

## Alternatives rejected

- **A generic "Resume" button on the build card.** It invites resuming a run
  whose blocker is still there, and it splits one act (giving the value) into
  two.
- **Telling the person only on the GitHub issue.** The issue may carry the
  details for people who work outside the console, but the console must not
  leave a waiting build unexplained.
- **A notice with no link,** which leaves the person to find the screen.
- **Closing to the Page the screen is over, always.** It is the rule for
  every card, and it left a person who followed a build's wait on the Deploy
  Page, away from the build they were watching.
