-- Answers to "did this need someone to act?" said from a notification's link
-- before the firing was recorded (docs/design/firinglinks.md, "Not recorded
-- yet"), after 037. A row is kept until a run records the firing and ties it,
-- or until the runs that should have recorded it have gone by.
--
-- rule is the name the link's alert carried, labels the link's (a JSON
-- object), time_at its start; within_s how far a firing's start may be from
-- it. answer is yes or no, with its note; by and said_at who said it and
-- when, admin 1 for an admin; teams those their write was limited to, as a
-- JSON list, '' for every team. It lapses once the ledger is replayed past
-- lapse_at.
CREATE TABLE link_answers (
	id INTEGER PRIMARY KEY,
	rule TEXT NOT NULL,
	labels TEXT NOT NULL,
	time_at INTEGER NOT NULL,
	within_s INTEGER NOT NULL,
	answer TEXT NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	by TEXT NOT NULL,
	admin INTEGER NOT NULL DEFAULT 0,
	said_at INTEGER NOT NULL,
	teams TEXT NOT NULL DEFAULT '',
	lapse_at INTEGER NOT NULL
);
CREATE INDEX link_answers_time ON link_answers (time_at);
