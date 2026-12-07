-- Tables webconsole creates. Every statement is idempotent: PCF and CHF run
-- the same CREATE TABLE IF NOT EXISTS for the policy tables, under the same
-- advisory lock (see client.go).

-- Shared with PCF (flow rules, QoS flows, charging templates and copies) and
-- CHF (charging copies). Must stay identical to PCF's
-- internal/db/postgresql/schema.sql.
CREATE TABLE IF NOT EXISTS policy_ues_charging_data (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object')
);
CREATE TABLE IF NOT EXISTS policy_ues_qos_flow (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object')
);
CREATE TABLE IF NOT EXISTS policy_ues_flow_rule (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object')
);

-- Used by webconsole only. Same layout as UDR's tables: the record is kept
-- whole in doc, lookup keys are generated from it.
CREATE TABLE IF NOT EXISTS webconsole_web_authentication (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
    ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
    tenant_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'tenantId') STORED
);
CREATE TABLE IF NOT EXISTS webconsole_tenant (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
    tenant_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'tenantId') STORED,
    tenant_name text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'tenantName') STORED
);
CREATE TABLE IF NOT EXISTS webconsole_user (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
    tenant_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'tenantId') STORED,
    user_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'userId') STORED,
    email text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'email') STORED
);
CREATE TABLE IF NOT EXISTS webconsole_profile (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
    profile_name text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'profileName') STORED
);
