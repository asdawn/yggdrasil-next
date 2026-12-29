-- Candidate L0 store, independent of every local character database.
PRAGMA foreign_keys = ON;
CREATE TABLE soul (
  account TEXT NOT NULL,
  id TEXT NOT NULL,
  sex TEXT NOT NULL CHECK (sex IN ('男','女')),
  affinity TEXT NOT NULL,
  peak INTEGER NOT NULL CHECK (peak BETWEEN 0 AND 90),
  strength INTEGER NOT NULL CHECK (strength >= 0),
  agility INTEGER NOT NULL CHECK (agility >= 0),
  vitality INTEGER NOT NULL CHECK (vitality >= 0),
  spirit INTEGER NOT NULL CHECK (spirit >= 0),
  leaf TEXT NOT NULL,
  ready_at INTEGER NOT NULL,
  revision INTEGER NOT NULL DEFAULT 1 CHECK (revision > 0),
  PRIMARY KEY (account,id),
  CHECK (strength+agility+vitality+spirit <= 995)
) STRICT;
CREATE TABLE mastery (
  account TEXT NOT NULL, id TEXT NOT NULL, prototype TEXT NOT NULL,
  units INTEGER NOT NULL CHECK (units BETWEEN 0 AND 10000),
  PRIMARY KEY (account,id,prototype),
  FOREIGN KEY (account,id) REFERENCES soul ON DELETE CASCADE
) STRICT;
CREATE TABLE imprint (
  account TEXT NOT NULL, id TEXT NOT NULL, badge TEXT NOT NULL,
  PRIMARY KEY (account,id,badge),
  FOREIGN KEY (account,id) REFERENCES soul ON DELETE CASCADE
) STRICT;
CREATE TABLE seal (
  account TEXT NOT NULL, id TEXT NOT NULL, series TEXT NOT NULL,
  units INTEGER NOT NULL CHECK (units BETWEEN 0 AND 10000),
  PRIMARY KEY (account,id),
  FOREIGN KEY (account,id) REFERENCES soul ON DELETE CASCADE
) STRICT;
CREATE TABLE crossing (
  account TEXT NOT NULL, id TEXT NOT NULL, token TEXT NOT NULL,
  source TEXT NOT NULL, target TEXT NOT NULL CHECK (source <> target),
  revision INTEGER NOT NULL, arrived_at INTEGER NOT NULL,
  PRIMARY KEY (account,id,token),
  UNIQUE (account,id,revision),
  FOREIGN KEY (account,id) REFERENCES soul ON DELETE CASCADE
) STRICT;
