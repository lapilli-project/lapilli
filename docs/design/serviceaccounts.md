# Service accounts, and roles that end

Status: built, unreleased (schema 037).

## Why

`lapilli serve` lets in only the people a sign-in names. A program gets in
the same way: behind a sign-in in front (`--proxy-jwt`, `--user-header`) as
whatever identity the proxy lets through, or, with lapilli's own sign-in
(`--oidc-issuer`), with an ID token the provider gave this client. A client
credentials grant gives an access token, not an ID token, and isn't taken
([signin.md](signin.md), "API clients and agents"). So outside Google Cloud,
where `gcloud auth print-identity-token` makes one, a CI job, a script or an
agent with no person behind it has no way in that isn't a person's: a
person's ID token, copied, for a day.

Grafana has service accounts with tokens, Argo CD a project's roles with
tokens, GitLab a project's access tokens: a name that is no one's, with a
role, and tokens an admin makes, sees once and takes back.

A role given in the UI also lasts until an admin takes it away. Help for an
incident, a new teammate's first week, a contractor's month: each ends,
and the role is forgotten.

## What it is

**A service account** is a name of its own, `sa:NAME` (lower-case letters,
digits and `-`, up to 64), with a role: a viewer, or an editor of every team
or of one, as a role given in the UI is ([serveops.md](serveops.md), "Roles
kept in the ledger"). Never an admin or an approver: as the UI gives no one
those, it gives no service account those. It may end (`expires`), and then
none of its tokens is taken.

**A token** is a service account's way in: `lapilli_sa_` and 52 characters
of base32 (256 random bits), shown once, when it is made. The ledger keeps
its SHA-256 and its last four characters, to tell it apart in a list, never
the token. Each has an end (`expires`: 7, 30, 90 or 365 days, or never;
90 days unless another is chosen), the admin who made it, when it was last
used (written at most once a minute a token), and when it was taken back.

A request with `Authorization: Bearer lapilli_sa_...` is the service
account's, in every way of signing in, and its role is the account's:

- A token the ledger doesn't hold, ended, taken back, or of an account that
  ended or was removed is refused with 401, `WWW-Authenticate: Bearer
  error="invalid_token"` and one of a few fixed descriptions, as an ID token
  is; never what the token held.
- A request that a sign-in in front also names someone in (`--user-header`,
  `--groups-header`, `--proxy-jwt`'s JWT) and that carries a token is
  refused with 400: two identities, and no way to tell which it is. A
  machine let through IAP or an ALB as its own identity needs no token: that
  identity can be given a role as anyone's is.
- With `--oidc-issuer`, a token takes the place of an ID token as the bearer.

What it may do is what its role may, as for a person, with these
differences:

- **It never approves or undoes a change**, as an agent doesn't: that is a
  person's, in a browser.
- **A change it proposes is kept under `sa:NAME`**, counts against the
  account's own proposals an hour, and can't be approved by the person who
  made the token it was proposed with: they hold the token, as a person
  holds the proposal an agent made for them.
- **It never sees the Roles page or who holds a role**, as no editor does.

**Roles that end.** A role given in the UI or the API may have an end
(`expires`); past it, the role is not applied, and the Roles page shows it
as ended until an admin removes it. A role `--config` declares may end too
(`until:` beside `user:` or `group:`).

## Where it is made

Only an admin, only where roles are kept (`--admins` given, not
`--read-only`, the sign-in names people: as for roles in the UI):

- The Roles page has a section for service accounts: make one (name, role,
  team, end), its tokens (made, by whom, end, last used, last four
  characters), make a token (shown once, with a copy button and the
  `Authorization` header to send), take one back, remove the account.
- The API: `GET POST /api/v1/service-accounts`, `DELETE
  /api/v1/service-accounts/{id}`, `POST /api/v1/service-accounts/{id}/tokens`
  (the token in the answer, once), `DELETE
  /api/v1/service-accounts/{id}/tokens/{token}`.
- `GET /api/v1/me` says, for a token, the account, its role and teams.
- The activity log notes each made, removed, token made and token taken
  back, under the admin who did it; a service account's own writes are
  noted under `sa:NAME`.
- A team removed takes the service accounts scoped to it, and their tokens,
  with it, in the same write, as it takes its editors.

Not in `--config`: a file declares no secret, and a token made from a file
would be one. Accounts declared in a file, with their tokens made in the UI,
are left for later.

## Schema

`037.sql`:

```sql
CREATE TABLE service_accounts (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	role TEXT NOT NULL CHECK (role IN ('viewer', 'editor')),
	team_id INTEGER NOT NULL DEFAULT 0,
	created INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	expires INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE service_tokens (
	id INTEGER PRIMARY KEY,
	account_id INTEGER NOT NULL REFERENCES service_accounts(id),
	hash TEXT NOT NULL UNIQUE,
	hint TEXT NOT NULL,
	created INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	expires INTEGER NOT NULL DEFAULT 0,
	last_used INTEGER NOT NULL DEFAULT 0,
	revoked INTEGER NOT NULL DEFAULT 0
);
ALTER TABLE grants ADD COLUMN expires INTEGER NOT NULL DEFAULT 0;
```

Times are Unix seconds, 0 for none, as the ledger's are. `lapilli ledger
copy` copies both tables; `--config`'s export leaves them out.

## Security

- **The token is a password.** 256 bits from `crypto/rand`; looked up by
  its hash, which a guess can't come near; the prefix is there so that a
  secret scanner (GitHub's, gitleaks) can name it in a leak.
- **Shown once**: the page that shows it is served `Cache-Control:
  no-store`, and the token is in no URL, log line or activity entry.
- **No more than an editor**: the `CHECK` on `role`, as on `grants`, so a
  bug above the ledger can't store an admin.
- **Taken back at the next request**: tokens are read from the ledger once
  for each change to it, as roles are, across replicas as roles are.
- **Two identities refused**, above: a request a proxy named someone in
  can't also be a service account's, so a token can't take a person's
  request to a role the person doesn't have, nor a person's name to a
  token's writes.

## Left for later

- Accounts declared in `--config`.
- A token scoped to fewer things than its account's role (read the
  incidents API only, say).
- Team-scoped viewing: a viewer, a person or an account, sees every team's.

## As built

Where the code differed from the plan above:

- The account's name is stored whole, `sa:NAME`; the API and the form take
  `NAME` or `sa:NAME`.
- The token's maker can't approve its proposal: `proposals.via` (schema 037)
  holds the maker's name, and `Approve` refuses it. Drafts of expectations
  are not covered.
- There is no copy button, as no page runs a script: the token is shown in a
  select-all box.
- An end given as a day is the end of that day, in `--tz`.
- `GET /api/v1/me` for a token adds `service_account` (`name`, `role`, `team`,
  `token_ends`) to the usual fields; a team's editor's `role` is `viewer`,
  with `teams`, as for a person.
- A role that ends passively writes nothing to the activity log; its end is
  in the `role given` entry.
- Refused tokens count in `lapilli_serve_tokens_refused_total` only where the
  server signs people in itself (`--oidc-issuer`).
- The Korean Roles page says 권한 for a role, as the page does elsewhere.
