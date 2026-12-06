CREATE TABLE users (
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

-- 1. Case-insensitive email lookup and uniqueness (replaces or pairs with unique email constraint)
CREATE UNIQUE INDEX users_email_lower_uidx ON users (LOWER(email));

-- 2. Signups / recent users feed or date-range reporting
CREATE INDEX users_created_at_idx ON users (created_at DESC);

-- 3. Country filtering paired with recent signups (if filtering by country often)
CREATE INDEX users_country_created_at_idx ON users (country, created_at DESC);

CREATE TYPE project_type AS ENUM (
  'api'
);

CREATE TABLE projects (
  id UUID PRIMARY KEY DEFAULT uuidv7(),
  user_id UUID NOT NULL REFERENCES users(id),
  name TEXT NOT NULL CONSTRAINT projects_name_not_empty CHECK (length(btrim(name)) > 0),
  slug TEXT NOT NULL,
  type project_type NOT NULL DEFAULT 'api',
  created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
  UNIQUE (user_id, slug)
)