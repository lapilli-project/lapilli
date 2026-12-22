-- Service accounts, and roles that end (docs/design/serviceaccounts.md),
-- after 036.
--
-- A service account is a name no person holds, sa:NAME, with a role: a
-- viewer, or an editor of every team (team_id 0) or of one. Never an admin
-- or an approver, as grants never are: the CHECK keeps a bug above the
-- ledger from storing one. name is kept whole, with its sa:, and sa: is
-- reserved: a grant's who must begin user: or group:, and the sign-in
-- takes no name that begins sa:. expires is when the account ends, Unix
-- seconds, 0 for never; none of its tokens is taken after.
CREATE TABLE service_accounts (
	id INTEGER PRIMARY KEY,
	name TEXT NOT NULL UNIQUE CHECK (name LIKE 'sa:_%'),
	role TEXT NOT NULL CHECK (role = 'viewer' OR role = 'editor'),
	team_id INTEGER NOT NULL DEFAULT 0,
	created INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	expires INTEGER NOT NULL DEFAULT 0
);

-- A token is an account's way in: lapilli_sa_ and 52 characters of base32,
-- shown once, when it is made. The ledger keeps its SHA-256 (hash, in
-- hexadecimal) and its last four characters (hint), to tell it apart in a
-- list; never the token. expires, last_used and revoked are Unix seconds,
-- 0 for never, never and not taken back. last_used is written at most once
-- a minute for a token, and without counting as a change to the ledger.
CREATE TABLE service_tokens (
	id INTEGER PRIMARY KEY,
	account_id INTEGER NOT NULL REFERENCES service_accounts (id),
	hash TEXT NOT NULL UNIQUE,
	hint TEXT NOT NULL,
	created INTEGER NOT NULL,
	created_by TEXT NOT NULL,
	expires INTEGER NOT NULL DEFAULT 0,
	last_used INTEGER NOT NULL DEFAULT 0,
	revoked INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX service_tokens_account ON service_tokens (account_id);

-- A role given in the UI, the API or --config may end: past expires (Unix
-- seconds, 0 for never) it is not applied, and stays listed, as ended,
-- until an admin takes it away.
ALTER TABLE grants ADD COLUMN expires INTEGER NOT NULL DEFAULT 0;

-- A change a service account proposed is kept under its name (made_by), and
-- with the person who made the token it was proposed with (via, '' for any
-- other): they hold the token, as the person an agent acts for holds the
-- proposal it made, and can't approve it.
ALTER TABLE proposals ADD COLUMN via TEXT NOT NULL DEFAULT '';
