-- 0001_init (down): drop the extensions enabled by the up migration.
--
-- DROP EXTENSION fails if any object still depends on it, so this only
-- succeeds once every downstream migration that uses vector/uuid-ossp has been
-- rolled back first. Run `make migrate-down` repeatedly from the latest version.

DROP EXTENSION IF EXISTS "uuid-ossp";
DROP EXTENSION IF EXISTS vector;
