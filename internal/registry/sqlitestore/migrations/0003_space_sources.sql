-- A source belongs to a named space. The default tenant's tailnet space is never
-- a row of address_spaces, so the foreign key alone keeps sources out of it, and
-- it also refuses deleting a space that still declares a source.
CREATE TABLE space_sources (
  tailnet_id INTEGER NOT NULL,
  tenant TEXT NOT NULL,
  space TEXT NOT NULL,
  name TEXT NOT NULL CHECK (
    length(name) BETWEEN 1 AND 63
    AND name GLOB '[A-Za-z0-9]*'
    AND name NOT GLOB '*[^A-Za-z0-9._-]*'
  ),
  type TEXT NOT NULL CHECK (type <> ''),
  settings TEXT NOT NULL CHECK (json_valid(settings) AND json_type(settings) = 'object'),
  PRIMARY KEY (tailnet_id, tenant, space, name),
  FOREIGN KEY (tailnet_id, tenant, space) REFERENCES address_spaces (tailnet_id, tenant, name)
) STRICT, WITHOUT ROWID;

CREATE UNIQUE INDEX space_sources_by_folded_name ON space_sources (tailnet_id, tenant, space, name COLLATE NOCASE);

-- Foreign keys hold only on a connection that enables them, so triggers keep
-- the same rules for any other program.
CREATE TRIGGER space_sources_need_space_insert
BEFORE INSERT ON space_sources
WHEN NOT EXISTS (
  SELECT 1 FROM address_spaces
  WHERE tailnet_id = NEW.tailnet_id AND tenant = NEW.tenant AND name = NEW.space
)
BEGIN
  SELECT RAISE(ABORT, 'a source needs an existing named address space');
END;

CREATE TRIGGER space_sources_need_space_update
BEFORE UPDATE OF tailnet_id, tenant, space ON space_sources
WHEN NOT EXISTS (
  SELECT 1 FROM address_spaces
  WHERE tailnet_id = NEW.tailnet_id AND tenant = NEW.tenant AND name = NEW.space
)
BEGIN
  SELECT RAISE(ABORT, 'a source needs an existing named address space');
END;

CREATE TRIGGER address_spaces_keep_sources_delete
BEFORE DELETE ON address_spaces
WHEN EXISTS (
  SELECT 1 FROM space_sources
  WHERE tailnet_id = OLD.tailnet_id AND tenant = OLD.tenant AND space = OLD.name
)
BEGIN
  SELECT RAISE(ABORT, 'address space still declares a source');
END;

CREATE TRIGGER address_spaces_keep_sources_update
BEFORE UPDATE OF tailnet_id, tenant, name ON address_spaces
WHEN EXISTS (
  SELECT 1 FROM space_sources
  WHERE tailnet_id = OLD.tailnet_id AND tenant = OLD.tenant AND space = OLD.name
)
BEGIN
  SELECT RAISE(ABORT, 'address space still declares a source');
END;

-- SQLite cannot alter a CHECK, so events is rebuilt again to allow kind
-- 'source'. Dropping the old table drops its indexes and append-only triggers,
-- which follow here again.
CREATE TABLE events_rebuilt (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tailnet_id INTEGER NOT NULL REFERENCES tailnets(id),
  at TEXT NOT NULL,
  action TEXT NOT NULL CHECK (action IN ('reserve', 'allocate', 'release', 'import', 'map', 'unmap')),
  kind TEXT NOT NULL CHECK (kind IN (
    'site_id', 'subnet_pool', 'service_address', 'udp_port', 'tenant', 'address_space', 'site_mapping', 'source'
  )),
  key TEXT NOT NULL,
  site TEXT,
  before_value TEXT,
  after_value TEXT,
  actor TEXT,
  tenant TEXT,
  space TEXT
) STRICT;

INSERT INTO events_rebuilt (id, tailnet_id, at, action, kind, key, site, before_value, after_value, actor, tenant, space)
SELECT id, tailnet_id, at, action, kind, key, site, before_value, after_value, actor, tenant, space FROM events ORDER BY id;

DROP TABLE events;

ALTER TABLE events_rebuilt RENAME TO events;

CREATE INDEX events_by_tailnet ON events (tailnet_id, id DESC);
CREATE INDEX events_by_key ON events (tailnet_id, kind, key, id DESC);

CREATE TRIGGER events_no_update
BEFORE UPDATE ON events
BEGIN
  SELECT RAISE(ABORT, 'registry events are append-only');
END;

CREATE TRIGGER events_no_delete
BEFORE DELETE ON events
BEGIN
  SELECT RAISE(ABORT, 'registry events are append-only');
END;

-- INSERT OR REPLACE deletes the old row without firing delete triggers.
CREATE TRIGGER events_no_replace
BEFORE INSERT ON events
WHEN EXISTS (SELECT 1 FROM events WHERE id = NEW.id)
BEGIN
  SELECT RAISE(ABORT, 'registry events are append-only');
END;
