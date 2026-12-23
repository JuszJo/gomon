-- +goose Up

-- +goose StatementBegin
DO $$
BEGIN
  IF to_regprocedure('uuidv7()') IS NULL THEN
    CREATE FUNCTION uuidv7()
    RETURNS uuid
    AS $fn$
      SELECT encode(
        set_bit(
          set_bit(
            overlay(
              uuid_send(gen_random_uuid())
              PLACING substring(int8send(floor(extract(epoch FROM clock_timestamp()) * 1000)::bigint) FROM 3)
              FROM 1 FOR 6
            ),
            52, 1
          ),
          53, 1
        ),
        'hex'
      )::uuid;
    $fn$ LANGUAGE SQL VOLATILE;
  END IF;
END
$$;
-- +goose StatementEnd

CREATE TABLE IF NOT EXISTS users (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  first_name TEXT NOT NULL,
  last_name TEXT NOT NULL,
  email TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'user',
  country TEXT,
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_uidx ON users (LOWER(email));
CREATE INDEX IF NOT EXISTS users_created_at_idx ON users (created_at DESC);
CREATE INDEX IF NOT EXISTS users_country_created_at_idx ON users (country, created_at DESC);

CREATE TYPE project_type AS ENUM ('api');

CREATE TABLE IF NOT EXISTS projects (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  user_id UUID NOT NULL REFERENCES users(id),
  name TEXT NOT NULL CONSTRAINT projects_name_not_empty CHECK (length(btrim(name)) > 0),
  slug TEXT NOT NULL,
  type project_type NOT NULL DEFAULT 'api',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (user_id, slug)
);

-- +goose Down
DROP TABLE IF EXISTS projects;
DROP TYPE IF EXISTS project_type;

DROP INDEX IF EXISTS users_country_created_at_idx;
DROP INDEX IF EXISTS users_created_at_idx;
DROP INDEX IF EXISTS users_email_lower_uidx;
DROP TABLE IF EXISTS users;

-- +goose StatementBegin
DO $$
DECLARE
  fn_schema TEXT;
BEGIN
  SELECT n.nspname INTO fn_schema
  FROM pg_proc p
  JOIN pg_namespace n ON n.oid = p.pronamespace
  WHERE p.proname = 'uuidv7'
    AND p.pronargs = 0
    AND n.nspname = current_schema();

  IF fn_schema IS NOT NULL THEN
    EXECUTE format('DROP FUNCTION %I.uuidv7()', fn_schema);
  END IF;
END
$$;
-- +goose StatementEnd