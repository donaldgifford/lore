-- The database roles lore expects (DESIGN-0001 § Database roles). In a
-- real deployment the operator creates these with real passwords. For
-- the local stack and the tests each role's password is its name.
--
--   lore_owner   runs migrations and owns every object
--   lore_writer  the ingest and worker roles: appends events, writes projections
--   lore_api     the api role: reads projections, writes only what belongs to a person
CREATE ROLE lore_owner LOGIN PASSWORD 'lore_owner';
CREATE ROLE lore_writer LOGIN PASSWORD 'lore_writer';
CREATE ROLE lore_api LOGIN PASSWORD 'lore_api';
ALTER DATABASE lore OWNER TO lore_owner;
ALTER SCHEMA public OWNER TO lore_owner;
