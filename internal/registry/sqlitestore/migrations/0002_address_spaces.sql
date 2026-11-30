CREATE TABLE tenants (
  tailnet_id INTEGER NOT NULL REFERENCES tailnets(id),
  name TEXT NOT NULL CHECK (
    length(name) BETWEEN 1 AND 63
    AND name GLOB '[A-Za-z0-9]*'
    AND name NOT GLOB '*[^A-Za-z0-9._-]*'
    AND (name = 'default' OR lower(name) <> 'default')
  ),
  owner TEXT,
  description TEXT,
  ticket TEXT,
  reserved_at TEXT,
  PRIMARY KEY (tailnet_id, name)
) STRICT, WITHOUT ROWID;

CREATE UNIQUE INDEX tenants_by_folded_name ON tenants (tailnet_id, name COLLATE NOCASE);

CREATE TABLE address_spaces (
  tailnet_id INTEGER NOT NULL,
  tenant TEXT NOT NULL,
  name TEXT NOT NULL CHECK (
    length(name) BETWEEN 1 AND 63
    AND name GLOB '[A-Za-z0-9]*'
    AND name NOT GLOB '*[^A-Za-z0-9._-]*'
    AND lower(name) <> 'tailnet'
  ),
  owner TEXT,
  description TEXT,
  ticket TEXT,
  reserved_at TEXT,
  PRIMARY KEY (tailnet_id, tenant, name),
  FOREIGN KEY (tailnet_id, tenant) REFERENCES tenants (tailnet_id, name)
) STRICT, WITHOUT ROWID;

CREATE UNIQUE INDEX address_spaces_by_folded_name ON address_spaces (tailnet_id, tenant, name COLLATE NOCASE);

-- The key lets a site ID map once in a tailnet, whichever tenant maps it.
CREATE TABLE space_sites (
  tailnet_id INTEGER NOT NULL,
  site_id INTEGER NOT NULL CHECK (site_id BETWEEN 0 AND 65535),
  tenant TEXT NOT NULL,
  space TEXT NOT NULL,
  site TEXT NOT NULL CHECK (site <> ''),
  PRIMARY KEY (tailnet_id, site_id),
  FOREIGN KEY (tailnet_id, tenant, space) REFERENCES address_spaces (tailnet_id, tenant, name)
) STRICT, WITHOUT ROWID;

CREATE INDEX space_sites_by_space ON space_sites (tailnet_id, tenant, space);

CREATE TABLE space_pools (
  tailnet_id INTEGER NOT NULL,
  tenant TEXT NOT NULL,
  space TEXT NOT NULL,
  cidr TEXT NOT NULL,
  family INTEGER NOT NULL CHECK (family IN (4, 6)),
  range_start BLOB NOT NULL CHECK (length(range_start) = 16),
  range_end BLOB NOT NULL CHECK (length(range_end) = 16),
  site TEXT NOT NULL CHECK (site <> ''),
  usage TEXT CHECK (usage = 'external'),
  owner TEXT,
  description TEXT,
  ticket TEXT,
  reserved_at TEXT,
  PRIMARY KEY (tailnet_id, tenant, space, cidr),
  FOREIGN KEY (tailnet_id, tenant, space) REFERENCES address_spaces (tailnet_id, tenant, name),
  CHECK (range_start <= range_end)
) STRICT, WITHOUT ROWID;

CREATE INDEX space_pools_range ON space_pools (tailnet_id, tenant, space, family, range_start);

CREATE TRIGGER space_pools_overlap_insert
BEFORE INSERT ON space_pools
WHEN EXISTS (
  SELECT 1 FROM space_pools
  WHERE tailnet_id = NEW.tailnet_id
    AND tenant = NEW.tenant
    AND space = NEW.space
    AND family = NEW.family
    AND range_start <= NEW.range_end
    AND range_end >= NEW.range_start
    AND site <> NEW.site
)
BEGIN
  SELECT RAISE(ABORT, 'subnet pool overlaps a pool held by a different site');
END;

CREATE TRIGGER space_pools_overlap_update
BEFORE UPDATE OF tailnet_id, tenant, space, site, range_start, range_end, family ON space_pools
WHEN EXISTS (
  SELECT 1 FROM space_pools
  WHERE tailnet_id = NEW.tailnet_id
    AND tenant = NEW.tenant
    AND space = NEW.space
    AND family = NEW.family
    AND range_start <= NEW.range_end
    AND range_end >= NEW.range_start
    AND site <> NEW.site
    AND NOT (tailnet_id = OLD.tailnet_id AND tenant = OLD.tenant AND space = OLD.space AND cidr = OLD.cidr)
)
BEGIN
  SELECT RAISE(ABORT, 'subnet pool overlaps a pool held by a different site');
END;

ALTER TABLE subnet_pools ADD COLUMN usage TEXT CHECK (usage = 'external');

-- SQLite cannot alter a CHECK, so events is rebuilt. Dropping the old table
-- drops its indexes and append-only triggers, which follow here again.
CREATE TABLE events_rebuilt (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  tailnet_id INTEGER NOT NULL REFERENCES tailnets(id),
  at TEXT NOT NULL,
  action TEXT NOT NULL CHECK (action IN ('reserve', 'allocate', 'release', 'import', 'map', 'unmap')),
  kind TEXT NOT NULL CHECK (kind IN (
    'site_id', 'subnet_pool', 'service_address', 'udp_port', 'tenant', 'address_space', 'site_mapping'
  )),
  key TEXT NOT NULL,
  site TEXT,
  before_value TEXT,
  after_value TEXT,
  actor TEXT,
  tenant TEXT,
  space TEXT
) STRICT;

INSERT INTO events_rebuilt (id, tailnet_id, at, action, kind, key, site, before_value, after_value, actor)
SELECT id, tailnet_id, at, action, kind, key, site, before_value, after_value, actor FROM events ORDER BY id;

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
