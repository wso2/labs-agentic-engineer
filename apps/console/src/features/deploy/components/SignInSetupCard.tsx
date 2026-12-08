/**
 * Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
 *
 * WSO2 LLC. licenses this file to you under the Apache License,
 * Version 2.0 (the "License"); you may not use this file except
 * in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

import { useEffect, useRef, useState, type ReactNode } from "react";
import { Alert, Box, Button, Chip, IconButton, Skeleton, TextField, Tooltip, Typography } from "@wso2/oxygen-ui";
import { Check, Copy } from "@wso2/oxygen-ui-icons-react";
import { EmptyState } from "../../../components/EmptyState";
import { stamp } from "../../../lib/stamp";
import { CardOverlay } from "../../projects/components/CardOverlay";
import { SecretField } from "../../settings/components/CredentialField";
import { useEnvironments } from "../api/deploy";
import { isStaleSubmit, useConfirmIdpAddresses, useIdpSetup, useSubmitIdpObjects, type IdpSetupView } from "../api/idpSetup";
import { useDeployBoard } from "../useDeployBoard";
import { backToBuild } from "../model/fromBuild";
import { changeMark, draftFrom, missingFrom, submissionOf, type IdpObjectsDraft } from "../model/idpSetup";
import { TryItPanel } from "./TryItPanel";

// An environment's Sign-in setup card, over the Deploy Page (#1007): what its
// IdP must hold when the IdP is the admin's, in two sections a build waits on
// in turn. The admin creates the objects on the IdP; whoever has the project
// open hands AE the results here.

type IdpObjects = NonNullable<IdpSetupView["objects"]>;
type IdpAddresses = NonNullable<IdpSetupView["addresses"]>;
type Change = IdpObjects["roles"][number]["change"];

function Mark({ change }: { change: Change }) {
  const mark = changeMark(change);
  return mark ? <Chip size="small" variant="outlined" color={mark.tone} label={mark.label} /> : null;
}

// A list of scopes in running text: each one whole, never broken at a hyphen.
function ScopeList({ scopes }: { scopes: string[] }) {
  if (scopes.length === 0) return <>no scope</>;
  return (
    <>
      {scopes.map((scope, i) => (
        <span key={scope}>
          {i > 0 && ", "}
          <Box component="span" sx={{ fontFamily: "monospace", whiteSpace: "nowrap" }}>
            {scope}
          </Box>
        </span>
      ))}
    </>
  );
}

function CopyText({ text, label }: { text: string; label: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => setCopied(false), [text]);
  return (
    <Box sx={{ display: "flex", alignItems: "center", gap: 0.5, minWidth: 0 }}>
      <Typography variant="body2" sx={{ fontFamily: "monospace", overflowWrap: "anywhere" }}>
        {text}
      </Typography>
      <Tooltip title={copied ? "Copied" : `Copy ${label}`}>
        <IconButton
          size="small"
          aria-label={`Copy ${label}`}
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(text);
              setCopied(true);
            } catch {
              // The clipboard is a convenience; the text is on screen.
            }
          }}
        >
          {copied ? <Check size={14} /> : <Copy size={14} />}
        </IconButton>
      </Tooltip>
    </Box>
  );
}

function Section({ title, state, children, anchor }: { title: string; state: ReactNode; children: ReactNode; anchor?: React.Ref<HTMLElement> }) {
  return (
    <Box component="section" aria-label={title} ref={anchor} sx={{ display: "flex", flexDirection: "column", gap: 1.5 }}>
      <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
        <Typography component="h2" variant="h6" sx={{ fontWeight: 600 }}>
          {title}
        </Typography>
        {state}
      </Box>
      {children}
    </Box>
  );
}

function Rows({ heading, children }: { heading: string; children: ReactNode }) {
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
      <Typography component="h3" variant="subtitle2" color="text.secondary">
        {heading}
      </Typography>
      {children}
    </Box>
  );
}

function confirmedChip(state: string, at: string | null | undefined, by: string | undefined, waiting: string) {
  return state === "confirmed" ? (
    <Tooltip title={at ? `Confirmed ${stamp(at)}${by ? ` by ${by}` : ""}` : "Confirmed"}>
      <Chip size="small" variant="outlined" color="success" label="Confirmed" />
    </Tooltip>
  ) : (
    <Chip size="small" variant="outlined" color="warning" label={waiting} />
  );
}

function ObjectsSection({ projectName, environment, objects }: { projectName: string; environment: string; objects: IdpObjects }) {
  const submit = useSubmitIdpObjects(projectName, environment);
  const [draft, setDraft] = useState<IdpObjectsDraft>(() => draftFrom(objects));
  const [saved, setSaved] = useState(false);
  // A new list (another version, or a change since the card read it) keeps
  // what was typed for each item still on it.
  useEffect(() => setDraft((typing) => draftFrom(objects, typing)), [objects.revision]); // eslint-disable-line react-hooks/exhaustive-deps
  const missing = missingFrom(objects, draft);

  return (
    <Section title="Objects to create" state={confirmedChip(objects.state, objects.confirmedAt, objects.confirmedBy, "A build waits for these")}>
      <Typography variant="body2" color="text.secondary">
        For version {objects.version}. The IdP&apos;s admin creates these, then you enter what they created and submit
        once. AE cannot check them on the IdP.
      </Typography>

      <Rows heading="Sign-in clients">
        {objects.clients.map((c) => (
          <Box key={c.dependency} sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
            <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
              <Typography sx={{ fontWeight: 600 }}>{c.dependency}</Typography>
              <Mark change={c.change} />
            </Box>
            <Typography variant="body2" color="text.secondary">
              Scopes it asks for:
            </Typography>
            <Box sx={{ display: "flex", flexWrap: "wrap", columnGap: 1.5, rowGap: 0.25 }}>
              {c.scopes.map((scope) => (
                <Typography key={scope} variant="body2" sx={{ fontFamily: "monospace", whiteSpace: "nowrap" }}>
                  {scope}
                </Typography>
              ))}
            </Box>
            {c.change !== "removed" && (
              <TextField
                size="small"
                label={`${c.dependency} client id`}
                value={draft.clientIds[c.dependency] ?? ""}
                onChange={(e) => {
                  setSaved(false);
                  setDraft((d) => ({ ...d, clientIds: { ...d.clientIds, [c.dependency]: e.target.value } }));
                }}
                disabled={submit.isPending}
                autoComplete="off"
                sx={{ maxWidth: 420, "& input": { fontFamily: "monospace" } }}
              />
            )}
          </Box>
        ))}
      </Rows>

      <Rows heading="Scopes">
        {objects.scopes.map((s) => (
          <Box key={s.name} sx={{ display: "flex", alignItems: "center", gap: 1 }}>
            <CopyText text={s.name} label={`scope ${s.name}`} />
            <Mark change={s.change} />
          </Box>
        ))}
      </Rows>

      <Rows heading="Roles">
        {objects.roles.map((r) => (
          <Box key={r.role} sx={{ display: "flex", flexDirection: "column", gap: 0.25 }}>
            <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
              <Typography sx={{ fontWeight: 600 }}>{r.role}</Typography>
              <Mark change={r.change} />
            </Box>
            <Typography variant="body2" color="text.secondary">
              Suggested name <Box component="span" sx={{ fontFamily: "monospace" }}>{r.suggestedName}</Box>, any name works.
              Grants <ScopeList scopes={r.scopes} />; held by {r.groups.join(", ") || "no group"}.
            </Typography>
          </Box>
        ))}
      </Rows>

      <Rows heading="Test users">
        <Alert severity="info">
          These logins are published as a comment on the project&apos;s GitHub issue, where the validation agent reads
          them. Use test accounts that hold test roles only.
        </Alert>
        {objects.testUsers.map((u) => {
          const login = draft.logins[u.role] ?? { username: "", password: "" };
          const setLogin = (next: Partial<typeof login>) => {
            setSaved(false);
            setDraft((d) => ({ ...d, logins: { ...d.logins, [u.role]: { ...login, ...next } } }));
          };
          return (
            <Box key={u.role} sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
              <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                <Typography sx={{ fontWeight: 600 }}>{u.role}</Typography>
                <Mark change={u.change} />
              </Box>
              {u.change === "removed" ? (
                <Typography variant="body2" color="text.secondary">
                  {u.username ? `${u.username}'s login is dropped when you submit.` : "Nothing is stored for it."}
                </Typography>
              ) : (
                <Box sx={{ display: "grid", gridTemplateColumns: { xs: "1fr", sm: "1fr 1fr" }, gap: 1.25, maxWidth: 640 }}>
                  <TextField
                    size="small"
                    label={`${u.role} username`}
                    placeholder={u.suggestedUsername}
                    helperText={`Suggested: ${u.suggestedUsername}`}
                    value={login.username}
                    onChange={(e) => setLogin({ username: e.target.value })}
                    disabled={submit.isPending}
                    autoComplete="off"
                  />
                  <SecretField
                    label={`${u.role} password`}
                    placeholder={u.passwordStored ? "Leave blank to keep it" : ""}
                    value={login.password}
                    onChange={(password) => setLogin({ password })}
                    disabled={submit.isPending}
                    error={undefined}
                    helperText={u.passwordStored ? "A password is stored; blank keeps it." : "The password the admin set."}
                    noun="password"
                    size="small"
                  />
                </Box>
              )}
            </Box>
          );
        })}
      </Rows>

      {submit.isError && (
        <Alert severity={isStaleSubmit(submit.error) ? "warning" : "error"}>
          {isStaleSubmit(submit.error)
            ? "The list changed since you opened it. It is shown again, with what you entered; check it and submit."
            : submit.error.message}
        </Alert>
      )}
      {saved && (
        <Alert severity="success">Saved. The logins are posted on the project&apos;s GitHub issue, and a waiting build goes on.</Alert>
      )}
      <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
        <Button
          variant={objects.state === "confirmed" ? "outlined" : "contained"}
          disabled={missing.length > 0 || submit.isPending}
          onClick={() =>
            submit.mutate(submissionOf(objects, draft), {
              // Passwords are write-only: the form forgets them once they are stored.
              onSuccess: (view) => {
                if (view.objects) setDraft(draftFrom(view.objects));
                setSaved(true);
              },
            })
          }
        >
          {submit.isPending ? "Submitting…" : "Submit"}
        </Button>
        {missing.length > 0 && (
          <Typography variant="caption" color="text.secondary">
            Still needed: {missing.slice(0, 3).join(", ")}
            {missing.length > 3 ? `, and ${missing.length - 3} more` : ""}.
          </Typography>
        )}
      </Box>
    </Section>
  );
}

function AddressesSection({
  projectName,
  environment,
  addresses,
  onTry,
  anchor,
}: {
  projectName: string;
  environment: string;
  addresses: IdpAddresses;
  onTry: (() => void) | null;
  anchor: React.Ref<HTMLElement>;
}) {
  const confirm = useConfirmIdpAddresses(projectName, environment);
  const state =
    addresses.state === "not-deployed" ? (
      <Chip size="small" variant="outlined" label="Known after the first deploy" />
    ) : (
      confirmedChip(addresses.state, addresses.confirmedAt, addresses.confirmedBy, "A build waits for these")
    );

  return (
    <Section title="Addresses to add to the client" state={state} anchor={anchor}>
      {addresses.state === "not-deployed" ? (
        <Typography variant="body2" color="text.secondary">
          A web app&apos;s addresses are known once it is deployed. After its first deploy, a build waits here until the
          admin adds them to the sign-in client.
        </Typography>
      ) : (
        <>
          <Typography variant="body2" color="text.secondary">
            The admin adds these to the sign-in client: where sign-in returns to, and where sign-out returns to.
          </Typography>
          {addresses.webApps.map((w) => (
            <Box key={w.component} sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}>
              <Box sx={{ display: "flex", alignItems: "center", gap: 1 }}>
                <Typography sx={{ fontWeight: 600 }}>{w.component}</Typography>
                <Typography variant="caption" color="text.secondary">
                  client of {w.dependency}
                </Typography>
                <Mark change={w.change} />
              </Box>
              <Typography variant="caption" color="text.secondary">Sign-in callback</Typography>
              <CopyText text={w.callback} label={`${w.component}'s sign-in callback`} />
              <Typography variant="caption" color="text.secondary">Sign-out return</Typography>
              <CopyText text={w.signOut} label={`${w.component}'s sign-out return`} />
            </Box>
          ))}
          {addresses.tryItCallback && (
            <Box sx={{ display: "flex", flexDirection: "column", gap: 0.5 }}>
              <Typography variant="caption" color="text.secondary">Try it callback (every client)</Typography>
              <CopyText text={addresses.tryItCallback} label="the Try it callback" />
            </Box>
          )}
          <Alert severity="info">
            Before you confirm, try signing in as a test user. If it works, the client knows these addresses.
          </Alert>
          {confirm.isError && (
            <Alert severity={isStaleSubmit(confirm.error) ? "warning" : "error"}>
              {isStaleSubmit(confirm.error)
                ? "The addresses changed since you opened them. They are shown again; add any new one to the client, then confirm."
                : confirm.error.message}
            </Alert>
          )}
          <Box sx={{ display: "flex", alignItems: "center", gap: 1.5, flexWrap: "wrap" }}>
            <Button variant="outlined" disabled={!onTry} onClick={() => onTry?.()}>
              Try signing in
            </Button>
            <Button
              variant="contained"
              disabled={addresses.state === "confirmed" || confirm.isPending}
              onClick={() => confirm.mutate(addresses.revision)}
            >
              {confirm.isPending ? "Confirming…" : "Confirm the addresses are on the client"}
            </Button>
          </Box>
        </>
      )}
    </Section>
  );
}

function SignInSetupBody({
  projectName,
  environment,
  section,
}: {
  projectName: string;
  environment: { name: string; label: string };
  section: "objects" | "addresses";
}) {
  const setup = useIdpSetup(projectName, environment.name, { watch: true });
  const board = useDeployBoard(projectName);
  const [trying, setTrying] = useState(false);
  const addressesRef = useRef<HTMLElement>(null);
  const loaded = setup.data !== undefined;
  useEffect(() => {
    if (loaded && section === "addresses") addressesRef.current?.scrollIntoView({ block: "start" });
  }, [loaded, section]);

  const failed = setup.isError ? (
    <Alert
      severity="error"
      action={
        <Button color="inherit" size="small" onClick={() => void setup.refetch()}>
          Try again
        </Button>
      }
    >
      {setup.error.message}
    </Alert>
  ) : null;
  // A failed read again keeps the form, and what was typed in it.
  if (failed && !setup.data) return failed;
  if (!setup.data) {
    return (
      <Box sx={{ display: "flex", flexDirection: "column", gap: 1 }}>
        <Skeleton width="70%" />
        <Skeleton variant="rounded" height={160} />
      </Box>
    );
  }
  const view = setup.data;
  if (!view.applies) {
    return (
      <EmptyState
        compact
        bordered
        description={`AE runs ${environment.label}'s identity provider itself, so there is nothing to set up here.`}
      />
    );
  }
  const column = board.columns?.find((c) => c.name === environment.name);
  return (
    <Box sx={{ display: "flex", flexDirection: "column", gap: 3, maxWidth: 760 }}>
      <Typography color="text.secondary">
        {environment.label}&apos;s identity provider is run by its own admin, and AE has no rights there. What the
        project&apos;s apps need on it is listed here, in the order a build waits for it.
      </Typography>
      {failed}
      {view.objects ? (
        <ObjectsSection projectName={projectName} environment={environment.name} objects={view.objects} />
      ) : (
        <Section title="Objects to create" state={null}>
          <EmptyState compact bordered description="The list appears with the first build: it comes from the version's design." />
        </Section>
      )}
      {view.addresses && (
        <AddressesSection
          projectName={projectName}
          environment={environment.name}
          addresses={view.addresses}
          onTry={column ? () => setTrying(true) : null}
          anchor={addressesRef}
        />
      )}
      {trying && column && (
        <TryItPanel
          projectName={projectName}
          column={column}
          entryLabel={board.columns?.[0]?.label ?? ""}
          onClose={() => setTrying(false)}
        />
      )}
    </Box>
  );
}

/** The Sign-in setup card of one environment, as its route draws it. */
export function SignInSetupCard({
  projectName,
  env,
  section,
  from,
}: {
  projectName: string;
  env: string;
  section: "objects" | "addresses";
  from?: string | undefined;
}) {
  const environments = useEnvironments();
  const found = environments.data?.find((e) => e.name === env);
  const environment = found ? { name: found.name, label: found.displayName || found.name } : null;
  return (
    <CardOverlay card="sign-in-setup" title={`Sign-in setup · ${environment?.label ?? env}`} {...backToBuild(projectName, from)}>
      {environments.isError ? (
        <Alert severity="error">{environments.error.message}</Alert>
      ) : environments.isPending ? (
        <Skeleton width="60%" />
      ) : environment ? (
        <SignInSetupBody projectName={projectName} environment={environment} section={section} />
      ) : (
        <EmptyState compact description={`This organization has no environment called ${env}.`} />
      )}
    </CardOverlay>
  );
}
