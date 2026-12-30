-- Indexes for webconsole's own lookups, created when db.postgresql.ensureIndexes
-- is set (like PCF and CHF). UDR's tables come with their own indexes.

CREATE INDEX IF NOT EXISTS webconsole_web_authentication_ue ON webconsole_web_authentication (ue_id);
CREATE INDEX IF NOT EXISTS webconsole_tenant_id ON webconsole_tenant (tenant_id);
CREATE INDEX IF NOT EXISTS webconsole_tenant_name ON webconsole_tenant (tenant_name);
CREATE INDEX IF NOT EXISTS webconsole_user_key ON webconsole_user (tenant_id, user_id);
CREATE INDEX IF NOT EXISTS webconsole_user_email ON webconsole_user (email);
CREATE INDEX IF NOT EXISTS webconsole_profile_name ON webconsole_profile (profile_name);

-- Subscriber-owned rows of the shared policy tables (PCF looks them up by
-- ueId, S-NSSAI and DNN with its own indexes).
CREATE INDEX IF NOT EXISTS webconsole_flow_rule_owner
    ON policy_ues_flow_rule ((doc ->> 'ueId'), (doc ->> 'servingPlmnId'));
CREATE INDEX IF NOT EXISTS webconsole_qos_flow_owner
    ON policy_ues_qos_flow ((doc ->> 'ueId'), (doc ->> 'servingPlmnId'));
CREATE INDEX IF NOT EXISTS webconsole_charging_template_owner
    ON policy_ues_charging_data ((doc ->> 'ueId'), (doc ->> 'servingPlmnId'))
    WHERE doc ->> 'ratingGroup' IS NULL;
