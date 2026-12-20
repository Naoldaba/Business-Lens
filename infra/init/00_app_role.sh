#!/bin/sh
# Runs once, at first database initialization (postgres image
# /docker-entrypoint-initdb.d). Creates the least-privilege role the API
# connects as, so Row-Level Security is actually enforced in the running stack
# (the POSTGRES_USER superuser would bypass RLS). ALTER DEFAULT PRIVILEGES makes
# the grants apply to tables the migrate step later creates as POSTGRES_USER.
set -e

: "${APP_DB_PASSWORD:?APP_DB_PASSWORD must be set for the app role}"

psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<-EOSQL
    CREATE ROLE bl_app LOGIN PASSWORD '${APP_DB_PASSWORD}' NOSUPERUSER NOBYPASSRLS;
    GRANT USAGE ON SCHEMA public TO bl_app;
    ALTER DEFAULT PRIVILEGES IN SCHEMA public
        GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO bl_app;
    ALTER DEFAULT PRIVILEGES IN SCHEMA public
        GRANT USAGE, SELECT ON SEQUENCES TO bl_app;
EOSQL
