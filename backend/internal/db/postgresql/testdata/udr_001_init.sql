-- Copy of UDR's PostgreSQL migration 001_init.sql (mori1213/udr branch
-- feat/udr-db-abstraction, 80626ad), used to create UDR's tables in tests.
-- Version 1. Run in a dedicated, empty UDR schema using search_path.
-- Documents stay intact; generated columns keep lookup keys in sync after updates.
BEGIN;
CREATE COLLATION udr_ignore_case (provider = icu, locale = 'en-u-ks-level2', deterministic = false);
CREATE TABLE subscription_amf_3gpp_registration (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_amf_3gpp_registration (ue_id);

CREATE TABLE subscription_amf_non_3gpp_registration (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_amf_non_3gpp_registration (ue_id);

CREATE TABLE subscription_smf_registration (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  pdu_session_id jsonb GENERATED ALWAYS AS (doc -> 'pduSessionId') STORED
);
CREATE INDEX ON subscription_smf_registration (ue_id, pdu_session_id);
CREATE INDEX ON subscription_smf_registration (ue_id COLLATE udr_ignore_case);

CREATE TABLE subscription_smsf_3gpp_registration (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_smsf_3gpp_registration (ue_id);

CREATE TABLE subscription_smsf_non_3gpp_registration (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_smsf_non_3gpp_registration (ue_id);

CREATE TABLE subscription_authentication (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_authentication (ue_id);

CREATE TABLE subscription_authentication_status (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_authentication_status (ue_id);

CREATE TABLE subscription_authentication_sor (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_authentication_sor (ue_id);

CREATE TABLE subscription_am_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  serving_plmn_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'servingPlmnId') STORED
);
CREATE INDEX ON subscription_am_data (ue_id, serving_plmn_id);

CREATE TABLE subscription_smf_selection_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  serving_plmn_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'servingPlmnId') STORED
);
CREATE INDEX ON subscription_smf_selection_data (ue_id, serving_plmn_id);

CREATE TABLE subscription_sms_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  serving_plmn_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'servingPlmnId') STORED
);
CREATE INDEX ON subscription_sms_data (ue_id, serving_plmn_id);

CREATE TABLE subscription_sms_management_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  serving_plmn_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'servingPlmnId') STORED
);
CREATE INDEX ON subscription_sms_management_data (ue_id, serving_plmn_id);

CREATE TABLE subscription_trace_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  serving_plmn_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'servingPlmnId') STORED
);
CREATE INDEX ON subscription_trace_data (ue_id, serving_plmn_id);

CREATE TABLE subscription_shared_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  shared_data_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'sharedDataId') STORED
);
CREATE INDEX ON subscription_shared_data (shared_data_id);

CREATE TABLE subscription_odb_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_odb_data (ue_id);

CREATE TABLE subscription_ee_profile_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_ee_profile_data (ue_id);

CREATE TABLE subscription_operator_specific_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_operator_specific_data (ue_id);

CREATE TABLE subscription_pp_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON subscription_pp_data (ue_id);

CREATE TABLE policy_bdt_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  bdt_reference_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'bdtReferenceId') STORED
);
CREATE INDEX ON policy_bdt_data (bdt_reference_id);

CREATE TABLE policy_plmn_ue_policy_set (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  plmn_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'plmnId') STORED
);
CREATE INDEX ON policy_plmn_ue_policy_set (plmn_id);

CREATE TABLE policy_sponsor_connectivity_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  sponsor_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'sponsorId') STORED
);
CREATE INDEX ON policy_sponsor_connectivity_data (sponsor_id);

CREATE TABLE policy_ue_am_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON policy_ue_am_data (ue_id);

CREATE TABLE policy_ue_sm_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON policy_ue_sm_data (ue_id);
CREATE INDEX ON policy_ue_sm_data (ue_id COLLATE udr_ignore_case);

CREATE TABLE policy_ue_operator_specific_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON policy_ue_operator_specific_data (ue_id);

CREATE TABLE policy_usage_monitoring_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  usage_mon_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'usageMonId') STORED,
  limit_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'limitId') STORED
);
CREATE INDEX ON policy_usage_monitoring_data (ue_id, usage_mon_id);
CREATE INDEX ON policy_usage_monitoring_data (ue_id, limit_id);

CREATE TABLE policy_ue_policy_set (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED
);
CREATE INDEX ON policy_ue_policy_set (ue_id);

CREATE TABLE application_influence_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  influence_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'influenceId') STORED,
  dnn text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'dnn') STORED,
  supi text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'supi') STORED,
  internal_group_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'interGroupId') STORED,
  snssai_sst jsonb GENERATED ALWAYS AS (doc #> '{snssai,sst}') STORED,
  snssai_sd text COLLATE "C" GENERATED ALWAYS AS (doc #>> '{snssai,sd}') STORED
);
CREATE INDEX ON application_influence_data (influence_id);
CREATE INDEX ON application_influence_data (dnn);
CREATE INDEX ON application_influence_data (supi);
CREATE INDEX ON application_influence_data (internal_group_id);
CREATE INDEX ON application_influence_data (snssai_sst, snssai_sd);

CREATE TABLE application_pfd (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  application_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'applicationId') STORED
);
CREATE INDEX ON application_pfd (application_id);

CREATE TABLE subscription_sm_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  serving_plmn_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'servingPlmnId') STORED,
  snssai_sst jsonb GENERATED ALWAYS AS (doc #> '{singleNssai,sst}') STORED,
  snssai_sd text COLLATE "C" GENERATED ALWAYS AS (doc #>> '{singleNssai,sd}') STORED
);
CREATE INDEX ON subscription_sm_data (ue_id, serving_plmn_id);
CREATE INDEX ON subscription_sm_data (ue_id COLLATE udr_ignore_case, serving_plmn_id COLLATE udr_ignore_case, snssai_sst, snssai_sd COLLATE udr_ignore_case);
CREATE INDEX ON subscription_sm_data USING gin ((doc -> 'dnnConfigurations'));

CREATE TABLE subscription_identity_data (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  doc jsonb NOT NULL CHECK (jsonb_typeof(doc) = 'object'),
  ue_id text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'ueId') STORED,
  gpsi text COLLATE "C" GENERATED ALWAYS AS (doc ->> 'gpsi') STORED
);
CREATE INDEX ON subscription_identity_data (ue_id);
CREATE INDEX ON subscription_identity_data (gpsi);

CREATE TABLE udr_schema_version (
  singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
  version integer NOT NULL
);
INSERT INTO udr_schema_version (version) VALUES (1);
COMMIT;
