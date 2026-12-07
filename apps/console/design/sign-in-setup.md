# Sign-in setup

Where a person hands AE what the admin of an environment's identity provider
created, when that IdP is the admin's (`environment.idp.objects: imported`)
and AE has no rights on it. A build on such an install waits twice for a
person, and this card is where both waits end. Why a waiting build links here:
[ADR-0006](decisions/ADR-0006-a-waiting-build-names-its-wait-and-links-to-its-screen.md).
Code: `features/deploy/` (`components/SignInSetupCard.tsx`, `model/idpSetup.ts`,
`api/idpSetup.ts`). The feature is wso2/labs-agentic-engineer#1007; there is
no PRD entry for it in this repo.

## Where it shows

- **The Sign-in setup card**, over the Deploy Page, one per environment
  (`/projects/$p/deploy/$env/sign-in`; `?section=addresses` opens it at its
  addresses). It exists only where the setup applies: on an install whose
  environment IdP AE runs, the card says there is nothing to set up.
- **The environment's card on Deploy** has a **Sign-in setup** link beside
  Configure, only where there is something to set up: a list of objects, or a
  deployed web app's addresses. While a build waits on it, the link carries a
  warning icon, with the tooltip "A build waits for this".
- **The Build card** names each wait in its status and its notice, and the
  notice's **Open Sign-in setup** goes to the card at the section the build
  waits on. Opened from there, the card closes back to that Build card
  (`?from=<version>`).
- **Try it** offers the logins a person entered, the same way it offers the
  ones AE creates: the roles view marks both `owned`, since AE holds their
  passwords.

## The two sections

1. **Objects to create**, for the newest version: each sign-in client with
   the scopes it asks for, each scope with the install's prefix, each role
   with its scopes, its groups and a suggested name (any name works: AE never
   reads it), and one test user per role. The person enters each client id
   and, per role, the username the admin created and its password, and
   submits once. A blank password keeps the stored one. After a change of the
   list, every item is marked against the last confirmed one (New, Changed,
   Removed: delete it from the IdP), and a removed role's login is dropped on
   submit. A notice above the logins says they are published on the project's
   GitHub issue. A build waits on this section before coding (`idp-objects`).
2. **Addresses to add to the client**, known once a web app is deployed: each
   web app's sign-in callback and sign-out return, and the Try it callback,
   each with a copy button. **Try signing in** opens Try it from the card;
   the person confirms the addresses once a sign-in works. A build waits on
   this section after the first deploy and before validation
   (`idp-addresses`).

## Contract

`get-idp-setup`, `put-idp-setup-objects` and `confirm-idp-setup-addresses`
under `/projects/{projectName}/idp-setup`, with `?environment=`. A submit
carries the `revision` it read, so a list that changed meanwhile is refused
(409); the card then reads it again, keeps what the person typed for each
item still listed, and says what happened. The contract says `idp`, the card says "sign-in": a machine client
does not sign in, and the API names must stay true when machine clients join
the list.

## Mock mode

`localStorage.setItem("aep:mock:idp-setup", scenario)`, where scenario is
`imported` (nothing handed over: a build waits for the objects, then the
addresses), `confirmed`, `changed` (a version added, changed and removed a
role, and added a web app whose addresses wait again), `read-error` or
`submit-error`; unset is an IdP AE runs. With
`aep:mock:build-park` set to `values`, a build also waits at the deploy gate
until Xero has its values on Development's Configure card
(`mocks/deployGateState.ts`). Only
Development, where builds deploy, has anything to set up. The mock
run holds at each wait and goes on from there once the card is submitted
(`mocks/buildsState.ts`, `clock`).
