-- public.access_observation definition

-- Drop table

-- DROP TABLE public.access_observation;

CREATE TABLE public.access_observation (
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	permission_key varchar(64) NOT NULL,
	route varchar(255) NOT NULL,
	"granted" bool NOT NULL,
	first_seen timestamptz DEFAULT now() NOT NULL,
	last_seen timestamptz DEFAULT now() NOT NULL,
	hits int8 DEFAULT 1 NOT NULL,
	CONSTRAINT access_observation_first_seen_not_null NOT NULL first_seen,
	CONSTRAINT access_observation_granted_not_null NOT NULL granted,
	CONSTRAINT access_observation_hits_not_null NOT NULL hits,
	CONSTRAINT access_observation_last_seen_not_null NOT NULL last_seen,
	CONSTRAINT access_observation_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT access_observation_permission_key_not_null NOT NULL permission_key,
	CONSTRAINT access_observation_pkey PRIMARY KEY (merchant_id, user_id, permission_key, route),
	CONSTRAINT access_observation_route_not_null NOT NULL route,
	CONSTRAINT access_observation_user_id_not_null NOT NULL user_id
);


-- public.accounting_connections definition

-- Drop table

-- DROP TABLE public.accounting_connections;

CREATE TABLE public.accounting_connections (
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	status varchar(16) DEFAULT 'setup'::character varying NOT NULL,
	credentials bytea NOT NULL,
	config jsonb DEFAULT '{}'::jsonb NOT NULL,
	state jsonb DEFAULT '{}'::jsonb NOT NULL,
	account_label varchar(255) NULL,
	sync_from date NULL,
	connected_at timestamptz DEFAULT now() NOT NULL,
	activated_at timestamptz NULL,
	last_sync_at timestamptz NULL,
	last_error text NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT accounting_connections_config_not_null NOT NULL config,
	CONSTRAINT accounting_connections_connected_at_not_null NOT NULL connected_at,
	CONSTRAINT accounting_connections_credentials_not_null NOT NULL credentials,
	CONSTRAINT accounting_connections_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT accounting_connections_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT accounting_connections_provider_not_null NOT NULL provider,
	CONSTRAINT accounting_connections_state_not_null NOT NULL state,
	CONSTRAINT accounting_connections_status_check CHECK (((status)::text = ANY ((ARRAY['setup'::character varying, 'active'::character varying, 'error'::character varying])::text[]))),
	CONSTRAINT accounting_connections_status_not_null NOT NULL status,
	CONSTRAINT accounting_connections_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_accounting_connections_active ON public.accounting_connections USING btree (merchant_id) WHERE ((status)::text = 'active'::text);


-- public.accounting_exports definition

-- Drop table

-- DROP TABLE public.accounting_exports;

CREATE TABLE public.accounting_exports (
	id bigserial NOT NULL,
	merchant_id varchar(64) NOT NULL,
	period_from date NOT NULL,
	period_to date NOT NULL,
	closing_mode varchar(10) NOT NULL,
	channels varchar(200) DEFAULT ''::character varying NOT NULL,
	filename varchar(255) NOT NULL,
	r2_key varchar(512) NOT NULL,
	sha256 bpchar(64) NOT NULL,
	size_bytes int4 NOT NULL,
	generated_by varchar(64) NOT NULL,
	generated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT accounting_exports_channels_not_null NOT NULL channels,
	CONSTRAINT accounting_exports_closing_mode_not_null NOT NULL closing_mode,
	CONSTRAINT accounting_exports_filename_not_null NOT NULL filename,
	CONSTRAINT accounting_exports_generated_at_not_null NOT NULL generated_at,
	CONSTRAINT accounting_exports_generated_by_not_null NOT NULL generated_by,
	CONSTRAINT accounting_exports_id_not_null NOT NULL id,
	CONSTRAINT accounting_exports_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT accounting_exports_period_from_not_null NOT NULL period_from,
	CONSTRAINT accounting_exports_period_to_not_null NOT NULL period_to,
	CONSTRAINT accounting_exports_pkey PRIMARY KEY (id),
	CONSTRAINT accounting_exports_r2_key_not_null NOT NULL r2_key,
	CONSTRAINT accounting_exports_sha256_not_null NOT NULL sha256,
	CONSTRAINT accounting_exports_size_bytes_not_null NOT NULL size_bytes,
	CONSTRAINT chk_accounting_exports_closing_mode CHECK (((closing_mode)::text = ANY ((ARRAY['MANUAL'::character varying, 'AUTO'::character varying])::text[])))
);
CREATE INDEX idx_accounting_exports_merchant ON public.accounting_exports USING btree (merchant_id, generated_at DESC);


-- public.accounting_sync_items definition

-- Drop table

-- DROP TABLE public.accounting_sync_items;

CREATE TABLE public.accounting_sync_items (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	period_start date NOT NULL,
	closure_id int8 NULL,
	closure_hash varchar(64) NULL,
	status varchar(16) NOT NULL,
	attempts int4 DEFAULT 0 NOT NULL,
	external_id varchar(128) NULL,
	entry jsonb NULL,
	difference int8 DEFAULT 0 NOT NULL,
	last_error text NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	sent_at timestamptz NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT accounting_sync_items_attempts_not_null NOT NULL attempts,
	CONSTRAINT accounting_sync_items_created_at_not_null NOT NULL created_at,
	CONSTRAINT accounting_sync_items_difference_not_null NOT NULL difference,
	CONSTRAINT accounting_sync_items_id_not_null NOT NULL id,
	CONSTRAINT accounting_sync_items_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT accounting_sync_items_period_start_not_null NOT NULL period_start,
	CONSTRAINT accounting_sync_items_pkey PRIMARY KEY (id),
	CONSTRAINT accounting_sync_items_provider_not_null NOT NULL provider,
	CONSTRAINT accounting_sync_items_status_check CHECK (((status)::text = ANY ((ARRAY['sent'::character varying, 'failed'::character varying, 'uncertain'::character varying, 'skipped'::character varying, 'abandoned'::character varying])::text[]))),
	CONSTRAINT accounting_sync_items_status_not_null NOT NULL status,
	CONSTRAINT accounting_sync_items_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT uq_accounting_sync_items_day UNIQUE (merchant_id, provider, period_start)
);
CREATE INDEX idx_accounting_sync_items_retry ON public.accounting_sync_items USING btree (merchant_id, period_start) WHERE ((status)::text = 'failed'::text);


-- public.allergens definition

-- Drop table

-- DROP TABLE public.allergens;

CREATE TABLE public.allergens (
	allergen_id varchar(35) NOT NULL,
	"name" varchar(50) NOT NULL,
	code varchar(12) NOT NULL,
	icon varchar(12) NOT NULL,
	color varchar(12) NOT NULL,
	CONSTRAINT allergens_allergen_id_not_null NOT NULL allergen_id,
	CONSTRAINT allergens_code_not_null NOT NULL code,
	CONSTRAINT allergens_color_not_null NOT NULL color,
	CONSTRAINT allergens_icon_not_null NOT NULL icon,
	CONSTRAINT allergens_name_not_null NOT NULL name,
	CONSTRAINT allergens_pkey PRIMARY KEY (allergen_id)
);


-- public.api_calls definition

-- Drop table

-- DROP TABLE public.api_calls;

CREATE TABLE public.api_calls (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id varchar(64) NOT NULL,
	query varchar(50) NOT NULL,
	uri text NOT NULL,
	"date" timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT api_calls_date_not_null NOT NULL date,
	CONSTRAINT api_calls_id_not_null NOT NULL id,
	CONSTRAINT api_calls_pkey PRIMARY KEY (id),
	CONSTRAINT api_calls_query_not_null NOT NULL query,
	CONSTRAINT api_calls_uri_not_null NOT NULL uri,
	CONSTRAINT api_calls_user_id_not_null NOT NULL user_id
);


-- public.api_request_logs definition

-- Drop table

-- DROP TABLE public.api_request_logs;

CREATE TABLE public.api_request_logs (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id int8 NULL,
	merchant_id varchar(64) NULL,
	"method" varchar(10) NULL,
	url text NULL,
	payload jsonb NULL,
	status_code int4 NULL,
	ip varchar(45) NULL,
	created_at timestamptz DEFAULT now() NULL,
	duration_ms int4 NULL,
	response_payload jsonb NULL,
	CONSTRAINT api_request_logs_id_not_null NOT NULL id,
	CONSTRAINT api_request_logs_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_api_request_logs_created_at ON public.api_request_logs USING btree (created_at);


-- public.app_version definition

-- Drop table

-- DROP TABLE public.app_version;

CREATE TABLE public.app_version (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	app_id varchar(25) NOT NULL,
	version_code int4 NOT NULL,
	last_functional_version_code int4 NOT NULL,
	download_url varchar(255) NOT NULL,
	release_date timestamptz DEFAULT now() NOT NULL,
	checksum_sha256 varchar(64) NULL,
	CONSTRAINT app_version_app_id_not_null NOT NULL app_id,
	CONSTRAINT app_version_download_url_not_null NOT NULL download_url,
	CONSTRAINT app_version_id_not_null NOT NULL id,
	CONSTRAINT app_version_last_functional_version_code_not_null NOT NULL last_functional_version_code,
	CONSTRAINT app_version_pkey PRIMARY KEY (id),
	CONSTRAINT app_version_release_date_not_null NOT NULL release_date,
	CONSTRAINT app_version_version_code_not_null NOT NULL version_code
);


-- public.app_version_merchant definition

-- Drop table

-- DROP TABLE public.app_version_merchant;

CREATE TABLE public.app_version_merchant (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	version_code int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	app_id varchar(25) NOT NULL,
	CONSTRAINT app_version_merchant_app_id_not_null NOT NULL app_id,
	CONSTRAINT app_version_merchant_id_not_null NOT NULL id,
	CONSTRAINT app_version_merchant_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT app_version_merchant_pkey PRIMARY KEY (id),
	CONSTRAINT app_version_merchant_version_code_not_null NOT NULL version_code
);


-- public.assistant_entity_aliases definition

-- Drop table

-- DROP TABLE public.assistant_entity_aliases;

CREATE TABLE public.assistant_entity_aliases (
	id bigserial NOT NULL,
	merchant_id varchar(64) NOT NULL,
	entity_type varchar(32) NOT NULL,
	entity_id varchar(64) NOT NULL,
	alias varchar(120) NOT NULL,
	"source" varchar(16) DEFAULT 'learned'::character varying NOT NULL,
	status varchar(16) DEFAULT 'candidate'::character varying NOT NULL,
	occurrences int4 DEFAULT 0 NOT NULL,
	distinct_users int4 DEFAULT 0 NOT NULL,
	requires_review bool DEFAULT false NOT NULL,
	review_reason varchar(32) NULL,
	first_seen_at timestamptz NULL,
	last_seen_at timestamptz NULL,
	promoted_at timestamptz NULL,
	reviewed_at timestamptz NULL,
	reviewed_by varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT assistant_aliases_source_check CHECK (((source)::text = ANY ((ARRAY['manual'::character varying, 'learned'::character varying])::text[]))),
	CONSTRAINT assistant_aliases_status_check CHECK (((status)::text = ANY ((ARRAY['candidate'::character varying, 'active'::character varying, 'validated'::character varying, 'rejected'::character varying])::text[]))),
	CONSTRAINT assistant_entity_aliases_alias_not_null NOT NULL alias,
	CONSTRAINT assistant_entity_aliases_created_at_not_null NOT NULL created_at,
	CONSTRAINT assistant_entity_aliases_distinct_users_not_null NOT NULL distinct_users,
	CONSTRAINT assistant_entity_aliases_entity_id_not_null NOT NULL entity_id,
	CONSTRAINT assistant_entity_aliases_entity_type_not_null NOT NULL entity_type,
	CONSTRAINT assistant_entity_aliases_id_not_null NOT NULL id,
	CONSTRAINT assistant_entity_aliases_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT assistant_entity_aliases_occurrences_not_null NOT NULL occurrences,
	CONSTRAINT assistant_entity_aliases_pkey PRIMARY KEY (id),
	CONSTRAINT assistant_entity_aliases_requires_review_not_null NOT NULL requires_review,
	CONSTRAINT assistant_entity_aliases_source_not_null NOT NULL source,
	CONSTRAINT assistant_entity_aliases_status_not_null NOT NULL status,
	CONSTRAINT assistant_entity_aliases_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX assistant_aliases_merchant_status ON public.assistant_entity_aliases USING btree (merchant_id, status);
CREATE UNIQUE INDEX assistant_aliases_unique ON public.assistant_entity_aliases USING btree (merchant_id, entity_type, alias, entity_id);


-- public.assistant_intents definition

-- Drop table

-- DROP TABLE public.assistant_intents;

CREATE TABLE public.assistant_intents (
	intent_key varchar(96) NOT NULL,
	"label" varchar(120) NOT NULL,
	description text NULL,
	kind varchar(16) NOT NULL,
	"action" varchar(64) NOT NULL,
	params jsonb DEFAULT '{}'::jsonb NOT NULL,
	slots jsonb DEFAULT '[]'::jsonb NOT NULL,
	"permission" varchar(64) NULL,
	"module" varchar(32) NULL,
	confirm bool DEFAULT false NOT NULL,
	"sensitive" bool DEFAULT false NOT NULL,
	surfaces _text DEFAULT ARRAY['backoffice'::text] NOT NULL,
	examples jsonb DEFAULT '[]'::jsonb NOT NULL,
	priority int4 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT assistant_intents_action_not_null NOT NULL action,
	CONSTRAINT assistant_intents_confirm_not_null NOT NULL confirm,
	CONSTRAINT assistant_intents_created_at_not_null NOT NULL created_at,
	CONSTRAINT assistant_intents_enabled_not_null NOT NULL enabled,
	CONSTRAINT assistant_intents_examples_not_null NOT NULL examples,
	CONSTRAINT assistant_intents_intent_key_not_null NOT NULL intent_key,
	CONSTRAINT assistant_intents_kind_check CHECK (((kind)::text = ANY ((ARRAY['action'::character varying, 'navigate'::character varying, 'info'::character varying, 'system'::character varying])::text[]))),
	CONSTRAINT assistant_intents_kind_not_null NOT NULL kind,
	CONSTRAINT assistant_intents_label_not_null NOT NULL label,
	CONSTRAINT assistant_intents_params_not_null NOT NULL params,
	CONSTRAINT assistant_intents_pkey PRIMARY KEY (intent_key),
	CONSTRAINT assistant_intents_priority_not_null NOT NULL priority,
	CONSTRAINT assistant_intents_sensitive_not_null NOT NULL sensitive,
	CONSTRAINT assistant_intents_slots_not_null NOT NULL slots,
	CONSTRAINT assistant_intents_surfaces_not_null NOT NULL surfaces,
	CONSTRAINT assistant_intents_updated_at_not_null NOT NULL updated_at
);


-- public.assistant_learning_signals definition

-- Drop table

-- DROP TABLE public.assistant_learning_signals;

CREATE TABLE public.assistant_learning_signals (
	id bigserial NOT NULL,
	target_type varchar(8) NOT NULL,
	target_id int8 NOT NULL,
	kind varchar(16) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	event_id uuid NOT NULL,
	observed_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT assistant_learning_signals_event_id_not_null NOT NULL event_id,
	CONSTRAINT assistant_learning_signals_id_not_null NOT NULL id,
	CONSTRAINT assistant_learning_signals_kind_not_null NOT NULL kind,
	CONSTRAINT assistant_learning_signals_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT assistant_learning_signals_observed_at_not_null NOT NULL observed_at,
	CONSTRAINT assistant_learning_signals_pkey PRIMARY KEY (id),
	CONSTRAINT assistant_learning_signals_target_id_not_null NOT NULL target_id,
	CONSTRAINT assistant_learning_signals_target_type_not_null NOT NULL target_type,
	CONSTRAINT assistant_learning_signals_user_id_not_null NOT NULL user_id,
	CONSTRAINT assistant_signals_kind_check CHECK (((kind)::text = ANY ((ARRAY['learned'::character varying, 'matched'::character varying, 'negative'::character varying])::text[]))),
	CONSTRAINT assistant_signals_target_check CHECK (((target_type)::text = ANY ((ARRAY['term'::character varying, 'alias'::character varying])::text[])))
);
CREATE INDEX assistant_signals_observed ON public.assistant_learning_signals USING btree (observed_at);
CREATE INDEX assistant_signals_target ON public.assistant_learning_signals USING btree (target_type, target_id, observed_at);
CREATE UNIQUE INDEX assistant_signals_unique ON public.assistant_learning_signals USING btree (event_id, target_type, target_id, kind);


-- public.assistant_lexicon definition

-- Drop table

-- DROP TABLE public.assistant_lexicon;

CREATE TABLE public.assistant_lexicon (
	id bigserial NOT NULL,
	kind varchar(16) NOT NULL,
	group_key varchar(32) DEFAULT ''::character varying NOT NULL,
	"text" varchar(64) NOT NULL,
	"source" varchar(16) DEFAULT 'manual'::character varying NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT assistant_lexicon_created_at_not_null NOT NULL created_at,
	CONSTRAINT assistant_lexicon_group_key_not_null NOT NULL group_key,
	CONSTRAINT assistant_lexicon_id_not_null NOT NULL id,
	CONSTRAINT assistant_lexicon_kind_check CHECK (((kind)::text = ANY ((ARRAY['stopword'::character varying, 'hint'::character varying, 'blacklist'::character varying])::text[]))),
	CONSTRAINT assistant_lexicon_kind_not_null NOT NULL kind,
	CONSTRAINT assistant_lexicon_pkey PRIMARY KEY (id),
	CONSTRAINT assistant_lexicon_source_check CHECK (((source)::text = ANY ((ARRAY['seed'::character varying, 'manual'::character varying])::text[]))),
	CONSTRAINT assistant_lexicon_source_not_null NOT NULL source,
	CONSTRAINT assistant_lexicon_text_not_null NOT NULL text,
	CONSTRAINT assistant_lexicon_updated_at_not_null NOT NULL updated_at
);
CREATE UNIQUE INDEX assistant_lexicon_unique ON public.assistant_lexicon USING btree (kind, group_key, text);


-- public.assistant_sessions definition

-- Drop table

-- DROP TABLE public.assistant_sessions;

CREATE TABLE public.assistant_sessions (
	id uuid NOT NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	role_key varchar(64) NULL,
	surface varchar(16) NOT NULL,
	origin_path varchar(255) NULL,
	device varchar(16) NULL,
	platform varchar(32) NULL,
	app_version varchar(32) NULL,
	model_version varchar(64) NULL,
	started_at timestamptz NOT NULL,
	last_event_at timestamptz NULL,
	ended_at timestamptz NULL,
	duration_ms int4 NULL,
	events_count int4 DEFAULT 0 NOT NULL,
	queries int4 DEFAULT 0 NOT NULL,
	voice_queries int4 DEFAULT 0 NOT NULL,
	understood int4 DEFAULT 0 NOT NULL,
	ambiguous int4 DEFAULT 0 NOT NULL,
	fallbacks int4 DEFAULT 0 NOT NULL,
	chips_clicked int4 DEFAULT 0 NOT NULL,
	actions_succeeded int4 DEFAULT 0 NOT NULL,
	actions_failed int4 DEFAULT 0 NOT NULL,
	time_to_action_ms int4 NULL,
	outcome varchar(16) NULL,
	offline_seen bool DEFAULT false NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT assistant_sessions_actions_failed_not_null NOT NULL actions_failed,
	CONSTRAINT assistant_sessions_actions_succeeded_not_null NOT NULL actions_succeeded,
	CONSTRAINT assistant_sessions_ambiguous_not_null NOT NULL ambiguous,
	CONSTRAINT assistant_sessions_chips_clicked_not_null NOT NULL chips_clicked,
	CONSTRAINT assistant_sessions_created_at_not_null NOT NULL created_at,
	CONSTRAINT assistant_sessions_events_count_not_null NOT NULL events_count,
	CONSTRAINT assistant_sessions_fallbacks_not_null NOT NULL fallbacks,
	CONSTRAINT assistant_sessions_id_not_null NOT NULL id,
	CONSTRAINT assistant_sessions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT assistant_sessions_offline_seen_not_null NOT NULL offline_seen,
	CONSTRAINT assistant_sessions_pkey PRIMARY KEY (id),
	CONSTRAINT assistant_sessions_queries_not_null NOT NULL queries,
	CONSTRAINT assistant_sessions_started_at_not_null NOT NULL started_at,
	CONSTRAINT assistant_sessions_surface_check CHECK (((surface)::text = ANY ((ARRAY['backoffice'::character varying, 'pos'::character varying, 'kiosk'::character varying])::text[]))),
	CONSTRAINT assistant_sessions_surface_not_null NOT NULL surface,
	CONSTRAINT assistant_sessions_understood_not_null NOT NULL understood,
	CONSTRAINT assistant_sessions_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT assistant_sessions_user_id_not_null NOT NULL user_id,
	CONSTRAINT assistant_sessions_voice_queries_not_null NOT NULL voice_queries
);
CREATE INDEX assistant_sessions_merchant_started ON public.assistant_sessions USING btree (merchant_id, started_at);
CREATE INDEX assistant_sessions_started ON public.assistant_sessions USING btree (started_at);
CREATE INDEX assistant_sessions_user ON public.assistant_sessions USING btree (user_id, started_at);


-- public.attestations definition

-- Drop table

-- DROP TABLE public.attestations;

CREATE TABLE public.attestations (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	software varchar(64) NOT NULL,
	"version" varchar(32) NOT NULL,
	major_root varchar(16) NOT NULL,
	"content" jsonb NOT NULL,
	signer_name varchar(255) NOT NULL,
	signed_by_user_id varchar(64) NOT NULL,
	signed_at timestamptz NOT NULL,
	filename varchar(255) NOT NULL,
	r2_key varchar(512) NOT NULL,
	sha256 bpchar(64) NOT NULL,
	size_bytes int8 NOT NULL,
	generated_at timestamptz NOT NULL,
	CONSTRAINT attestations_content_not_null NOT NULL content,
	CONSTRAINT attestations_filename_not_null NOT NULL filename,
	CONSTRAINT attestations_generated_at_not_null NOT NULL generated_at,
	CONSTRAINT attestations_id_not_null NOT NULL id,
	CONSTRAINT attestations_major_root_not_null NOT NULL major_root,
	CONSTRAINT attestations_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT attestations_pkey PRIMARY KEY (id),
	CONSTRAINT attestations_r2_key_not_null NOT NULL r2_key,
	CONSTRAINT attestations_sha256_not_null NOT NULL sha256,
	CONSTRAINT attestations_signed_at_not_null NOT NULL signed_at,
	CONSTRAINT attestations_signed_by_user_id_not_null NOT NULL signed_by_user_id,
	CONSTRAINT attestations_signer_name_not_null NOT NULL signer_name,
	CONSTRAINT attestations_size_bytes_not_null NOT NULL size_bytes,
	CONSTRAINT attestations_software_not_null NOT NULL software,
	CONSTRAINT attestations_version_not_null NOT NULL version
);
CREATE INDEX idx_attestations_merchant ON public.attestations USING btree (merchant_id, generated_at DESC, id DESC);


-- public.audit_logs definition

-- Drop table

-- DROP TABLE public.audit_logs;

CREATE TABLE public.audit_logs (
	id varchar(64) NOT NULL,
	user_id varchar(64) NULL,
	merchant_id varchar(64) NULL,
	"action" varchar(50) NULL,
	resource_type varchar(50) NULL,
	resource_id varchar(64) NULL,
	old_values jsonb NULL,
	new_values jsonb NULL,
	previous_hash varchar(64) NULL,
	hash varchar(64) NOT NULL,
	created_at timestamptz DEFAULT now() NULL,
	hash_version int2 DEFAULT 1 NOT NULL,
	signature text NULL,
	CONSTRAINT audit_logs_hash_not_null NOT NULL hash,
	CONSTRAINT audit_logs_hash_version_not_null NOT NULL hash_version,
	CONSTRAINT audit_logs_id_not_null NOT NULL id,
	CONSTRAINT audit_logs_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_audit_logs_fiscal_chain_head ON public.audit_logs USING btree (merchant_id, created_at DESC, id DESC);


-- public.availabilities definition

-- Drop table

-- DROP TABLE public.availabilities;

CREATE TABLE public.availabilities (
	availability_id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	availability_name varchar(50) NOT NULL,
	unavailable_message varchar(50) NOT NULL,
	available bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	update_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT availabilities_availability_id_not_null NOT NULL availability_id,
	CONSTRAINT availabilities_availability_name_not_null NOT NULL availability_name,
	CONSTRAINT availabilities_available_not_null NOT NULL available,
	CONSTRAINT availabilities_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT availabilities_enabled_not_null NOT NULL enabled,
	CONSTRAINT availabilities_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT availabilities_pkey PRIMARY KEY (availability_id),
	CONSTRAINT availabilities_unavailable_message_not_null NOT NULL unavailable_message,
	CONSTRAINT availabilities_update_date_not_null NOT NULL update_date
);


-- public.availabilities_products definition

-- Drop table

-- DROP TABLE public.availabilities_products;

CREATE TABLE public.availabilities_products (
	availability_product_id varchar(50) NOT NULL,
	availability_id varchar(50) NOT NULL,
	product_id int4 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	update_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT availabilities_products_availability_id_not_null NOT NULL availability_id,
	CONSTRAINT availabilities_products_availability_product_id_not_null NOT NULL availability_product_id,
	CONSTRAINT availabilities_products_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT availabilities_products_enabled_not_null NOT NULL enabled,
	CONSTRAINT availabilities_products_pkey PRIMARY KEY (availability_product_id),
	CONSTRAINT availabilities_products_product_id_not_null NOT NULL product_id,
	CONSTRAINT availabilities_products_update_date_not_null NOT NULL update_date
);


-- public.availabilities_schedules definition

-- Drop table

-- DROP TABLE public.availabilities_schedules;

CREATE TABLE public.availabilities_schedules (
	schedule_id varchar(50) NOT NULL,
	availability_id varchar(50) NOT NULL,
	day_of_week int4 NOT NULL,
	available_from time NOT NULL,
	available_to time NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	update_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT availabilities_schedules_availability_id_not_null NOT NULL availability_id,
	CONSTRAINT availabilities_schedules_available_from_not_null NOT NULL available_from,
	CONSTRAINT availabilities_schedules_available_to_not_null NOT NULL available_to,
	CONSTRAINT availabilities_schedules_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT availabilities_schedules_day_of_week_not_null NOT NULL day_of_week,
	CONSTRAINT availabilities_schedules_enabled_not_null NOT NULL enabled,
	CONSTRAINT availabilities_schedules_pkey PRIMARY KEY (schedule_id),
	CONSTRAINT availabilities_schedules_schedule_id_not_null NOT NULL schedule_id,
	CONSTRAINT availabilities_schedules_update_date_not_null NOT NULL update_date
);


-- public.available_languages definition

-- Drop table

-- DROP TABLE public.available_languages;

CREATE TABLE public.available_languages (
	code varchar(5) NOT NULL,
	"name" text NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT available_languages_code_not_null NOT NULL code,
	CONSTRAINT available_languages_enabled_not_null NOT NULL enabled,
	CONSTRAINT available_languages_name_not_null NOT NULL name,
	CONSTRAINT available_languages_pkey PRIMARY KEY (code)
);


-- public.average_delivery_time definition

-- Drop table

-- DROP TABLE public.average_delivery_time;

CREATE TABLE public.average_delivery_time (
	merchant_id varchar(64) NOT NULL,
	delivery_time_seconds int4 NOT NULL,
	created_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	updated_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	CONSTRAINT average_delivery_time_created_at_not_null NOT NULL created_at,
	CONSTRAINT average_delivery_time_delivery_time_seconds_not_null NOT NULL delivery_time_seconds,
	CONSTRAINT average_delivery_time_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT average_delivery_time_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT average_delivery_time_updated_at_not_null NOT NULL updated_at
);


-- public.average_distribution_time definition

-- Drop table

-- DROP TABLE public.average_distribution_time;

CREATE TABLE public.average_distribution_time (
	merchant_id varchar(64) NOT NULL,
	distribution_time int4 NOT NULL,
	CONSTRAINT average_distribution_time_distribution_time_not_null NOT NULL distribution_time,
	CONSTRAINT average_distribution_time_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT average_distribution_time_pkey PRIMARY KEY (merchant_id)
);


-- public.average_distribution_time_by_category definition

-- Drop table

-- DROP TABLE public.average_distribution_time_by_category;

CREATE TABLE public.average_distribution_time_by_category (
	merchant_id varchar(64) NOT NULL,
	category varchar(11) NOT NULL,
	distribution_time int4 NOT NULL,
	CONSTRAINT average_distribution_time_by_categor_distribution_time_not_null NOT NULL distribution_time,
	CONSTRAINT average_distribution_time_by_category_category_not_null NOT NULL category,
	CONSTRAINT average_distribution_time_by_category_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT average_distribution_time_by_category_pkey PRIMARY KEY (merchant_id)
);


-- public.average_distribution_time_history definition

-- Drop table

-- DROP TABLE public.average_distribution_time_history;

CREATE TABLE public.average_distribution_time_history (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	category varchar(30) NOT NULL,
	distribution_time int4 NOT NULL,
	calculation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT average_distribution_time_history_calculation_date_not_null NOT NULL calculation_date,
	CONSTRAINT average_distribution_time_history_category_not_null NOT NULL category,
	CONSTRAINT average_distribution_time_history_distribution_time_not_null NOT NULL distribution_time,
	CONSTRAINT average_distribution_time_history_id_not_null NOT NULL id,
	CONSTRAINT average_distribution_time_history_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT average_distribution_time_history_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX uq_average_distribution_time_history_merchant_id ON public.average_distribution_time_history USING btree (merchant_id, category, calculation_date);


-- public.barcodes definition

-- Drop table

-- DROP TABLE public.barcodes;

CREATE TABLE public.barcodes (
	barcode varchar(25) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	component_id int4 NOT NULL,
	quantity int4 DEFAULT 0 NOT NULL,
	uom int4 DEFAULT 0 NOT NULL,
	last_scan timestamptz DEFAULT now() NOT NULL,
	price float4 DEFAULT 0 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT barcodes_barcode_not_null NOT NULL barcode,
	CONSTRAINT barcodes_component_id_not_null NOT NULL component_id,
	CONSTRAINT barcodes_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT barcodes_last_scan_not_null NOT NULL last_scan,
	CONSTRAINT barcodes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT barcodes_pkey PRIMARY KEY (merchant_id, barcode),
	CONSTRAINT barcodes_price_not_null NOT NULL price,
	CONSTRAINT barcodes_quantity_not_null NOT NULL quantity,
	CONSTRAINT barcodes_uom_not_null NOT NULL uom
);
CREATE INDEX idx_barcodes_merchant_id ON public.barcodes USING btree (merchant_id, barcode);


-- public.booked_location definition

-- Drop table

-- DROP TABLE public.booked_location;

CREATE TABLE public.booked_location (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	booking_id int4 NOT NULL,
	location_id int4 NOT NULL,
	CONSTRAINT booked_location_booking_id_not_null NOT NULL booking_id,
	CONSTRAINT booked_location_id_not_null NOT NULL id,
	CONSTRAINT booked_location_location_id_not_null NOT NULL location_id,
	CONSTRAINT booked_location_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX uq_booked_location_uq_booked_location ON public.booked_location USING btree (booking_id, location_id);


-- public.booking_duration_rules definition

-- Drop table

-- DROP TABLE public.booking_duration_rules;

CREATE TABLE public.booking_duration_rules (
	rule_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	min_party_size int4 NOT NULL,
	max_party_size int4 NOT NULL,
	duration_minutes int4 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT booking_duration_rules_created_at_not_null NOT NULL created_at,
	CONSTRAINT booking_duration_rules_duration_minutes_not_null NOT NULL duration_minutes,
	CONSTRAINT booking_duration_rules_enabled_not_null NOT NULL enabled,
	CONSTRAINT booking_duration_rules_max_party_size_not_null NOT NULL max_party_size,
	CONSTRAINT booking_duration_rules_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT booking_duration_rules_min_party_size_not_null NOT NULL min_party_size,
	CONSTRAINT booking_duration_rules_pkey PRIMARY KEY (rule_id),
	CONSTRAINT booking_duration_rules_rule_id_not_null NOT NULL rule_id,
	CONSTRAINT booking_duration_rules_updated_at_not_null NOT NULL updated_at
);


-- public.booking_events definition

-- Drop table

-- DROP TABLE public.booking_events;

CREATE TABLE public.booking_events (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	booking_id int4 NULL,
	waitlist_id varchar(64) NULL,
	event_type varchar(64) NOT NULL,
	"source" varchar(64) NULL,
	actor varchar(64) NULL,
	metadata jsonb NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT booking_events_created_at_not_null NOT NULL created_at,
	CONSTRAINT booking_events_event_type_not_null NOT NULL event_type,
	CONSTRAINT booking_events_id_not_null NOT NULL id,
	CONSTRAINT booking_events_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT booking_events_pkey PRIMARY KEY (id)
);


-- public.booking_waitlist definition

-- Drop table

-- DROP TABLE public.booking_waitlist;

CREATE TABLE public.booking_waitlist (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id varchar(64) NULL,
	party_size int4 DEFAULT 1 NOT NULL,
	customer_name varchar(255) NOT NULL,
	customer_phone varchar(50) NOT NULL,
	notes text NULL,
	status public."booking_waitlist_status_enum" DEFAULT 'waiting'::booking_waitlist_status_enum NOT NULL,
	notified_at timestamptz NULL,
	expires_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT booking_waitlist_created_at_not_null NOT NULL created_at,
	CONSTRAINT booking_waitlist_customer_name_not_null NOT NULL customer_name,
	CONSTRAINT booking_waitlist_customer_phone_not_null NOT NULL customer_phone,
	CONSTRAINT booking_waitlist_id_not_null NOT NULL id,
	CONSTRAINT booking_waitlist_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT booking_waitlist_party_size_not_null NOT NULL party_size,
	CONSTRAINT booking_waitlist_pkey PRIMARY KEY (id),
	CONSTRAINT booking_waitlist_status_not_null NOT NULL status,
	CONSTRAINT booking_waitlist_updated_at_not_null NOT NULL updated_at
);


-- public.bookings definition

-- Drop table

-- DROP TABLE public.bookings;

CREATE TABLE public.bookings (
	booking_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	booking_number varchar(6) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	order_id int4 NULL,
	party_size int4 NOT NULL,
	customer_id int4 NOT NULL,
	"comment" varchar(255) NULL,
	booking_date_from timestamptz NOT NULL,
	booking_date_to timestamptz NOT NULL,
	booking_duration int4 NOT NULL,
	created_by varchar(20) NOT NULL,
	updated_by varchar(30) NULL,
	status varchar(20) NOT NULL,
	"source" varchar(16) DEFAULT 'staff'::character varying NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	last_update_date timestamptz NULL,
	sequence_number int4 DEFAULT 0 NOT NULL,
	deletion_date timestamptz NULL,
	reminder_sent_at timestamptz NULL,
	deletion_reason_id int4 NULL,
	deletion_reason_desc text NULL,
	cancelled_by varchar(64) NULL,
	CONSTRAINT bookings_booking_date_from_not_null NOT NULL booking_date_from,
	CONSTRAINT bookings_booking_date_to_not_null NOT NULL booking_date_to,
	CONSTRAINT bookings_booking_duration_not_null NOT NULL booking_duration,
	CONSTRAINT bookings_booking_id_not_null NOT NULL booking_id,
	CONSTRAINT bookings_booking_number_not_null NOT NULL booking_number,
	CONSTRAINT bookings_created_by_not_null NOT NULL created_by,
	CONSTRAINT bookings_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT bookings_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT bookings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT bookings_party_size_not_null NOT NULL party_size,
	CONSTRAINT bookings_pkey PRIMARY KEY (booking_id),
	CONSTRAINT bookings_sequence_number_not_null NOT NULL sequence_number,
	CONSTRAINT bookings_source_not_null NOT NULL source,
	CONSTRAINT bookings_status_not_null NOT NULL status
);
CREATE UNIQUE INDEX uq_bookings_uq_bookings_merchant_number ON public.bookings USING btree (merchant_id, booking_number);


-- public.bookings_settings definition

-- Drop table

-- DROP TABLE public.bookings_settings;

CREATE TABLE public.bookings_settings (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	code varchar(30) NOT NULL,
	default_booking_duration int4 DEFAULT 90 NOT NULL,
	auto_accept_reserve_bookings bool DEFAULT true NOT NULL,
	reserve_maximum_party_size int4 DEFAULT 8 NOT NULL,
	reserve_minimum_party_size int4 NULL,
	first_booking_offset_minutes int4 DEFAULT 0 NOT NULL,
	last_booking_offset_minutes int4 DEFAULT 60 NOT NULL,
	overbooking_percent int4 NULL,
	max_booking_horizon_days int4 NULL,
	min_booking_notice_minutes int4 NULL,
	cancel_booking_limit_offset_hours int4 DEFAULT 48 NOT NULL,
	sms_enabled bool DEFAULT false NOT NULL,
	waitlist_enabled bool DEFAULT false NOT NULL,
	waitlist_max_size int4 DEFAULT 0 NOT NULL,
	waitlist_slot_expiry_minutes int4 DEFAULT 15 NOT NULL,
	pending_expiration_hours int4 DEFAULT 24 NOT NULL,
	slot_interval_minutes int4 DEFAULT 15 NOT NULL,
	cancelable_by_customer bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz NULL,
	CONSTRAINT bookings_settings_auto_accept_reserve_bookings_not_null NOT NULL auto_accept_reserve_bookings,
	CONSTRAINT bookings_settings_cancel_booking_limit_offset_hours_not_null NOT NULL cancel_booking_limit_offset_hours,
	CONSTRAINT bookings_settings_cancelable_by_customer_not_null NOT NULL cancelable_by_customer,
	CONSTRAINT bookings_settings_code_not_null NOT NULL code,
	CONSTRAINT bookings_settings_default_booking_duration_not_null NOT NULL default_booking_duration,
	CONSTRAINT bookings_settings_enabled_not_null NOT NULL enabled,
	CONSTRAINT bookings_settings_first_booking_offset_minutes_not_null NOT NULL first_booking_offset_minutes,
	CONSTRAINT bookings_settings_id_not_null NOT NULL id,
	CONSTRAINT bookings_settings_last_booking_offset_minutes_not_null NOT NULL last_booking_offset_minutes,
	CONSTRAINT bookings_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT bookings_settings_pending_expiration_hours_not_null NOT NULL pending_expiration_hours,
	CONSTRAINT bookings_settings_pkey PRIMARY KEY (id),
	CONSTRAINT bookings_settings_reserve_maximum_party_size_not_null NOT NULL reserve_maximum_party_size,
	CONSTRAINT bookings_settings_slot_interval_minutes_not_null NOT NULL slot_interval_minutes,
	CONSTRAINT bookings_settings_sms_enabled_not_null NOT NULL sms_enabled,
	CONSTRAINT bookings_settings_waitlist_enabled_not_null NOT NULL waitlist_enabled,
	CONSTRAINT bookings_settings_waitlist_max_size_not_null NOT NULL waitlist_max_size,
	CONSTRAINT bookings_settings_waitlist_slot_expiry_minutes_not_null NOT NULL waitlist_slot_expiry_minutes
);


-- public.broadcast_list definition

-- Drop table

-- DROP TABLE public.broadcast_list;

CREATE TABLE public.broadcast_list (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	contact varchar(255) NOT NULL,
	create_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT broadcast_list_contact_not_null NOT NULL contact,
	CONSTRAINT broadcast_list_create_date_not_null NOT NULL create_date,
	CONSTRAINT broadcast_list_id_not_null NOT NULL id,
	CONSTRAINT broadcast_list_pkey PRIMARY KEY (id)
);


-- public.calendar definition

-- Drop table

-- DROP TABLE public.calendar;

CREATE TABLE public.calendar (
	"date" timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT calendar_date_not_null NOT NULL date,
	CONSTRAINT calendar_pkey PRIMARY KEY (date)
);


-- public.cash_desks definition

-- Drop table

-- DROP TABLE public.cash_desks;

CREATE TABLE public.cash_desks (
	cash_desk_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(50) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT cash_desks_cash_desk_id_not_null NOT NULL cash_desk_id,
	CONSTRAINT cash_desks_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT cash_desks_enabled_not_null NOT NULL enabled,
	CONSTRAINT cash_desks_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cash_desks_name_not_null NOT NULL name,
	CONSTRAINT cash_desks_pkey PRIMARY KEY (cash_desk_id)
);


-- public.cash_funds definition

-- Drop table

-- DROP TABLE public.cash_funds;

CREATE TABLE public.cash_funds (
	cash_fund_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	cash_register_id int4 NOT NULL,
	sub_cash_register_id int4 NULL,
	user_id varchar(64) NOT NULL,
	initial_amount int4 DEFAULT 0 NOT NULL,
	expected_amount int4 DEFAULT 0 NOT NULL,
	actual_amount int4 NULL,
	opened bool DEFAULT true NOT NULL,
	closed bool DEFAULT false NOT NULL,
	start_date timestamptz DEFAULT now() NOT NULL,
	end_date timestamptz NULL,
	closed_by int4 NULL,
	closure_comment varchar(255) NULL,
	last_assignment_reason varchar(50) NULL,
	CONSTRAINT cash_funds_cash_fund_id_not_null NOT NULL cash_fund_id,
	CONSTRAINT cash_funds_cash_register_id_not_null NOT NULL cash_register_id,
	CONSTRAINT cash_funds_closed_not_null NOT NULL closed,
	CONSTRAINT cash_funds_expected_amount_not_null NOT NULL expected_amount,
	CONSTRAINT cash_funds_initial_amount_not_null NOT NULL initial_amount,
	CONSTRAINT cash_funds_opened_not_null NOT NULL opened,
	CONSTRAINT cash_funds_pkey PRIMARY KEY (cash_fund_id),
	CONSTRAINT cash_funds_start_date_not_null NOT NULL start_date,
	CONSTRAINT cash_funds_user_id_not_null NOT NULL user_id
);


-- public.cash_registers definition

-- Drop table

-- DROP TABLE public.cash_registers;

CREATE TABLE public.cash_registers (
	cash_register_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	cash_desk_id int4 NOT NULL,
	device_id varchar(50) NOT NULL,
	user_id varchar(64) NOT NULL,
	cash_fund int4 NOT NULL,
	final_cash_fund int4 DEFAULT 0 NULL,
	start_date timestamptz NOT NULL,
	end_date timestamptz NULL,
	closed bool DEFAULT false NOT NULL,
	enclosed bool DEFAULT false NOT NULL,
	closure_comment varchar(255) NOT NULL,
	closed_by varchar(64) NULL,
	hash varchar(64) NULL,
	signature text NULL,
	previous_hash varchar(64) NULL,
	closing_mode varchar(10) NULL,
	hash_version int2 DEFAULT 1 NOT NULL,
	CONSTRAINT cash_registers_cash_desk_id_not_null NOT NULL cash_desk_id,
	CONSTRAINT cash_registers_cash_fund_not_null NOT NULL cash_fund,
	CONSTRAINT cash_registers_cash_register_id_not_null NOT NULL cash_register_id,
	CONSTRAINT cash_registers_closed_not_null NOT NULL closed,
	CONSTRAINT cash_registers_closure_comment_not_null NOT NULL closure_comment,
	CONSTRAINT cash_registers_device_id_not_null NOT NULL device_id,
	CONSTRAINT cash_registers_enclosed_not_null NOT NULL enclosed,
	CONSTRAINT cash_registers_hash_version_not_null NOT NULL hash_version,
	CONSTRAINT cash_registers_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cash_registers_pkey PRIMARY KEY (cash_register_id),
	CONSTRAINT cash_registers_start_date_not_null NOT NULL start_date,
	CONSTRAINT cash_registers_user_id_not_null NOT NULL user_id,
	CONSTRAINT chk_cash_registers_closing_mode CHECK (((closing_mode IS NULL) OR ((closing_mode)::text = ANY ((ARRAY['MANUAL'::character varying, 'AUTO'::character varying])::text[]))))
);
CREATE INDEX idx_cash_registers_fiscal_chain_head ON public.cash_registers USING btree (merchant_id, end_date DESC) WHERE (hash IS NOT NULL);


-- public.cash_registers_custom_items definition

-- Drop table

-- DROP TABLE public.cash_registers_custom_items;

CREATE TABLE public.cash_registers_custom_items (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	"label" varchar(25) NOT NULL,
	amount int4 NOT NULL,
	merchant_id varchar(64) NULL,
	created_by varchar(64) NULL,
	enabled bool DEFAULT true NOT NULL,
	cash_register_id int4 NOT NULL,
	CONSTRAINT cash_registers_custom_items_amount_not_null NOT NULL amount,
	CONSTRAINT cash_registers_custom_items_cash_register_id_not_null NOT NULL cash_register_id,
	CONSTRAINT cash_registers_custom_items_enabled_not_null NOT NULL enabled,
	CONSTRAINT cash_registers_custom_items_id_not_null NOT NULL id,
	CONSTRAINT cash_registers_custom_items_label_not_null NOT NULL label,
	CONSTRAINT cash_registers_custom_items_pkey PRIMARY KEY (id)
);


-- public.cash_registers_items definition

-- Drop table

-- DROP TABLE public.cash_registers_items;

CREATE TABLE public.cash_registers_items (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	cash_register_id int4 NOT NULL,
	mop varchar(10) NOT NULL,
	amount int4 NOT NULL,
	CONSTRAINT cash_registers_items_amount_not_null NOT NULL amount,
	CONSTRAINT cash_registers_items_cash_register_id_not_null NOT NULL cash_register_id,
	CONSTRAINT cash_registers_items_id_not_null NOT NULL id,
	CONSTRAINT cash_registers_items_mop_not_null NOT NULL mop,
	CONSTRAINT cash_registers_items_pkey PRIMARY KEY (id)
);


-- public.cash_reports definition

-- Drop table

-- DROP TABLE public.cash_reports;

CREATE TABLE public.cash_reports (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id varchar(64) NULL,
	merchant_id varchar(64) NOT NULL,
	cash_desk_id int4 NOT NULL,
	period_from timestamptz NULL,
	period_to timestamptz NOT NULL,
	creation_date timestamptz NOT NULL,
	CONSTRAINT cash_reports_cash_desk_id_not_null NOT NULL cash_desk_id,
	CONSTRAINT cash_reports_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT cash_reports_id_not_null NOT NULL id,
	CONSTRAINT cash_reports_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cash_reports_period_to_not_null NOT NULL period_to,
	CONSTRAINT cash_reports_pkey PRIMARY KEY (id)
);


-- public.category_discount definition

-- Drop table

-- DROP TABLE public.category_discount;

CREATE TABLE public.category_discount (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	categ_id int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	merchant_discount_id int4 NOT NULL,
	discount_desc text NOT NULL,
	discount_order_type int4 NULL,
	discount_value float8 NOT NULL,
	discount_unit varchar(20) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	valid_from timestamptz NULL,
	valid_to timestamptz NULL,
	available_from time NULL,
	available_to time NULL,
	coupon_code text NULL,
	min_order_value int4 NULL,
	min_order_unit varchar(20) NULL,
	max_discount_value int4 NULL,
	max_discount_unit varchar(20) NULL,
	discounted_qty int4 NULL,
	is_cumulative bool DEFAULT false NOT NULL,
	active bool NOT NULL,
	CONSTRAINT category_discount_active_not_null NOT NULL active,
	CONSTRAINT category_discount_categ_id_not_null NOT NULL categ_id,
	CONSTRAINT category_discount_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT category_discount_discount_desc_not_null NOT NULL discount_desc,
	CONSTRAINT category_discount_discount_unit_not_null NOT NULL discount_unit,
	CONSTRAINT category_discount_discount_value_not_null NOT NULL discount_value,
	CONSTRAINT category_discount_id_not_null NOT NULL id,
	CONSTRAINT category_discount_is_cumulative_not_null NOT NULL is_cumulative,
	CONSTRAINT category_discount_merchant_discount_id_not_null NOT NULL merchant_discount_id,
	CONSTRAINT category_discount_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT category_discount_pkey PRIMARY KEY (id)
);


-- public.cds_displays definition

-- Drop table

-- DROP TABLE public.cds_displays;

CREATE TABLE public.cds_displays (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(100) NOT NULL,
	location_id varchar(64) NULL,
	status varchar(20) DEFAULT 'active'::character varying NOT NULL,
	app_version varchar(20) NULL,
	hardware_model varchar(100) NULL,
	os_version varchar(50) NULL,
	device_id varchar(128) NULL,
	last_heartbeat_at timestamptz NULL,
	last_ip varchar(45) NULL,
	last_error text NULL,
	last_error_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz NULL,
	CONSTRAINT cds_displays_created_at_not_null NOT NULL created_at,
	CONSTRAINT cds_displays_id_not_null NOT NULL id,
	CONSTRAINT cds_displays_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cds_displays_name_not_null NOT NULL name,
	CONSTRAINT cds_displays_pkey PRIMARY KEY (id),
	CONSTRAINT cds_displays_status_check CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'active'::character varying, 'revoked'::character varying])::text[]))),
	CONSTRAINT cds_displays_status_not_null NOT NULL status
);
CREATE INDEX idx_cds_displays_device_id ON public.cds_displays USING btree (device_id) WHERE (device_id IS NOT NULL);
CREATE INDEX idx_cds_displays_merchant ON public.cds_displays USING btree (merchant_id);
CREATE INDEX idx_cds_displays_status ON public.cds_displays USING btree (merchant_id, status);


-- public.checkout_orderitems definition

-- Drop table

-- DROP TABLE public.checkout_orderitems;

CREATE TABLE public.checkout_orderitems (
	link_key varchar(255) NOT NULL,
	user_code varchar(255) NOT NULL,
	order_item_id int4 NOT NULL,
	quantity int4 NOT NULL,
	CONSTRAINT checkout_orderitems_link_key_not_null NOT NULL link_key,
	CONSTRAINT checkout_orderitems_order_item_id_not_null NOT NULL order_item_id,
	CONSTRAINT checkout_orderitems_pkey PRIMARY KEY (link_key, user_code, order_item_id),
	CONSTRAINT checkout_orderitems_quantity_not_null NOT NULL quantity,
	CONSTRAINT checkout_orderitems_user_code_not_null NOT NULL user_code
);


-- public.cleaning_executions definition

-- Drop table

-- DROP TABLE public.cleaning_executions;

CREATE TABLE public.cleaning_executions (
	id varchar(64) NOT NULL,
	session_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	surface_id varchar(64) NOT NULL,
	"comment" text NULL,
	photo_url text NULL,
	status varchar(32) DEFAULT 'done'::character varying NOT NULL,
	created_by varchar(64) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT cleaning_executions_created_at_not_null NOT NULL created_at,
	CONSTRAINT cleaning_executions_created_by_not_null NOT NULL created_by,
	CONSTRAINT cleaning_executions_enabled_not_null NOT NULL enabled,
	CONSTRAINT cleaning_executions_id_not_null NOT NULL id,
	CONSTRAINT cleaning_executions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cleaning_executions_pkey PRIMARY KEY (id),
	CONSTRAINT cleaning_executions_session_id_not_null NOT NULL session_id,
	CONSTRAINT cleaning_executions_status_not_null NOT NULL status,
	CONSTRAINT cleaning_executions_surface_id_not_null NOT NULL surface_id,
	CONSTRAINT cleaning_executions_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_cleaning_executions_idx_cleaning_executions_merchant_create ON public.cleaning_executions USING btree (merchant_id, created_at);
CREATE INDEX idx_cleaning_executions_idx_cleaning_executions_session_enabled ON public.cleaning_executions USING btree (session_id, enabled);
CREATE INDEX idx_cleaning_executions_idx_cleaning_executions_surface_enabled ON public.cleaning_executions USING btree (surface_id, enabled);


-- public.cleaning_sessions definition

-- Drop table

-- DROP TABLE public.cleaning_sessions;

CREATE TABLE public.cleaning_sessions (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	status varchar(32) DEFAULT 'done'::character varying NOT NULL,
	created_by varchar(64) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT cleaning_sessions_created_at_not_null NOT NULL created_at,
	CONSTRAINT cleaning_sessions_created_by_not_null NOT NULL created_by,
	CONSTRAINT cleaning_sessions_enabled_not_null NOT NULL enabled,
	CONSTRAINT cleaning_sessions_id_not_null NOT NULL id,
	CONSTRAINT cleaning_sessions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cleaning_sessions_pkey PRIMARY KEY (id),
	CONSTRAINT cleaning_sessions_status_not_null NOT NULL status,
	CONSTRAINT cleaning_sessions_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_cleaning_sessions_idx_cleaning_sessions_merchant_created ON public.cleaning_sessions USING btree (merchant_id, created_at);
CREATE INDEX idx_cleaning_sessions_idx_cleaning_sessions_merchant_enabled ON public.cleaning_sessions USING btree (merchant_id, enabled);


-- public.cleaning_surfaces definition

-- Drop table

-- DROP TABLE public.cleaning_surfaces;

CREATE TABLE public.cleaning_surfaces (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	zone_id varchar(64) NOT NULL,
	"name" varchar(255) NOT NULL,
	frequency_unit public."cleaning_surfaces_frequency_unit_enum" NOT NULL,
	frequency_count int4 DEFAULT 1 NOT NULL,
	active bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT cleaning_surfaces_active_not_null NOT NULL active,
	CONSTRAINT cleaning_surfaces_created_at_not_null NOT NULL created_at,
	CONSTRAINT cleaning_surfaces_enabled_not_null NOT NULL enabled,
	CONSTRAINT cleaning_surfaces_frequency_count_not_null NOT NULL frequency_count,
	CONSTRAINT cleaning_surfaces_frequency_unit_not_null NOT NULL frequency_unit,
	CONSTRAINT cleaning_surfaces_id_not_null NOT NULL id,
	CONSTRAINT cleaning_surfaces_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cleaning_surfaces_name_not_null NOT NULL name,
	CONSTRAINT cleaning_surfaces_pkey PRIMARY KEY (id),
	CONSTRAINT cleaning_surfaces_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT cleaning_surfaces_zone_id_not_null NOT NULL zone_id
);
CREATE INDEX idx_cleaning_surfaces_idx_cleaning_surfaces_merchant_enabled ON public.cleaning_surfaces USING btree (merchant_id, enabled);
CREATE INDEX idx_cleaning_surfaces_idx_cleaning_surfaces_merchant_zone ON public.cleaning_surfaces USING btree (merchant_id, zone_id);
CREATE INDEX idx_cleaning_surfaces_idx_cleaning_surfaces_zone_enabled ON public.cleaning_surfaces USING btree (zone_id, enabled);


-- public.cleaning_zones definition

-- Drop table

-- DROP TABLE public.cleaning_zones;

CREATE TABLE public.cleaning_zones (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT cleaning_zones_created_at_not_null NOT NULL created_at,
	CONSTRAINT cleaning_zones_enabled_not_null NOT NULL enabled,
	CONSTRAINT cleaning_zones_id_not_null NOT NULL id,
	CONSTRAINT cleaning_zones_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cleaning_zones_name_not_null NOT NULL name,
	CONSTRAINT cleaning_zones_pkey PRIMARY KEY (id),
	CONSTRAINT cleaning_zones_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_cleaning_zones_idx_cleaning_zones_merchant_enabled ON public.cleaning_zones USING btree (merchant_id, enabled);
CREATE INDEX idx_cleaning_zones_idx_cleaning_zones_merchant_name ON public.cleaning_zones USING btree (merchant_id, name);


-- public.commission_invoices definition

-- Drop table

-- DROP TABLE public.commission_invoices;

CREATE TABLE public.commission_invoices (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	"number" varchar(32) NOT NULL,
	series varchar(16) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	period_month date NOT NULL,
	amount_ttc int8 NOT NULL,
	amount_ht int8 NOT NULL,
	amount_vat int8 NOT NULL,
	payout_count int4 NOT NULL,
	period_start timestamptz NOT NULL,
	period_end timestamptz NOT NULL,
	issued_at timestamptz DEFAULT now() NOT NULL,
	status varchar(16) DEFAULT 'pending'::character varying NOT NULL,
	attempts int4 DEFAULT 0 NOT NULL,
	last_error text NULL,
	recipient varchar(255) NULL,
	invoice_key varchar(512) NULL,
	recap_key varchar(512) NULL,
	sent_at timestamptz NULL,
	CONSTRAINT commission_invoices_amount_ht_not_null NOT NULL amount_ht,
	CONSTRAINT commission_invoices_amount_ttc_not_null NOT NULL amount_ttc,
	CONSTRAINT commission_invoices_amount_vat_not_null NOT NULL amount_vat,
	CONSTRAINT commission_invoices_attempts_not_null NOT NULL attempts,
	CONSTRAINT commission_invoices_id_not_null NOT NULL id,
	CONSTRAINT commission_invoices_issued_at_not_null NOT NULL issued_at,
	CONSTRAINT commission_invoices_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT commission_invoices_number_not_null NOT NULL number,
	CONSTRAINT commission_invoices_payout_count_not_null NOT NULL payout_count,
	CONSTRAINT commission_invoices_period_end_not_null NOT NULL period_end,
	CONSTRAINT commission_invoices_period_month_not_null NOT NULL period_month,
	CONSTRAINT commission_invoices_period_start_not_null NOT NULL period_start,
	CONSTRAINT commission_invoices_pkey PRIMARY KEY (id),
	CONSTRAINT commission_invoices_series_not_null NOT NULL series,
	CONSTRAINT commission_invoices_status_check CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'sent'::character varying, 'failed'::character varying])::text[]))),
	CONSTRAINT commission_invoices_status_not_null NOT NULL status,
	CONSTRAINT uq_commission_invoices_month UNIQUE (merchant_id, period_month),
	CONSTRAINT uq_commission_invoices_number UNIQUE (number)
);
CREATE INDEX idx_commission_invoices_merchant ON public.commission_invoices USING btree (merchant_id, period_month);
CREATE INDEX idx_commission_invoices_unsent ON public.commission_invoices USING btree (id) WHERE ((status)::text = 'pending'::text);


-- public.component_category definition

-- Drop table

-- DROP TABLE public.component_category;

CREATE TABLE public.component_category (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	merchant_categ_id varchar(11) NOT NULL,
	"name" text NOT NULL,
	categ_order int4 NOT NULL,
	available bool DEFAULT false NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT component_category_available_not_null NOT NULL available,
	CONSTRAINT component_category_categ_order_not_null NOT NULL categ_order,
	CONSTRAINT component_category_enabled_not_null NOT NULL enabled,
	CONSTRAINT component_category_id_not_null NOT NULL id,
	CONSTRAINT component_category_merchant_categ_id_not_null NOT NULL merchant_categ_id,
	CONSTRAINT component_category_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT component_category_name_not_null NOT NULL name,
	CONSTRAINT component_category_pkey PRIMARY KEY (id)
);


-- public.components definition

-- Drop table

-- DROP TABLE public.components;

CREATE TABLE public.components (
	component_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(100) NOT NULL,
	component_price int4 DEFAULT 0 NOT NULL,
	category_id varchar(15) NULL,
	stock float8 DEFAULT 0 NOT NULL,
	safety_stock float4 DEFAULT 0 NOT NULL,
	safety_triggered bool DEFAULT true NOT NULL,
	unit_of_measure int4 NOT NULL,
	purchase_price int4 DEFAULT 0 NOT NULL,
	purchase_price_quantity float4 DEFAULT 1 NOT NULL,
	purchase_unit_id varchar(35) NULL,
	auto_update_purchase_info bool DEFAULT true NOT NULL,
	status varchar(20) DEFAULT '1'::character varying NOT NULL,
	available bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	conservation_days int4 NULL,
	conservation_type varchar(20) DEFAULT 'froid'::character varying NULL,
	storage_temp_min float4 NULL,
	storage_temp_max float4 NULL,
	CONSTRAINT components_auto_update_purchase_info_not_null NOT NULL auto_update_purchase_info,
	CONSTRAINT components_available_not_null NOT NULL available,
	CONSTRAINT components_component_id_not_null NOT NULL component_id,
	CONSTRAINT components_component_price_not_null NOT NULL component_price,
	CONSTRAINT components_enabled_not_null NOT NULL enabled,
	CONSTRAINT components_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT components_name_not_null NOT NULL name,
	CONSTRAINT components_pkey PRIMARY KEY (component_id),
	CONSTRAINT components_purchase_price_not_null NOT NULL purchase_price,
	CONSTRAINT components_purchase_price_quantity_not_null NOT NULL purchase_price_quantity,
	CONSTRAINT components_safety_stock_not_null NOT NULL safety_stock,
	CONSTRAINT components_safety_triggered_not_null NOT NULL safety_triggered,
	CONSTRAINT components_status_not_null NOT NULL status,
	CONSTRAINT components_stock_not_null NOT NULL stock,
	CONSTRAINT components_unit_of_measure_not_null NOT NULL unit_of_measure
);


-- public.configurable_attribute_options definition

-- Drop table

-- DROP TABLE public.configurable_attribute_options;

CREATE TABLE public.configurable_attribute_options (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	configurable_attribute_id varchar(64) NOT NULL,
	title varchar(64) NOT NULL,
	max_quantity int4 DEFAULT 1 NOT NULL,
	extra_price int4 DEFAULT 0 NOT NULL,
	image_url varchar(500) NULL,
	enabled int4 DEFAULT 1 NOT NULL,
	component_id int4 NULL,
	quantity float8 NULL,
	unit_of_measure int4 NULL,
	display_order int4 DEFAULT 0 NOT NULL,
	CONSTRAINT configurable_attribute_optio_configurable_attribute_id_not_null NOT NULL configurable_attribute_id,
	CONSTRAINT configurable_attribute_options_display_order_not_null NOT NULL display_order,
	CONSTRAINT configurable_attribute_options_enabled_not_null NOT NULL enabled,
	CONSTRAINT configurable_attribute_options_extra_price_not_null NOT NULL extra_price,
	CONSTRAINT configurable_attribute_options_id_not_null NOT NULL id,
	CONSTRAINT configurable_attribute_options_max_quantity_not_null NOT NULL max_quantity,
	CONSTRAINT configurable_attribute_options_pkey PRIMARY KEY (id),
	CONSTRAINT configurable_attribute_options_title_not_null NOT NULL title
);
CREATE INDEX idx_configurable_attribute_options_configurable_attribute_id ON public.configurable_attribute_options USING btree (configurable_attribute_id);


-- public.configurable_attributes definition

-- Drop table

-- DROP TABLE public.configurable_attributes;

CREATE TABLE public.configurable_attributes (
	id varchar(64) NOT NULL,
	product_id int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	brand varchar(20) DEFAULT 'WELLO_RESTO'::character varying NOT NULL,
	attribute_type varchar(20) DEFAULT 'CHECK'::character varying NOT NULL,
	"name" varchar(50) NOT NULL,
	title varchar(80) NOT NULL,
	max_options int4 NOT NULL,
	is_required bool DEFAULT true NOT NULL,
	min_options int4 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT configurable_attributes_attribute_type_not_null NOT NULL attribute_type,
	CONSTRAINT configurable_attributes_brand_not_null NOT NULL brand,
	CONSTRAINT configurable_attributes_enabled_not_null NOT NULL enabled,
	CONSTRAINT configurable_attributes_id_not_null NOT NULL id,
	CONSTRAINT configurable_attributes_is_required_not_null NOT NULL is_required,
	CONSTRAINT configurable_attributes_max_options_not_null NOT NULL max_options,
	CONSTRAINT configurable_attributes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT configurable_attributes_min_options_not_null NOT NULL min_options,
	CONSTRAINT configurable_attributes_name_not_null NOT NULL name,
	CONSTRAINT configurable_attributes_pkey PRIMARY KEY (id),
	CONSTRAINT configurable_attributes_product_id_not_null NOT NULL product_id,
	CONSTRAINT configurable_attributes_title_not_null NOT NULL title
);


-- public.consumables definition

-- Drop table

-- DROP TABLE public.consumables;

CREATE TABLE public.consumables (
	consumable_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(50) NOT NULL,
	unit_of_measure int4 NOT NULL,
	purchase_price int4 NULL,
	stock float4 DEFAULT 0 NOT NULL,
	status bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	purchase_price_quantity int4 NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT consumables_consumable_id_not_null NOT NULL consumable_id,
	CONSTRAINT consumables_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT consumables_enabled_not_null NOT NULL enabled,
	CONSTRAINT consumables_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT consumables_name_not_null NOT NULL name,
	CONSTRAINT consumables_pkey PRIMARY KEY (consumable_id),
	CONSTRAINT consumables_status_not_null NOT NULL status,
	CONSTRAINT consumables_stock_not_null NOT NULL stock,
	CONSTRAINT consumables_unit_of_measure_not_null NOT NULL unit_of_measure
);


-- public.customer definition

-- Drop table

-- DROP TABLE public.customer;

CREATE TABLE public.customer (
	customer_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	customer_brand varchar(20) DEFAULT 'WELLO_RESTO'::character varying NOT NULL,
	customer_brand_id varchar(50) NULL,
	merchant_id varchar(64) NULL,
	customer_name varchar(50) NULL,
	customer_first_name varchar(50) NULL,
	customer_last_name varchar(50) NULL,
	customer_code varchar(4) NULL,
	customer_tel varchar(20) NULL,
	customer_temporary_phone varchar(20) NULL,
	customer_temporary_phone_code varchar(20) NULL,
	customer_email varchar(255) NULL,
	customer_address varchar(255) NULL,
	customer_floor_number varchar(11) NULL,
	customer_door_number varchar(25) NULL,
	customer_additional_address varchar(255) NULL,
	customer_business_name varchar(50) NULL,
	customer_birthdate date NULL,
	customer_additional_info varchar(255) NULL,
	customer_temporary_address varchar(255) NULL,
	customer_temporary_lat float8 NULL,
	customer_temporary_lng float8 NULL,
	customer_temporary_floor_number int4 NULL,
	customer_temporary_door_number varchar(25) NULL,
	customer_temporary_additional_address varchar(255) NULL,
	customer_total_spent int4 DEFAULT 0 NOT NULL,
	customer_google_place_id varchar(255) NULL,
	customer_lat float8 NULL,
	customer_lng float8 NULL,
	customer_nb_orders int4 DEFAULT 0 NOT NULL,
	customer_nb_bookings int4 DEFAULT 0 NOT NULL,
	customer_zone_code varchar(4) NULL,
	customer_zone_updated_at timestamptz NULL,
	last_order_date timestamptz NULL,
	last_advertisement_date timestamptz NULL,
	loyalty_reminder_count int4 DEFAULT 0 NOT NULL,
	advertising_consent bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	delivery_notes text NULL,
	acquisition_source varchar(30) NULL,
	blocked_at timestamptz NULL,
	blocked_by varchar(64) NULL,
	blocked_reason_id varchar(20) NULL,
	blocked_comment varchar(255) NULL,
	CONSTRAINT customer_advertising_consent_not_null NOT NULL advertising_consent,
	CONSTRAINT customer_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT customer_customer_brand_not_null NOT NULL customer_brand,
	CONSTRAINT customer_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_customer_nb_bookings_not_null NOT NULL customer_nb_bookings,
	CONSTRAINT customer_customer_nb_orders_not_null NOT NULL customer_nb_orders,
	CONSTRAINT customer_customer_total_spent_not_null NOT NULL customer_total_spent,
	CONSTRAINT customer_enabled_not_null NOT NULL enabled,
	CONSTRAINT customer_loyalty_reminder_count_not_null NOT NULL loyalty_reminder_count,
	CONSTRAINT customer_pkey PRIMARY KEY (customer_id)
);
CREATE INDEX idx_customer_blocked_tel ON public.customer USING btree (merchant_id, customer_tel) WHERE (blocked_at IS NOT NULL);
CREATE INDEX idx_customer_idx_customer_lookup ON public.customer USING btree (merchant_id, enabled, customer_code, customer_name, customer_tel, customer_address);
CREATE INDEX idx_customer_search_email ON public.customer USING gin (merchant_id, lower((customer_email)::text) gin_trgm_ops) WHERE (((enabled = true) OR (blocked_at IS NOT NULL)) AND ((customer_brand)::text <> ALL ((ARRAY['UBER_EATS'::character varying, 'DELIVEROO'::character varying])::text[])));
CREATE INDEX idx_customer_search_name ON public.customer USING gin (merchant_id, customer_search_name((customer_first_name)::text, (customer_last_name)::text, (customer_name)::text) gin_trgm_ops) WHERE (((enabled = true) OR (blocked_at IS NOT NULL)) AND ((customer_brand)::text <> ALL ((ARRAY['UBER_EATS'::character varying, 'DELIVEROO'::character varying])::text[])));
CREATE INDEX idx_customer_search_phone ON public.customer USING gin (merchant_id, customer_search_phone((customer_tel)::text) gin_trgm_ops) WHERE (((enabled = true) OR (blocked_at IS NOT NULL)) AND ((customer_brand)::text <> ALL ((ARRAY['UBER_EATS'::character varying, 'DELIVEROO'::character varying])::text[])));


-- public.customer_account_online_payments definition

-- Drop table

-- DROP TABLE public.customer_account_online_payments;

CREATE TABLE public.customer_account_online_payments (
	checkout_session_id varchar(255) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id int4 NOT NULL,
	amount int4 NOT NULL,
	operation_id int8 NOT NULL,
	payment_intent_id varchar(255) NULL,
	refunded_amount int4 DEFAULT 0 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT customer_account_online_payments_amount_not_null NOT NULL amount,
	CONSTRAINT customer_account_online_payments_checkout_session_id_not_null NOT NULL checkout_session_id,
	CONSTRAINT customer_account_online_payments_created_at_not_null NOT NULL created_at,
	CONSTRAINT customer_account_online_payments_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_account_online_payments_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT customer_account_online_payments_operation_id_not_null NOT NULL operation_id,
	CONSTRAINT customer_account_online_payments_pkey PRIMARY KEY (checkout_session_id),
	CONSTRAINT customer_account_online_payments_refunded_amount_not_null NOT NULL refunded_amount
);
CREATE INDEX idx_customer_account_online_payments_intent ON public.customer_account_online_payments USING btree (payment_intent_id);


-- public.customer_account_operations definition

-- Drop table

-- DROP TABLE public.customer_account_operations;

CREATE TABLE public.customer_account_operations (
	operation_id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id int4 NOT NULL,
	operation_type varchar(20) NOT NULL,
	amount int4 NOT NULL,
	mop varchar(20) NULL,
	"comment" varchar(250) NULL,
	user_id varchar(64) NOT NULL,
	cash_register_id varchar(20) NULL,
	operation_date timestamptz DEFAULT now() NOT NULL,
	previous_hash varchar(64) NULL,
	hash varchar(64) NULL,
	signature text NULL,
	hash_version int4 NULL,
	CONSTRAINT customer_account_operations_amount_not_null NOT NULL amount,
	CONSTRAINT customer_account_operations_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_account_operations_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT customer_account_operations_mop_chk CHECK ((((operation_type)::text = 'WRITE_OFF'::text) = (mop IS NULL))),
	CONSTRAINT customer_account_operations_operation_date_not_null NOT NULL operation_date,
	CONSTRAINT customer_account_operations_operation_id_not_null NOT NULL operation_id,
	CONSTRAINT customer_account_operations_operation_type_not_null NOT NULL operation_type,
	CONSTRAINT customer_account_operations_pkey PRIMARY KEY (operation_id),
	CONSTRAINT customer_account_operations_sign_chk CHECK (((((operation_type)::text = 'REFUND'::text) AND (amount < 0)) OR (((operation_type)::text <> 'REFUND'::text) AND (amount > 0)))),
	CONSTRAINT customer_account_operations_type_chk CHECK (((operation_type)::text = ANY ((ARRAY['DEPOSIT'::character varying, 'REFUND'::character varying, 'WRITE_OFF'::character varying])::text[]))),
	CONSTRAINT customer_account_operations_user_id_not_null NOT NULL user_id
);
CREATE INDEX idx_customer_account_operations_customer ON public.customer_account_operations USING btree (merchant_id, customer_id, operation_date);
CREATE INDEX idx_customer_account_operations_date ON public.customer_account_operations USING btree (merchant_id, operation_date);
CREATE INDEX idx_customer_account_operations_register ON public.customer_account_operations USING btree (cash_register_id) WHERE (cash_register_id IS NOT NULL);


-- public.customer_account_payment_links definition

-- Drop table

-- DROP TABLE public.customer_account_payment_links;

CREATE TABLE public.customer_account_payment_links (
	"token" varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id int4 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	expires_at timestamptz NOT NULL,
	CONSTRAINT customer_account_payment_links_created_at_not_null NOT NULL created_at,
	CONSTRAINT customer_account_payment_links_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_account_payment_links_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT customer_account_payment_links_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT customer_account_payment_links_pkey PRIMARY KEY (token),
	CONSTRAINT customer_account_payment_links_token_not_null NOT NULL token
);
CREATE INDEX idx_customer_account_payment_links_customer ON public.customer_account_payment_links USING btree (merchant_id, customer_id);


-- public.customer_account_reminders definition

-- Drop table

-- DROP TABLE public.customer_account_reminders;

CREATE TABLE public.customer_account_reminders (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id int4 NOT NULL,
	sent_at timestamptz DEFAULT now() NOT NULL,
	"source" varchar(10) NOT NULL,
	channels varchar(20) NOT NULL,
	balance int4 NOT NULL,
	user_id varchar(64) NULL,
	CONSTRAINT customer_account_reminders_balance_not_null NOT NULL balance,
	CONSTRAINT customer_account_reminders_channels_not_null NOT NULL channels,
	CONSTRAINT customer_account_reminders_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_account_reminders_id_not_null NOT NULL id,
	CONSTRAINT customer_account_reminders_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT customer_account_reminders_pkey PRIMARY KEY (id),
	CONSTRAINT customer_account_reminders_sent_at_not_null NOT NULL sent_at,
	CONSTRAINT customer_account_reminders_source_not_null NOT NULL source
);
CREATE INDEX idx_customer_account_reminders_customer ON public.customer_account_reminders USING btree (merchant_id, customer_id, sent_at);


-- public.customer_account_settings definition

-- Drop table

-- DROP TABLE public.customer_account_settings;

CREATE TABLE public.customer_account_settings (
	merchant_id varchar(64) NOT NULL,
	customer_id int4 NOT NULL,
	credit_limit int4 NULL,
	credit_blocked bool DEFAULT false NOT NULL,
	reminders_disabled bool DEFAULT false NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	updated_by varchar(64) NULL,
	CONSTRAINT customer_account_settings_credit_blocked_not_null NOT NULL credit_blocked,
	CONSTRAINT customer_account_settings_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_account_settings_limit_chk CHECK (((credit_limit IS NULL) OR (credit_limit >= 0))),
	CONSTRAINT customer_account_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT customer_account_settings_pkey PRIMARY KEY (merchant_id, customer_id),
	CONSTRAINT customer_account_settings_reminders_disabled_not_null NOT NULL reminders_disabled,
	CONSTRAINT customer_account_settings_updated_at_not_null NOT NULL updated_at
);


-- public.customer_advertisement_emails definition

-- Drop table

-- DROP TABLE public.customer_advertisement_emails;

CREATE TABLE public.customer_advertisement_emails (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	customer_id varchar(30) NOT NULL,
	marketing_campaing_id varchar(20) NULL,
	reason varchar(100) NOT NULL,
	communication_date timestamptz NOT NULL,
	CONSTRAINT customer_advertisement_emails_communication_date_not_null NOT NULL communication_date,
	CONSTRAINT customer_advertisement_emails_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_advertisement_emails_id_not_null NOT NULL id,
	CONSTRAINT customer_advertisement_emails_pkey PRIMARY KEY (id),
	CONSTRAINT customer_advertisement_emails_reason_not_null NOT NULL reason
);


-- public.customer_loyalty_program_reward_products definition

-- Drop table

-- DROP TABLE public.customer_loyalty_program_reward_products;

CREATE TABLE public.customer_loyalty_program_reward_products (
	id varchar(50) NOT NULL,
	product_id varchar(50) NOT NULL,
	loyalty_program_id varchar(50) NOT NULL,
	CONSTRAINT customer_loyalty_program_reward_pro_loyalty_program_id_not_null NOT NULL loyalty_program_id,
	CONSTRAINT customer_loyalty_program_reward_products_id_not_null NOT NULL id,
	CONSTRAINT customer_loyalty_program_reward_products_pkey PRIMARY KEY (id),
	CONSTRAINT customer_loyalty_program_reward_products_product_id_not_null NOT NULL product_id
);


-- public.customer_loyalty_program_step_products definition

-- Drop table

-- DROP TABLE public.customer_loyalty_program_step_products;

CREATE TABLE public.customer_loyalty_program_step_products (
	step_id int8 NOT NULL,
	product_id varchar(50) NOT NULL,
	CONSTRAINT customer_loyalty_program_step_products_pkey PRIMARY KEY (step_id, product_id),
	CONSTRAINT customer_loyalty_program_step_products_product_id_not_null NOT NULL product_id,
	CONSTRAINT customer_loyalty_program_step_products_step_id_not_null NOT NULL step_id
);


-- public.customer_loyalty_program_steps definition

-- Drop table

-- DROP TABLE public.customer_loyalty_program_steps;

CREATE TABLE public.customer_loyalty_program_steps (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	loyalty_program_id varchar(64) NOT NULL,
	"position" int4 NOT NULL,
	"label" varchar(80) DEFAULT ''::character varying NOT NULL,
	orders_required int4 DEFAULT 1 NOT NULL,
	reward_type varchar(30) NOT NULL,
	reward_value int4 DEFAULT 0 NOT NULL,
	min_order_value int4 DEFAULT 0 NOT NULL,
	max_discount_value int4 NULL,
	validity_days int4 DEFAULT 90 NOT NULL,
	CONSTRAINT customer_loyalty_program_steps_id_not_null NOT NULL id,
	CONSTRAINT customer_loyalty_program_steps_label_not_null NOT NULL label,
	CONSTRAINT customer_loyalty_program_steps_loyalty_program_id_not_null NOT NULL loyalty_program_id,
	CONSTRAINT customer_loyalty_program_steps_min_order_value_not_null NOT NULL min_order_value,
	CONSTRAINT customer_loyalty_program_steps_orders_required_not_null NOT NULL orders_required,
	CONSTRAINT customer_loyalty_program_steps_pkey PRIMARY KEY (id),
	CONSTRAINT customer_loyalty_program_steps_position_not_null NOT NULL "position",
	CONSTRAINT customer_loyalty_program_steps_reward_type_not_null NOT NULL reward_type,
	CONSTRAINT customer_loyalty_program_steps_reward_value_not_null NOT NULL reward_value,
	CONSTRAINT customer_loyalty_program_steps_validity_days_not_null NOT NULL validity_days,
	CONSTRAINT uq_loyalty_program_step_position UNIQUE (loyalty_program_id, "position")
);


-- public.customer_loyalty_program_target_products definition

-- Drop table

-- DROP TABLE public.customer_loyalty_program_target_products;

CREATE TABLE public.customer_loyalty_program_target_products (
	id varchar(50) NOT NULL,
	product_id varchar(50) NOT NULL,
	loyalty_program_id varchar(50) NOT NULL,
	CONSTRAINT customer_loyalty_program_target_pro_loyalty_program_id_not_null NOT NULL loyalty_program_id,
	CONSTRAINT customer_loyalty_program_target_products_id_not_null NOT NULL id,
	CONSTRAINT customer_loyalty_program_target_products_pkey PRIMARY KEY (id),
	CONSTRAINT customer_loyalty_program_target_products_product_id_not_null NOT NULL product_id
);


-- public.customer_loyalty_programs definition

-- Drop table

-- DROP TABLE public.customer_loyalty_programs;

CREATE TABLE public.customer_loyalty_programs (
	id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(50) NOT NULL,
	description varchar(120) NOT NULL,
	"type" varchar(30) NOT NULL,
	target_value int4 NOT NULL,
	target_order_type varchar(100) DEFAULT 'IN TAKE_AWAY DELIVERY'::character varying NOT NULL,
	reward_type varchar(30) NOT NULL,
	reward_value int4 NOT NULL,
	rewards_order_type varchar(100) DEFAULT 'IN TAKE_AWAY DELIVERY'::character varying NOT NULL,
	min_order_value int4 DEFAULT 500 NOT NULL,
	max_discount_value int4 NULL,
	max_rewards_per_order int4 DEFAULT 1 NOT NULL,
	available bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	journey_end varchar(10) DEFAULT 'loop'::character varying NOT NULL,
	CONSTRAINT customer_loyalty_programs_available_not_null NOT NULL available,
	CONSTRAINT customer_loyalty_programs_description_not_null NOT NULL description,
	CONSTRAINT customer_loyalty_programs_enabled_not_null NOT NULL enabled,
	CONSTRAINT customer_loyalty_programs_id_not_null NOT NULL id,
	CONSTRAINT customer_loyalty_programs_journey_end_not_null NOT NULL journey_end,
	CONSTRAINT customer_loyalty_programs_max_rewards_per_order_not_null NOT NULL max_rewards_per_order,
	CONSTRAINT customer_loyalty_programs_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT customer_loyalty_programs_min_order_value_not_null NOT NULL min_order_value,
	CONSTRAINT customer_loyalty_programs_name_not_null NOT NULL name,
	CONSTRAINT customer_loyalty_programs_pkey PRIMARY KEY (id),
	CONSTRAINT customer_loyalty_programs_reward_type_not_null NOT NULL reward_type,
	CONSTRAINT customer_loyalty_programs_reward_value_not_null NOT NULL reward_value,
	CONSTRAINT customer_loyalty_programs_rewards_order_type_not_null NOT NULL rewards_order_type,
	CONSTRAINT customer_loyalty_programs_target_order_type_not_null NOT NULL target_order_type,
	CONSTRAINT customer_loyalty_programs_target_value_not_null NOT NULL target_value,
	CONSTRAINT customer_loyalty_programs_type_not_null NOT NULL type
);


-- public.customer_loyalty_progress definition

-- Drop table

-- DROP TABLE public.customer_loyalty_progress;

CREATE TABLE public.customer_loyalty_progress (
	id varchar(64) NOT NULL,
	customer_id varchar(30) NOT NULL,
	loyalty_program_id varchar(64) NOT NULL,
	current_value int4 NOT NULL,
	last_update timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT customer_loyalty_progress_current_value_not_null NOT NULL current_value,
	CONSTRAINT customer_loyalty_progress_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_loyalty_progress_id_not_null NOT NULL id,
	CONSTRAINT customer_loyalty_progress_last_update_not_null NOT NULL last_update,
	CONSTRAINT customer_loyalty_progress_loyalty_program_id_not_null NOT NULL loyalty_program_id,
	CONSTRAINT customer_loyalty_progress_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX idx_customer_loyalty_progress_customer_program ON public.customer_loyalty_progress USING btree (customer_id, loyalty_program_id);


-- public.customer_loyalty_progress_order definition

-- Drop table

-- DROP TABLE public.customer_loyalty_progress_order;

CREATE TABLE public.customer_loyalty_progress_order (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	loyalty_program_id varchar(64) NOT NULL,
	progress_id varchar(64) NOT NULL,
	order_id int4 NOT NULL,
	increment_value int4 NOT NULL,
	CONSTRAINT customer_loyalty_progress_order_id_not_null NOT NULL id,
	CONSTRAINT customer_loyalty_progress_order_increment_value_not_null NOT NULL increment_value,
	CONSTRAINT customer_loyalty_progress_order_loyalty_program_id_not_null NOT NULL loyalty_program_id,
	CONSTRAINT customer_loyalty_progress_order_order_id_not_null NOT NULL order_id,
	CONSTRAINT customer_loyalty_progress_order_pkey PRIMARY KEY (id),
	CONSTRAINT customer_loyalty_progress_order_progress_id_not_null NOT NULL progress_id
);
CREATE UNIQUE INDEX idx_customer_loyalty_progress_order_order_program ON public.customer_loyalty_progress_order USING btree (order_id, loyalty_program_id);


-- public.customer_reward_products definition

-- Drop table

-- DROP TABLE public.customer_reward_products;

CREATE TABLE public.customer_reward_products (
	reward_id int4 NOT NULL,
	product_id varchar(50) NOT NULL,
	CONSTRAINT customer_reward_products_pkey PRIMARY KEY (reward_id, product_id),
	CONSTRAINT customer_reward_products_product_id_not_null NOT NULL product_id,
	CONSTRAINT customer_reward_products_reward_id_not_null NOT NULL reward_id
);


-- public.customer_rewards definition

-- Drop table

-- DROP TABLE public.customer_rewards;

CREATE TABLE public.customer_rewards (
	reward_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	customer_id varchar(30) NOT NULL,
	loyalty_program_id varchar(64) NULL,
	reward_type varchar(30) NOT NULL,
	reward_order_type varchar(100) DEFAULT 'IN TAKE_AWAY DELIVERY'::character varying NOT NULL,
	reward_value int4 DEFAULT 0 NOT NULL,
	is_used bool DEFAULT false NOT NULL,
	issue_date timestamptz NULL,
	usage_date timestamptz NULL,
	used_on_order_id int4 NULL,
	creation_date timestamptz NOT NULL,
	expires_at timestamptz NULL,
	merchant_id varchar(64) NULL,
	"source" varchar(20) DEFAULT 'program'::character varying NOT NULL,
	created_by_user_id varchar(64) NULL,
	note varchar(255) NULL,
	revoked_at timestamptz NULL,
	revoked_by varchar(64) NULL,
	min_order_value int4 NULL,
	max_discount_value int4 NULL,
	journey_step int4 NULL,
	announced_at timestamptz NULL,
	reminded_at timestamptz NULL,
	CONSTRAINT customer_rewards_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT customer_rewards_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT customer_rewards_is_used_not_null NOT NULL is_used,
	CONSTRAINT customer_rewards_pkey PRIMARY KEY (reward_id),
	CONSTRAINT customer_rewards_reward_id_not_null NOT NULL reward_id,
	CONSTRAINT customer_rewards_reward_order_type_not_null NOT NULL reward_order_type,
	CONSTRAINT customer_rewards_reward_type_not_null NOT NULL reward_type,
	CONSTRAINT customer_rewards_reward_value_not_null NOT NULL reward_value,
	CONSTRAINT customer_rewards_source_not_null NOT NULL source
);
CREATE INDEX idx_customer_rewards_customer_merchant ON public.customer_rewards USING btree (customer_id, merchant_id);
CREATE INDEX idx_customer_rewards_expires_at ON public.customer_rewards USING btree (expires_at) WHERE ((is_used = false) AND (revoked_at IS NULL));


-- public.customer_stats_reconciliation_runs definition

-- Drop table

-- DROP TABLE public.customer_stats_reconciliation_runs;

CREATE TABLE public.customer_stats_reconciliation_runs (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	run_at timestamptz DEFAULT now() NOT NULL,
	sample_size int4 NOT NULL,
	mismatches int4 NOT NULL,
	mismatch_ratio float8 NOT NULL,
	max_nb_orders_diff int4 NOT NULL,
	max_total_spent_diff_cents int8 NOT NULL,
	alert_threshold_ratio float8 NOT NULL,
	alert_triggered bool NOT NULL,
	duration_ms int4 NOT NULL,
	CONSTRAINT customer_stats_reconciliati_max_total_spent_diff_cents_not_null NOT NULL max_total_spent_diff_cents,
	CONSTRAINT customer_stats_reconciliation_ru_alert_threshold_ratio_not_null NOT NULL alert_threshold_ratio,
	CONSTRAINT customer_stats_reconciliation_runs_alert_triggered_not_null NOT NULL alert_triggered,
	CONSTRAINT customer_stats_reconciliation_runs_duration_ms_not_null NOT NULL duration_ms,
	CONSTRAINT customer_stats_reconciliation_runs_id_not_null NOT NULL id,
	CONSTRAINT customer_stats_reconciliation_runs_max_nb_orders_diff_not_null NOT NULL max_nb_orders_diff,
	CONSTRAINT customer_stats_reconciliation_runs_mismatch_ratio_not_null NOT NULL mismatch_ratio,
	CONSTRAINT customer_stats_reconciliation_runs_mismatches_not_null NOT NULL mismatches,
	CONSTRAINT customer_stats_reconciliation_runs_pkey PRIMARY KEY (id),
	CONSTRAINT customer_stats_reconciliation_runs_run_at_not_null NOT NULL run_at,
	CONSTRAINT customer_stats_reconciliation_runs_sample_size_not_null NOT NULL sample_size
);
CREATE INDEX idx_customer_stats_reconciliation_runs_run_at ON public.customer_stats_reconciliation_runs USING btree (run_at DESC);


-- public.delays definition

-- Drop table

-- DROP TABLE public.delays;

CREATE TABLE public.delays (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	description varchar(15) NOT NULL,
	short_description varchar(10) NOT NULL,
	duration int4 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT delays_description_not_null NOT NULL description,
	CONSTRAINT delays_duration_not_null NOT NULL duration,
	CONSTRAINT delays_enabled_not_null NOT NULL enabled,
	CONSTRAINT delays_id_not_null NOT NULL id,
	CONSTRAINT delays_pkey PRIMARY KEY (id),
	CONSTRAINT delays_short_description_not_null NOT NULL short_description
);


-- public.deletion_reasons definition

-- Drop table

-- DROP TABLE public.deletion_reasons;

CREATE TABLE public.deletion_reasons (
	deletion_reason_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	deletion_reason_type varchar(30) NULL,
	deletion_reason_object varchar(30) NOT NULL,
	deletion_reason_desc varchar(255) NOT NULL,
	requires_comment bool DEFAULT false NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT deletion_reasons_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT deletion_reasons_deletion_reason_desc_not_null NOT NULL deletion_reason_desc,
	CONSTRAINT deletion_reasons_deletion_reason_id_not_null NOT NULL deletion_reason_id,
	CONSTRAINT deletion_reasons_deletion_reason_object_not_null NOT NULL deletion_reason_object,
	CONSTRAINT deletion_reasons_enabled_not_null NOT NULL enabled,
	CONSTRAINT deletion_reasons_pkey PRIMARY KEY (deletion_reason_id),
	CONSTRAINT deletion_reasons_requires_comment_not_null NOT NULL requires_comment
);


-- public.delivery_hours definition

-- Drop table

-- DROP TABLE public.delivery_hours;

CREATE TABLE public.delivery_hours (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	day_of_week int2 NOT NULL,
	hour_from time NOT NULL,
	hour_to time NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT delivery_hours_check CHECK ((hour_to <> hour_from)),
	CONSTRAINT delivery_hours_created_at_not_null NOT NULL created_at,
	CONSTRAINT delivery_hours_day_of_week_check CHECK (((day_of_week >= 1) AND (day_of_week <= 7))),
	CONSTRAINT delivery_hours_day_of_week_not_null NOT NULL day_of_week,
	CONSTRAINT delivery_hours_hour_from_not_null NOT NULL hour_from,
	CONSTRAINT delivery_hours_hour_to_not_null NOT NULL hour_to,
	CONSTRAINT delivery_hours_id_not_null NOT NULL id,
	CONSTRAINT delivery_hours_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT delivery_hours_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_delivery_hours_merchant ON public.delivery_hours USING btree (merchant_id);


-- public.delivery_position definition

-- Drop table

-- DROP TABLE public.delivery_position;

CREATE TABLE public.delivery_position (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id varchar(64) NOT NULL,
	delivery_session_id int4 NOT NULL,
	lat numeric(10, 7) NOT NULL,
	lng numeric(10, 7) NOT NULL,
	heading float4 NULL,
	accuracy float4 NULL,
	speed float4 NULL,
	recorded_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT delivery_position_delivery_session_id_check CHECK ((delivery_session_id >= 0)),
	CONSTRAINT delivery_position_delivery_session_id_not_null NOT NULL delivery_session_id,
	CONSTRAINT delivery_position_id_check CHECK ((id >= 0)),
	CONSTRAINT delivery_position_id_not_null NOT NULL id,
	CONSTRAINT delivery_position_lat_not_null NOT NULL lat,
	CONSTRAINT delivery_position_lng_not_null NOT NULL lng,
	CONSTRAINT delivery_position_pkey PRIMARY KEY (id),
	CONSTRAINT delivery_position_recorded_at_not_null NOT NULL recorded_at,
	CONSTRAINT delivery_position_user_id_not_null NOT NULL user_id
);
CREATE INDEX idx_delivery_position_idx_delivery_position_session ON public.delivery_position USING btree (delivery_session_id, recorded_at);
CREATE INDEX idx_delivery_position_idx_delivery_position_user ON public.delivery_position USING btree (user_id, recorded_at);


-- public.delivery_session definition

-- Drop table

-- DROP TABLE public.delivery_session;

CREATE TABLE public.delivery_session (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	start_date timestamptz NOT NULL,
	end_date timestamptz NULL,
	distance int4 DEFAULT 0 NOT NULL,
	duration int4 DEFAULT 0 NOT NULL,
	status varchar(25) DEFAULT '1'::character varying NOT NULL,
	current_order_id int4 NULL,
	CONSTRAINT delivery_session_current_order_id_check CHECK ((current_order_id >= 0)),
	CONSTRAINT delivery_session_distance_not_null NOT NULL distance,
	CONSTRAINT delivery_session_duration_not_null NOT NULL duration,
	CONSTRAINT delivery_session_id_not_null NOT NULL id,
	CONSTRAINT delivery_session_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT delivery_session_pkey PRIMARY KEY (id),
	CONSTRAINT delivery_session_start_date_not_null NOT NULL start_date,
	CONSTRAINT delivery_session_status_not_null NOT NULL status,
	CONSTRAINT delivery_session_user_id_not_null NOT NULL user_id
);


-- public.delivery_session_order definition

-- Drop table

-- DROP TABLE public.delivery_session_order;

CREATE TABLE public.delivery_session_order (
	delivery_session_id int4 NOT NULL,
	order_id int4 NOT NULL,
	priority int4 NOT NULL,
	status varchar(20) DEFAULT 'pending'::character varying NOT NULL,
	arrived_at timestamptz NULL,
	delivered_at timestamptz NULL,
	failed_at timestamptz NULL,
	canceled_at timestamptz NULL,
	fail_reason varchar(255) NULL,
	deletion_reason_id varchar(20) NULL,
	deletion_comment varchar(255) NULL,
	CONSTRAINT delivery_session_order_delivery_session_id_not_null NOT NULL delivery_session_id,
	CONSTRAINT delivery_session_order_order_id_not_null NOT NULL order_id,
	CONSTRAINT delivery_session_order_pkey PRIMARY KEY (delivery_session_id, order_id),
	CONSTRAINT delivery_session_order_priority_not_null NOT NULL priority,
	CONSTRAINT delivery_session_order_status_not_null NOT NULL status
);


-- public.demo_bookings definition

-- Drop table

-- DROP TABLE public.demo_bookings;

CREATE TABLE public.demo_bookings (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	slot_start timestamptz NOT NULL,
	slot_end timestamptz NOT NULL,
	establishment text NOT NULL,
	establishment_address text NULL,
	restaurant_type text NOT NULL,
	phone text NOT NULL,
	email text NOT NULL,
	situation text NOT NULL,
	cancelled_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	utm_source text NULL,
	utm_medium text NULL,
	utm_campaign text NULL,
	CONSTRAINT demo_bookings_created_at_not_null NOT NULL created_at,
	CONSTRAINT demo_bookings_email_not_null NOT NULL email,
	CONSTRAINT demo_bookings_establishment_not_null NOT NULL establishment,
	CONSTRAINT demo_bookings_id_not_null NOT NULL id,
	CONSTRAINT demo_bookings_phone_not_null NOT NULL phone,
	CONSTRAINT demo_bookings_pkey PRIMARY KEY (id),
	CONSTRAINT demo_bookings_restaurant_type_not_null NOT NULL restaurant_type,
	CONSTRAINT demo_bookings_situation_not_null NOT NULL situation,
	CONSTRAINT demo_bookings_slot_end_not_null NOT NULL slot_end,
	CONSTRAINT demo_bookings_slot_start_not_null NOT NULL slot_start
);
CREATE INDEX idx_demo_bookings_slot_start ON public.demo_bookings USING btree (slot_start);
CREATE UNIQUE INDEX idx_demo_bookings_slot_start_active ON public.demo_bookings USING btree (slot_start) WHERE (cancelled_at IS NULL);


-- public.device_link definition

-- Drop table

-- DROP TABLE public.device_link;

CREATE TABLE public.device_link (
	device_id varchar(50) NOT NULL,
	user_id varchar(20) NOT NULL,
	on_behalf_of varchar(50) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT device_link_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT device_link_device_id_not_null NOT NULL device_id,
	CONSTRAINT device_link_on_behalf_of_not_null NOT NULL on_behalf_of,
	CONSTRAINT device_link_pkey PRIMARY KEY (device_id),
	CONSTRAINT device_link_user_id_not_null NOT NULL user_id
);


-- public.diagnostic_events definition

-- Drop table

-- DROP TABLE public.diagnostic_events;

CREATE TABLE public.diagnostic_events (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	kind varchar(64) NOT NULL,
	severity varchar(10) DEFAULT 'warn'::character varying NOT NULL,
	merchant_id varchar(64) NULL,
	user_id varchar(64) NULL,
	request_id varchar(64) NULL,
	subject_type varchar(32) NULL,
	subject_id varchar(64) NULL,
	"data" jsonb DEFAULT '{}'::jsonb NOT NULL,
	CONSTRAINT diagnostic_events_created_at_not_null NOT NULL created_at,
	CONSTRAINT diagnostic_events_data_not_null NOT NULL data,
	CONSTRAINT diagnostic_events_id_not_null NOT NULL id,
	CONSTRAINT diagnostic_events_kind_not_null NOT NULL kind,
	CONSTRAINT diagnostic_events_pkey PRIMARY KEY (id),
	CONSTRAINT diagnostic_events_severity_not_null NOT NULL severity
);
CREATE INDEX idx_diagnostic_events_created ON public.diagnostic_events USING btree (created_at);
CREATE INDEX idx_diagnostic_events_kind_created ON public.diagnostic_events USING btree (kind, created_at DESC);
CREATE INDEX idx_diagnostic_events_subject ON public.diagnostic_events USING btree (subject_type, subject_id);


-- public.discounts definition

-- Drop table

-- DROP TABLE public.discounts;

CREATE TABLE public.discounts (
	discount_id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	discount_name varchar(64) NOT NULL,
	discount_desc varchar(128) NOT NULL,
	prefered_order int4 DEFAULT 0 NOT NULL,
	discount_code varchar(20) NULL,
	discount_order_type varchar(40) NULL,
	discount_value int4 DEFAULT 0 NOT NULL,
	discount_unit varchar(20) NOT NULL,
	valid_from timestamptz DEFAULT now() NOT NULL,
	valid_to timestamptz NULL,
	min_order_value float8 DEFAULT 0 NOT NULL,
	min_order_unit varchar(20) NULL,
	max_discount_value float8 NULL,
	max_discount_unit varchar(20) NULL,
	discounted_quantity int4 NOT NULL,
	is_cumulative bool NOT NULL,
	is_time_limited bool NOT NULL,
	available bool DEFAULT false NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	discount_scope public."discounts_discount_scope_enum" DEFAULT 'PRODUCT'::discounts_discount_scope_enum NOT NULL,
	max_redemptions int4 NULL,
	max_redemptions_per_customer int4 NULL,
	legacy_discount_id varchar(50) NULL,
	discount_id_new serial4 NOT NULL,
	CONSTRAINT discounts_available_not_null NOT NULL available,
	CONSTRAINT discounts_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT discounts_discount_desc_not_null NOT NULL discount_desc,
	CONSTRAINT discounts_discount_id_new_not_null NOT NULL discount_id_new,
	CONSTRAINT discounts_discount_id_not_null NOT NULL discount_id,
	CONSTRAINT discounts_discount_name_not_null NOT NULL discount_name,
	CONSTRAINT discounts_discount_scope_not_null NOT NULL discount_scope,
	CONSTRAINT discounts_discount_unit_not_null NOT NULL discount_unit,
	CONSTRAINT discounts_discount_value_not_null NOT NULL discount_value,
	CONSTRAINT discounts_discounted_quantity_not_null NOT NULL discounted_quantity,
	CONSTRAINT discounts_enabled_not_null NOT NULL enabled,
	CONSTRAINT discounts_is_cumulative_not_null NOT NULL is_cumulative,
	CONSTRAINT discounts_is_time_limited_not_null NOT NULL is_time_limited,
	CONSTRAINT discounts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT discounts_min_order_value_not_null NOT NULL min_order_value,
	CONSTRAINT discounts_pkey PRIMARY KEY (discount_id),
	CONSTRAINT discounts_prefered_order_not_null NOT NULL prefered_order,
	CONSTRAINT discounts_valid_from_not_null NOT NULL valid_from
);
CREATE UNIQUE INDEX uq_discounts_discount_id_new ON public.discounts USING btree (discount_id_new);


-- public.employee_documents definition

-- Drop table

-- DROP TABLE public.employee_documents;

CREATE TABLE public.employee_documents (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	employee_id varchar(64) NOT NULL,
	document_type varchar(32) NOT NULL,
	"name" varchar(255) NOT NULL,
	file_key varchar(512) NOT NULL,
	content_type varchar(120) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT employee_documents_content_type_not_null NOT NULL content_type,
	CONSTRAINT employee_documents_created_at_not_null NOT NULL created_at,
	CONSTRAINT employee_documents_document_type_not_null NOT NULL document_type,
	CONSTRAINT employee_documents_employee_id_not_null NOT NULL employee_id,
	CONSTRAINT employee_documents_enabled_not_null NOT NULL enabled,
	CONSTRAINT employee_documents_file_key_not_null NOT NULL file_key,
	CONSTRAINT employee_documents_id_not_null NOT NULL id,
	CONSTRAINT employee_documents_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT employee_documents_name_not_null NOT NULL name,
	CONSTRAINT employee_documents_pkey PRIMARY KEY (id),
	CONSTRAINT employee_documents_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_employee_documents_idx_empdocs_employee ON public.employee_documents USING btree (employee_id);
CREATE INDEX idx_employee_documents_idx_empdocs_merchant ON public.employee_documents USING btree (merchant_id);


-- public.employees definition

-- Drop table

-- DROP TABLE public.employees;

CREATE TABLE public.employees (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NULL,
	member_id int8 NULL,
	first_name varchar(150) NOT NULL,
	last_name varchar(150) NOT NULL,
	position_id varchar(64) NOT NULL,
	position_note text NULL,
	email varchar(255) NULL,
	phone varchar(64) NULL,
	contract_type_code varchar(32) NOT NULL,
	contract_start_date date NULL,
	contract_end_date date NULL,
	probation_end_date date NULL,
	last_medical_checkup_date date NULL,
	contract_hours numeric(5, 2) DEFAULT 35.00 NOT NULL,
	max_weekly_hours numeric(5, 2) DEFAULT 35.00 NOT NULL,
	required_rest_days int4 DEFAULT 2 NOT NULL,
	sunday_premium bool DEFAULT false NOT NULL,
	night_premium bool DEFAULT false NOT NULL,
	hourly_rate int8 DEFAULT 0 NOT NULL,
	gross_monthly_salary int8 DEFAULT 0 NOT NULL,
	employer_charges_pct numeric(5, 2) DEFAULT 45.00 NOT NULL,
	transport_cost int8 DEFAULT 0 NOT NULL,
	birth_date date NULL,
	gender varchar(32) NULL,
	nationality varchar(80) NULL,
	address varchar(255) NULL,
	hr_comment text NULL,
	active bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	display_order int4 DEFAULT 0 NOT NULL,
	CONSTRAINT employees_active_not_null NOT NULL active,
	CONSTRAINT employees_contract_hours_not_null NOT NULL contract_hours,
	CONSTRAINT employees_contract_type_code_not_null NOT NULL contract_type_code,
	CONSTRAINT employees_created_at_not_null NOT NULL created_at,
	CONSTRAINT employees_display_order_not_null NOT NULL display_order,
	CONSTRAINT employees_employer_charges_pct_not_null NOT NULL employer_charges_pct,
	CONSTRAINT employees_enabled_not_null NOT NULL enabled,
	CONSTRAINT employees_first_name_not_null NOT NULL first_name,
	CONSTRAINT employees_gross_monthly_salary_not_null NOT NULL gross_monthly_salary,
	CONSTRAINT employees_hourly_rate_not_null NOT NULL hourly_rate,
	CONSTRAINT employees_id_not_null NOT NULL id,
	CONSTRAINT employees_last_name_not_null NOT NULL last_name,
	CONSTRAINT employees_max_weekly_hours_not_null NOT NULL max_weekly_hours,
	CONSTRAINT employees_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT employees_night_premium_not_null NOT NULL night_premium,
	CONSTRAINT employees_pkey PRIMARY KEY (id),
	CONSTRAINT employees_position_id_not_null NOT NULL position_id,
	CONSTRAINT employees_required_rest_days_not_null NOT NULL required_rest_days,
	CONSTRAINT employees_sunday_premium_not_null NOT NULL sunday_premium,
	CONSTRAINT employees_transport_cost_not_null NOT NULL transport_cost,
	CONSTRAINT employees_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_employees_idx_employees_contract_type ON public.employees USING btree (contract_type_code);
CREATE INDEX idx_employees_idx_employees_member_id ON public.employees USING btree (member_id);
CREATE INDEX idx_employees_idx_employees_merchant ON public.employees USING btree (merchant_id);
CREATE INDEX idx_employees_idx_employees_merchant_active ON public.employees USING btree (merchant_id, active);
CREATE INDEX idx_employees_idx_employees_position_id ON public.employees USING btree (position_id);
CREATE INDEX idx_employees_merchant_display_order ON public.employees USING btree (merchant_id, display_order);
CREATE UNIQUE INDEX uq_employees_uq_employees_merchant_member ON public.employees USING btree (merchant_id, member_id);
CREATE UNIQUE INDEX uq_employees_uq_employees_merchant_user ON public.employees USING btree (merchant_id, user_id);


-- public.employment_agreement definition

-- Drop table

-- DROP TABLE public.employment_agreement;

CREATE TABLE public.employment_agreement (
	merchant_id varchar(64) NOT NULL,
	weekly_limit int4 DEFAULT 2100 NOT NULL,
	monthly_limit int4 DEFAULT 9100 NOT NULL,
	CONSTRAINT employment_agreement_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT employment_agreement_monthly_limit_not_null NOT NULL monthly_limit,
	CONSTRAINT employment_agreement_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT employment_agreement_weekly_limit_not_null NOT NULL weekly_limit
);


-- public.employment_contract definition

-- Drop table

-- DROP TABLE public.employment_contract;

CREATE TABLE public.employment_contract (
	contract_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	hourly_rate float4 NOT NULL,
	schedule int4 NOT NULL,
	creation_date int4 NOT NULL,
	CONSTRAINT employment_contract_contract_id_not_null NOT NULL contract_id,
	CONSTRAINT employment_contract_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT employment_contract_hourly_rate_not_null NOT NULL hourly_rate,
	CONSTRAINT employment_contract_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT employment_contract_pkey PRIMARY KEY (contract_id),
	CONSTRAINT employment_contract_schedule_not_null NOT NULL schedule,
	CONSTRAINT employment_contract_user_id_not_null NOT NULL user_id
);


-- public.expiration_dates definition

-- Drop table

-- DROP TABLE public.expiration_dates;

CREATE TABLE public.expiration_dates (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	component_id int4 NOT NULL,
	"comment" varchar(150) NULL,
	purchased_component_id int4 NULL,
	expiration_date date NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT expiration_dates_component_id_not_null NOT NULL component_id,
	CONSTRAINT expiration_dates_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT expiration_dates_enabled_not_null NOT NULL enabled,
	CONSTRAINT expiration_dates_expiration_date_not_null NOT NULL expiration_date,
	CONSTRAINT expiration_dates_id_not_null NOT NULL id,
	CONSTRAINT expiration_dates_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT expiration_dates_pkey PRIMARY KEY (id)
);


-- public.external_tokens definition

-- Drop table

-- DROP TABLE public.external_tokens;

CREATE TABLE public.external_tokens (
	token_type varchar(30) NOT NULL,
	access_token text NOT NULL,
	expires_at timestamptz NOT NULL,
	CONSTRAINT external_tokens_access_token_not_null NOT NULL access_token,
	CONSTRAINT external_tokens_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT external_tokens_pkey PRIMARY KEY (token_type),
	CONSTRAINT external_tokens_token_type_not_null NOT NULL token_type
);


-- public.extra definition

-- Drop table

-- DROP TABLE public.extra;

CREATE TABLE public.extra (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	order_item_id int4 NULL,
	order_id int4 NOT NULL,
	component_id int4 NOT NULL,
	product_id int4 NOT NULL,
	quantity int4 DEFAULT 1 NOT NULL,
	price int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	cost_price_unit int4 NULL,
	cost_price_reason varchar(20) NULL,
	CONSTRAINT chk_extra_cost_price_reason CHECK (((cost_price_reason IS NULL) OR ((cost_price_reason)::text = ANY ((ARRAY['NO_RECIPE'::character varying, 'INCOMPLETE_RECIPE'::character varying])::text[])))),
	CONSTRAINT extra_component_id_not_null NOT NULL component_id,
	CONSTRAINT extra_id_not_null NOT NULL id,
	CONSTRAINT extra_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT extra_order_id_not_null NOT NULL order_id,
	CONSTRAINT extra_pkey PRIMARY KEY (id),
	CONSTRAINT extra_price_not_null NOT NULL price,
	CONSTRAINT extra_product_id_not_null NOT NULL product_id,
	CONSTRAINT extra_quantity_not_null NOT NULL quantity
);
CREATE INDEX idx_extra_order_item_id ON public.extra USING btree (order_item_id);


-- public.firebase_fcm_access_token definition

-- Drop table

-- DROP TABLE public.firebase_fcm_access_token;

CREATE TABLE public.firebase_fcm_access_token (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	access_token text NOT NULL,
	expiration_date timestamptz NOT NULL,
	CONSTRAINT firebase_fcm_access_token_access_token_not_null NOT NULL access_token,
	CONSTRAINT firebase_fcm_access_token_expiration_date_not_null NOT NULL expiration_date,
	CONSTRAINT firebase_fcm_access_token_id_not_null NOT NULL id,
	CONSTRAINT firebase_fcm_access_token_pkey PRIMARY KEY (id)
);


-- public.fiscal_archives definition

-- Drop table

-- DROP TABLE public.fiscal_archives;

CREATE TABLE public.fiscal_archives (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	kind varchar(10) NOT NULL,
	period_start date NOT NULL,
	period_end date NOT NULL,
	timezone varchar(50) NOT NULL,
	filename varchar(255) NOT NULL,
	r2_key varchar(512) NOT NULL,
	sha256 bpchar(64) NOT NULL,
	manifest_sha256 bpchar(64) NOT NULL,
	size_bytes int8 NOT NULL,
	software_version varchar(32) NOT NULL,
	generated_by varchar(64) NOT NULL,
	generated_at timestamptz NOT NULL,
	previous_hash varchar(64) NOT NULL,
	hash varchar(64) NOT NULL,
	signature text NOT NULL,
	hash_version int2 DEFAULT 2 NOT NULL,
	CONSTRAINT chk_fiscal_archives_period CHECK ((period_end >= period_start)),
	CONSTRAINT fiscal_archives_filename_not_null NOT NULL filename,
	CONSTRAINT fiscal_archives_generated_at_not_null NOT NULL generated_at,
	CONSTRAINT fiscal_archives_generated_by_not_null NOT NULL generated_by,
	CONSTRAINT fiscal_archives_hash_not_null NOT NULL hash,
	CONSTRAINT fiscal_archives_hash_version_not_null NOT NULL hash_version,
	CONSTRAINT fiscal_archives_id_not_null NOT NULL id,
	CONSTRAINT fiscal_archives_kind_check CHECK (((kind)::text = ANY ((ARRAY['MONTH'::character varying, 'PERIOD'::character varying])::text[]))),
	CONSTRAINT fiscal_archives_kind_not_null NOT NULL kind,
	CONSTRAINT fiscal_archives_manifest_sha256_not_null NOT NULL manifest_sha256,
	CONSTRAINT fiscal_archives_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT fiscal_archives_period_end_not_null NOT NULL period_end,
	CONSTRAINT fiscal_archives_period_start_not_null NOT NULL period_start,
	CONSTRAINT fiscal_archives_pkey PRIMARY KEY (id),
	CONSTRAINT fiscal_archives_previous_hash_not_null NOT NULL previous_hash,
	CONSTRAINT fiscal_archives_r2_key_not_null NOT NULL r2_key,
	CONSTRAINT fiscal_archives_sha256_not_null NOT NULL sha256,
	CONSTRAINT fiscal_archives_signature_not_null NOT NULL signature,
	CONSTRAINT fiscal_archives_size_bytes_not_null NOT NULL size_bytes,
	CONSTRAINT fiscal_archives_software_version_not_null NOT NULL software_version,
	CONSTRAINT fiscal_archives_timezone_not_null NOT NULL timezone
);
CREATE INDEX idx_fiscal_archives_chain_head ON public.fiscal_archives USING btree (merchant_id, generated_at DESC, id DESC);
CREATE UNIQUE INDEX uq_fiscal_archives_month ON public.fiscal_archives USING btree (merchant_id, period_start) WHERE ((kind)::text = 'MONTH'::text);


-- public.fiscal_closures definition

-- Drop table

-- DROP TABLE public.fiscal_closures;

CREATE TABLE public.fiscal_closures (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	period_type varchar(5) NOT NULL,
	period_start date NOT NULL,
	period_end date NOT NULL,
	timezone varchar(50) NOT NULL,
	closed_at timestamptz NOT NULL,
	sales_ttc int8 NOT NULL,
	sales_ht int8 NOT NULL,
	refunds_ttc int8 NOT NULL,
	refunds_ht int8 NOT NULL,
	net_ttc int8 NOT NULL,
	net_ht int8 NOT NULL,
	vat_by_rate jsonb NOT NULL,
	payments_by_mop jsonb NOT NULL,
	by_channel jsonb NOT NULL,
	receipts_count int4 NOT NULL,
	first_receipt_number varchar(50) NULL,
	last_receipt_number varchar(50) NULL,
	orders_count int4 NOT NULL,
	orders jsonb NULL,
	opening jsonb NULL,
	grand_total_period int8 NOT NULL,
	perpetual_total int8 NOT NULL,
	previous_hash varchar(64) NOT NULL,
	hash varchar(64) NOT NULL,
	signature text NOT NULL,
	hash_version int2 DEFAULT 2 NOT NULL,
	account_operations jsonb NULL,
	CONSTRAINT chk_fiscal_closures_period CHECK ((period_end >= period_start)),
	CONSTRAINT fiscal_closures_by_channel_not_null NOT NULL by_channel,
	CONSTRAINT fiscal_closures_closed_at_not_null NOT NULL closed_at,
	CONSTRAINT fiscal_closures_grand_total_period_not_null NOT NULL grand_total_period,
	CONSTRAINT fiscal_closures_hash_not_null NOT NULL hash,
	CONSTRAINT fiscal_closures_hash_version_not_null NOT NULL hash_version,
	CONSTRAINT fiscal_closures_id_not_null NOT NULL id,
	CONSTRAINT fiscal_closures_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT fiscal_closures_net_ht_not_null NOT NULL net_ht,
	CONSTRAINT fiscal_closures_net_ttc_not_null NOT NULL net_ttc,
	CONSTRAINT fiscal_closures_orders_count_not_null NOT NULL orders_count,
	CONSTRAINT fiscal_closures_payments_by_mop_not_null NOT NULL payments_by_mop,
	CONSTRAINT fiscal_closures_period_end_not_null NOT NULL period_end,
	CONSTRAINT fiscal_closures_period_start_not_null NOT NULL period_start,
	CONSTRAINT fiscal_closures_period_type_check CHECK (((period_type)::text = ANY ((ARRAY['DAY'::character varying, 'MONTH'::character varying, 'YEAR'::character varying])::text[]))),
	CONSTRAINT fiscal_closures_period_type_not_null NOT NULL period_type,
	CONSTRAINT fiscal_closures_perpetual_total_not_null NOT NULL perpetual_total,
	CONSTRAINT fiscal_closures_pkey PRIMARY KEY (id),
	CONSTRAINT fiscal_closures_previous_hash_not_null NOT NULL previous_hash,
	CONSTRAINT fiscal_closures_receipts_count_not_null NOT NULL receipts_count,
	CONSTRAINT fiscal_closures_refunds_ht_not_null NOT NULL refunds_ht,
	CONSTRAINT fiscal_closures_refunds_ttc_not_null NOT NULL refunds_ttc,
	CONSTRAINT fiscal_closures_sales_ht_not_null NOT NULL sales_ht,
	CONSTRAINT fiscal_closures_sales_ttc_not_null NOT NULL sales_ttc,
	CONSTRAINT fiscal_closures_signature_not_null NOT NULL signature,
	CONSTRAINT fiscal_closures_timezone_not_null NOT NULL timezone,
	CONSTRAINT fiscal_closures_vat_by_rate_not_null NOT NULL vat_by_rate,
	CONSTRAINT uq_fiscal_closures_period UNIQUE (merchant_id, period_type, period_start)
);
CREATE INDEX idx_fiscal_closures_chain_head ON public.fiscal_closures USING btree (merchant_id, closed_at DESC, id DESC);


-- public.floor_areas definition

-- Drop table

-- DROP TABLE public.floor_areas;

CREATE TABLE public.floor_areas (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	floor_id int4 NOT NULL,
	"name" varchar(50) NOT NULL,
	stroke_color varchar(11) NOT NULL,
	color varchar(11) NOT NULL,
	x float4 NOT NULL,
	y float4 NOT NULL,
	points text NOT NULL,
	angle float4 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT floor_areas_angle_not_null NOT NULL angle,
	CONSTRAINT floor_areas_color_not_null NOT NULL color,
	CONSTRAINT floor_areas_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT floor_areas_enabled_not_null NOT NULL enabled,
	CONSTRAINT floor_areas_floor_id_not_null NOT NULL floor_id,
	CONSTRAINT floor_areas_id_not_null NOT NULL id,
	CONSTRAINT floor_areas_name_not_null NOT NULL name,
	CONSTRAINT floor_areas_pkey PRIMARY KEY (id),
	CONSTRAINT floor_areas_points_not_null NOT NULL points,
	CONSTRAINT floor_areas_stroke_color_not_null NOT NULL stroke_color,
	CONSTRAINT floor_areas_x_not_null NOT NULL x,
	CONSTRAINT floor_areas_y_not_null NOT NULL y
);


-- public.floor_obstacles definition

-- Drop table

-- DROP TABLE public.floor_obstacles;

CREATE TABLE public.floor_obstacles (
	id varchar(64) NOT NULL,
	floor_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"type" varchar(32) NOT NULL,
	x float4 DEFAULT 0 NOT NULL,
	y float4 DEFAULT 0 NOT NULL,
	width float4 DEFAULT 60 NOT NULL,
	height float4 DEFAULT 20 NOT NULL,
	angle float4 DEFAULT 0 NOT NULL,
	direction float4 NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT floor_obstacles_angle_not_null NOT NULL angle,
	CONSTRAINT floor_obstacles_created_at_not_null NOT NULL created_at,
	CONSTRAINT floor_obstacles_enabled_not_null NOT NULL enabled,
	CONSTRAINT floor_obstacles_floor_id_not_null NOT NULL floor_id,
	CONSTRAINT floor_obstacles_height_not_null NOT NULL height,
	CONSTRAINT floor_obstacles_id_not_null NOT NULL id,
	CONSTRAINT floor_obstacles_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT floor_obstacles_pkey PRIMARY KEY (id),
	CONSTRAINT floor_obstacles_type_check CHECK (((type)::text = ANY ((ARRAY['wall'::character varying, 'bar'::character varying, 'stairs'::character varying, 'door'::character varying, 'window'::character varying, 'plant'::character varying, 'pillar'::character varying, 'cash_register'::character varying])::text[]))),
	CONSTRAINT floor_obstacles_type_not_null NOT NULL type,
	CONSTRAINT floor_obstacles_width_not_null NOT NULL width,
	CONSTRAINT floor_obstacles_x_not_null NOT NULL x,
	CONSTRAINT floor_obstacles_y_not_null NOT NULL y
);


-- public.floor_plan_revisions definition

-- Drop table

-- DROP TABLE public.floor_plan_revisions;

CREATE TABLE public.floor_plan_revisions (
	merchant_id varchar(64) NOT NULL,
	revision int8 DEFAULT 0 NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT floor_plan_revisions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT floor_plan_revisions_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT floor_plan_revisions_revision_not_null NOT NULL revision,
	CONSTRAINT floor_plan_revisions_updated_at_not_null NOT NULL updated_at
);


-- public.floors definition

-- Drop table

-- DROP TABLE public.floors;

CREATE TABLE public.floors (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(50) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT floors_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT floors_enabled_not_null NOT NULL enabled,
	CONSTRAINT floors_id_not_null NOT NULL id,
	CONSTRAINT floors_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT floors_name_not_null NOT NULL name,
	CONSTRAINT floors_pkey PRIMARY KEY (id)
);


-- public.franchise_members definition

-- Drop table

-- DROP TABLE public.franchise_members;

CREATE TABLE public.franchise_members (
	franchise_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	"role" varchar(16) NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz NULL,
	CONSTRAINT franchise_members_created_at_not_null NOT NULL created_at,
	CONSTRAINT franchise_members_franchise_id_not_null NOT NULL franchise_id,
	CONSTRAINT franchise_members_pkey PRIMARY KEY (franchise_id, user_id),
	CONSTRAINT franchise_members_role_check CHECK (((role)::text = ANY ((ARRAY['owner'::character varying, 'manager'::character varying])::text[]))),
	CONSTRAINT franchise_members_role_not_null NOT NULL role,
	CONSTRAINT franchise_members_user_id_not_null NOT NULL user_id
);
CREATE INDEX franchise_members_user_id_idx ON public.franchise_members USING btree (user_id);


-- public.franchises definition

-- Drop table

-- DROP TABLE public.franchises;

CREATE TABLE public.franchises (
	franchise_id varchar(64) NOT NULL,
	"name" varchar(80) NOT NULL,
	slug varchar(50) NOT NULL,
	logo_url text NULL,
	banner_url text NULL,
	description text NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	brand_color varchar(7) NULL,
	updated_at timestamptz NULL,
	announcement_enabled bool DEFAULT false NOT NULL,
	announcement_text varchar(140) NULL,
	announcement_url varchar(500) NULL,
	announcement_ends_on date NULL,
	CONSTRAINT brands_brand_id_not_null NOT NULL franchise_id,
	CONSTRAINT brands_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT brands_name_not_null NOT NULL name,
	CONSTRAINT brands_slug_not_null NOT NULL slug,
	CONSTRAINT franchises_announcement_enabled_not_null NOT NULL announcement_enabled,
	CONSTRAINT franchises_pkey PRIMARY KEY (franchise_id)
);
CREATE UNIQUE INDEX franchises_slug_key ON public.franchises USING btree (slug);


-- public.goods_receipts definition

-- Drop table

-- DROP TABLE public.goods_receipts;

CREATE TABLE public.goods_receipts (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	supplier varchar(255) NOT NULL,
	product_type varchar(50) NOT NULL,
	batch_number varchar(120) NOT NULL,
	product_temp numeric(5, 2) NOT NULL,
	control_sample varchar(255) NULL,
	quantities_verified bool DEFAULT false NOT NULL,
	non_conformities jsonb NULL,
	"comment" text NULL,
	invoice_url varchar(512) NULL,
	created_by varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT goods_receipts_batch_number_not_null NOT NULL batch_number,
	CONSTRAINT goods_receipts_created_at_not_null NOT NULL created_at,
	CONSTRAINT goods_receipts_created_by_not_null NOT NULL created_by,
	CONSTRAINT goods_receipts_enabled_not_null NOT NULL enabled,
	CONSTRAINT goods_receipts_id_not_null NOT NULL id,
	CONSTRAINT goods_receipts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT goods_receipts_pkey PRIMARY KEY (id),
	CONSTRAINT goods_receipts_product_temp_not_null NOT NULL product_temp,
	CONSTRAINT goods_receipts_product_type_not_null NOT NULL product_type,
	CONSTRAINT goods_receipts_quantities_verified_not_null NOT NULL quantities_verified,
	CONSTRAINT goods_receipts_supplier_not_null NOT NULL supplier,
	CONSTRAINT goods_receipts_updated_at_not_null NOT NULL updated_at
);


-- public.haccp_corrective_actions definition

-- Drop table

-- DROP TABLE public.haccp_corrective_actions;

CREATE TABLE public.haccp_corrective_actions (
	id varchar(64) NOT NULL,
	code varchar(64) NOT NULL,
	"label" varchar(120) NOT NULL,
	description text NULL,
	severity_scope varchar(32) NULL,
	active bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT haccp_corrective_actions_active_not_null NOT NULL active,
	CONSTRAINT haccp_corrective_actions_code_not_null NOT NULL code,
	CONSTRAINT haccp_corrective_actions_created_at_not_null NOT NULL created_at,
	CONSTRAINT haccp_corrective_actions_id_not_null NOT NULL id,
	CONSTRAINT haccp_corrective_actions_label_not_null NOT NULL label,
	CONSTRAINT haccp_corrective_actions_pkey PRIMARY KEY (id),
	CONSTRAINT haccp_corrective_actions_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_haccp_corrective_actions_idx_haccp_corrective_actions_activ ON public.haccp_corrective_actions USING btree (active);
CREATE UNIQUE INDEX uq_haccp_corrective_actions_uq_haccp_corrective_actions_code ON public.haccp_corrective_actions USING btree (code);


-- public.haccp_settings definition

-- Drop table

-- DROP TABLE public.haccp_settings;

CREATE TABLE public.haccp_settings (
	merchant_id varchar(64) NOT NULL,
	temp_entry_required bool DEFAULT false NOT NULL,
	temp_corrective_actions bool DEFAULT false NOT NULL,
	temp_block_past_dates bool DEFAULT false NOT NULL,
	temp_failure_photo_required bool DEFAULT false NOT NULL,
	traceability_product_name bool DEFAULT false NOT NULL,
	traceability_block_past_dates bool DEFAULT false NOT NULL,
	cleaning_photo bool DEFAULT false NOT NULL,
	cleaning_block_past_dates bool DEFAULT false NOT NULL,
	reception_other_products bool DEFAULT false NOT NULL,
	reception_control_sample bool DEFAULT false NOT NULL,
	reception_block_past_dates bool DEFAULT false NOT NULL,
	reception_photo bool DEFAULT false NOT NULL,
	reception_non_conformities bool DEFAULT false NOT NULL,
	oils_block_past_dates bool DEFAULT false NOT NULL,
	oils_polar_compound_rate bool DEFAULT false NOT NULL,
	oils_photo bool DEFAULT false NOT NULL,
	production_block_past_dates bool DEFAULT false NOT NULL,
	production_traceability bool DEFAULT false NOT NULL,
	cooling_block_past_dates bool DEFAULT false NOT NULL,
	freezing_block_past_dates bool DEFAULT false NOT NULL,
	reheating_block_past_dates bool DEFAULT false NOT NULL,
	holding_block_past_dates bool DEFAULT false NOT NULL,
	holding_corrective_actions bool DEFAULT false NOT NULL,
	notif_authorization bool DEFAULT false NOT NULL,
	notif_security bool DEFAULT false NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT haccp_settings_cleaning_block_past_dates_not_null NOT NULL cleaning_block_past_dates,
	CONSTRAINT haccp_settings_cleaning_photo_not_null NOT NULL cleaning_photo,
	CONSTRAINT haccp_settings_cooling_block_past_dates_not_null NOT NULL cooling_block_past_dates,
	CONSTRAINT haccp_settings_created_at_not_null NOT NULL created_at,
	CONSTRAINT haccp_settings_freezing_block_past_dates_not_null NOT NULL freezing_block_past_dates,
	CONSTRAINT haccp_settings_holding_block_past_dates_not_null NOT NULL holding_block_past_dates,
	CONSTRAINT haccp_settings_holding_corrective_actions_not_null NOT NULL holding_corrective_actions,
	CONSTRAINT haccp_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT haccp_settings_notif_authorization_not_null NOT NULL notif_authorization,
	CONSTRAINT haccp_settings_notif_security_not_null NOT NULL notif_security,
	CONSTRAINT haccp_settings_oils_block_past_dates_not_null NOT NULL oils_block_past_dates,
	CONSTRAINT haccp_settings_oils_photo_not_null NOT NULL oils_photo,
	CONSTRAINT haccp_settings_oils_polar_compound_rate_not_null NOT NULL oils_polar_compound_rate,
	CONSTRAINT haccp_settings_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT haccp_settings_production_block_past_dates_not_null NOT NULL production_block_past_dates,
	CONSTRAINT haccp_settings_production_traceability_not_null NOT NULL production_traceability,
	CONSTRAINT haccp_settings_reception_block_past_dates_not_null NOT NULL reception_block_past_dates,
	CONSTRAINT haccp_settings_reception_control_sample_not_null NOT NULL reception_control_sample,
	CONSTRAINT haccp_settings_reception_non_conformities_not_null NOT NULL reception_non_conformities,
	CONSTRAINT haccp_settings_reception_other_products_not_null NOT NULL reception_other_products,
	CONSTRAINT haccp_settings_reception_photo_not_null NOT NULL reception_photo,
	CONSTRAINT haccp_settings_reheating_block_past_dates_not_null NOT NULL reheating_block_past_dates,
	CONSTRAINT haccp_settings_temp_block_past_dates_not_null NOT NULL temp_block_past_dates,
	CONSTRAINT haccp_settings_temp_corrective_actions_not_null NOT NULL temp_corrective_actions,
	CONSTRAINT haccp_settings_temp_entry_required_not_null NOT NULL temp_entry_required,
	CONSTRAINT haccp_settings_temp_failure_photo_required_not_null NOT NULL temp_failure_photo_required,
	CONSTRAINT haccp_settings_traceability_block_past_dates_not_null NOT NULL traceability_block_past_dates,
	CONSTRAINT haccp_settings_traceability_product_name_not_null NOT NULL traceability_product_name,
	CONSTRAINT haccp_settings_updated_at_not_null NOT NULL updated_at
);
CREATE UNIQUE INDEX uq_haccp_settings_uq_haccpsettings_merchant ON public.haccp_settings USING btree (merchant_id);


-- public.haccp_traceability_records definition

-- Drop table

-- DROP TABLE public.haccp_traceability_records;

CREATE TABLE public.haccp_traceability_records (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"comment" text NULL,
	created_by varchar(64) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT haccp_traceability_records_created_at_not_null NOT NULL created_at,
	CONSTRAINT haccp_traceability_records_created_by_not_null NOT NULL created_by,
	CONSTRAINT haccp_traceability_records_enabled_not_null NOT NULL enabled,
	CONSTRAINT haccp_traceability_records_id_not_null NOT NULL id,
	CONSTRAINT haccp_traceability_records_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT haccp_traceability_records_pkey PRIMARY KEY (id),
	CONSTRAINT haccp_traceability_records_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_haccp_traceability_records_idx_haccp_traceability_records_2 ON public.haccp_traceability_records USING btree (merchant_id, created_at);
CREATE INDEX idx_haccp_traceability_records_idx_haccp_traceability_records_m ON public.haccp_traceability_records USING btree (merchant_id);


-- public.holiday_calendar definition

-- Drop table

-- DROP TABLE public.holiday_calendar;

CREATE TABLE public.holiday_calendar (
	id varchar(64) NOT NULL,
	country_code bpchar(2) NOT NULL,
	holiday_date date NOT NULL,
	"label" varchar(150) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT holiday_calendar_country_code_not_null NOT NULL country_code,
	CONSTRAINT holiday_calendar_created_at_not_null NOT NULL created_at,
	CONSTRAINT holiday_calendar_enabled_not_null NOT NULL enabled,
	CONSTRAINT holiday_calendar_holiday_date_not_null NOT NULL holiday_date,
	CONSTRAINT holiday_calendar_id_not_null NOT NULL id,
	CONSTRAINT holiday_calendar_label_not_null NOT NULL label,
	CONSTRAINT holiday_calendar_pkey PRIMARY KEY (id),
	CONSTRAINT holiday_calendar_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_holiday_calendar_idx_holiday_calendar_country ON public.holiday_calendar USING btree (country_code);
CREATE UNIQUE INDEX uq_holiday_calendar_uq_holiday_calendar_country_date ON public.holiday_calendar USING btree (country_code, holiday_date);


-- public.hours_amendments definition

-- Drop table

-- DROP TABLE public.hours_amendments;

CREATE TABLE public.hours_amendments (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	employee_id varchar(64) NOT NULL,
	"type" public."hours_amendments_type_enum" DEFAULT 'permanent'::hours_amendments_type_enum NOT NULL,
	start_date date NOT NULL,
	end_date date NULL,
	new_hours_volume numeric(5, 2) NOT NULL,
	created_by varchar(255) NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT hours_amendments_created_at_not_null NOT NULL created_at,
	CONSTRAINT hours_amendments_employee_id_not_null NOT NULL employee_id,
	CONSTRAINT hours_amendments_enabled_not_null NOT NULL enabled,
	CONSTRAINT hours_amendments_id_not_null NOT NULL id,
	CONSTRAINT hours_amendments_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT hours_amendments_new_hours_volume_not_null NOT NULL new_hours_volume,
	CONSTRAINT hours_amendments_pkey PRIMARY KEY (id),
	CONSTRAINT hours_amendments_start_date_not_null NOT NULL start_date,
	CONSTRAINT hours_amendments_type_not_null NOT NULL type,
	CONSTRAINT hours_amendments_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_hours_amendments_idx_hours_amendments_employee ON public.hours_amendments USING btree (employee_id);
CREATE INDEX idx_hours_amendments_idx_hours_amendments_merchant ON public.hours_amendments USING btree (merchant_id);


-- public.hours_of_operation definition

-- Drop table

-- DROP TABLE public.hours_of_operation;

CREATE TABLE public.hours_of_operation (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	day_of_week_from int4 NOT NULL,
	hour_from time NOT NULL,
	day_of_week_to int4 NOT NULL,
	hour_to time NOT NULL,
	first_booking_time time NULL,
	last_booking_time time NULL,
	booking_capacity int4 DEFAULT 0 NOT NULL,
	valid_from timestamptz NULL,
	valid_to timestamptz NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT hours_of_operation_booking_capacity_not_null NOT NULL booking_capacity,
	CONSTRAINT hours_of_operation_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT hours_of_operation_day_of_week_from_not_null NOT NULL day_of_week_from,
	CONSTRAINT hours_of_operation_day_of_week_to_not_null NOT NULL day_of_week_to,
	CONSTRAINT hours_of_operation_enabled_not_null NOT NULL enabled,
	CONSTRAINT hours_of_operation_hour_from_not_null NOT NULL hour_from,
	CONSTRAINT hours_of_operation_hour_to_not_null NOT NULL hour_to,
	CONSTRAINT hours_of_operation_id_not_null NOT NULL id,
	CONSTRAINT hours_of_operation_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT hours_of_operation_pkey PRIMARY KEY (id)
);


-- public.image_bank definition

-- Drop table

-- DROP TABLE public.image_bank;

CREATE TABLE public.image_bank (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	slug varchar(120) NOT NULL,
	category varchar(40) NOT NULL,
	"name" varchar(160) NOT NULL,
	tags text DEFAULT ''::text NOT NULL,
	format varchar(10) DEFAULT 'square'::character varying NOT NULL,
	image_url text NOT NULL,
	r2_key text NOT NULL,
	content_type varchar(20) NOT NULL,
	width int4 DEFAULT 0 NOT NULL,
	height int4 DEFAULT 0 NOT NULL,
	size_bytes int4 DEFAULT 0 NOT NULL,
	content_hash bpchar(64) NOT NULL,
	"source" varchar(40) DEFAULT ''::character varying NOT NULL,
	license varchar(80) DEFAULT ''::character varying NOT NULL,
	author varchar(160) DEFAULT ''::character varying NOT NULL,
	source_url text DEFAULT ''::text NOT NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT chk_image_bank_format CHECK (((format)::text = ANY ((ARRAY['square'::character varying, 'banner'::character varying])::text[]))),
	CONSTRAINT image_bank_author_not_null NOT NULL author,
	CONSTRAINT image_bank_category_not_null NOT NULL category,
	CONSTRAINT image_bank_content_hash_not_null NOT NULL content_hash,
	CONSTRAINT image_bank_content_type_not_null NOT NULL content_type,
	CONSTRAINT image_bank_created_at_not_null NOT NULL created_at,
	CONSTRAINT image_bank_enabled_not_null NOT NULL enabled,
	CONSTRAINT image_bank_format_not_null NOT NULL format,
	CONSTRAINT image_bank_height_not_null NOT NULL height,
	CONSTRAINT image_bank_id_not_null NOT NULL id,
	CONSTRAINT image_bank_image_url_not_null NOT NULL image_url,
	CONSTRAINT image_bank_license_not_null NOT NULL license,
	CONSTRAINT image_bank_name_not_null NOT NULL name,
	CONSTRAINT image_bank_pkey PRIMARY KEY (id),
	CONSTRAINT image_bank_r2_key_not_null NOT NULL r2_key,
	CONSTRAINT image_bank_size_bytes_not_null NOT NULL size_bytes,
	CONSTRAINT image_bank_slug_not_null NOT NULL slug,
	CONSTRAINT image_bank_sort_order_not_null NOT NULL sort_order,
	CONSTRAINT image_bank_source_not_null NOT NULL source,
	CONSTRAINT image_bank_source_url_not_null NOT NULL source_url,
	CONSTRAINT image_bank_tags_not_null NOT NULL tags,
	CONSTRAINT image_bank_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT image_bank_width_not_null NOT NULL width,
	CONSTRAINT uq_image_bank_slug UNIQUE (slug)
);
CREATE INDEX idx_image_bank_listing ON public.image_bank USING btree (enabled, format, category, sort_order);
CREATE INDEX idx_image_bank_r2_key ON public.image_bank USING btree (r2_key);


-- public.import_attribute_options_mapping definition

-- Drop table

-- DROP TABLE public.import_attribute_options_mapping;

CREATE TABLE public.import_attribute_options_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id int4 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_attribute_options_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_attribute_options_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_attribute_options_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_attribute_options_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_attribute_options_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_attribute_options_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_attribute_options_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_attribute_options_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_attribute_options_mapping_wello_id ON public.import_attribute_options_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX uq_import_attribute_options_mapping_provider_external ON public.import_attribute_options_mapping USING btree (merchant_id, provider, external_id);


-- public.import_attributes_mapping definition

-- Drop table

-- DROP TABLE public.import_attributes_mapping;

CREATE TABLE public.import_attributes_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id varchar(64) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_attributes_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_attributes_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_attributes_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_attributes_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_attributes_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_attributes_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_attributes_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_attributes_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_attributes_mapping_wello_id ON public.import_attributes_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX uq_import_attributes_mapping_provider_external ON public.import_attributes_mapping USING btree (merchant_id, provider, external_id);


-- public.import_categories_mapping definition

-- Drop table

-- DROP TABLE public.import_categories_mapping;

CREATE TABLE public.import_categories_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id int4 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_categories_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_categories_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_categories_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_categories_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_categories_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_categories_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_categories_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_categories_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_categories_mapping_wello_id ON public.import_categories_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX uq_import_categories_mapping_provider_external ON public.import_categories_mapping USING btree (merchant_id, provider, external_id);


-- public.import_component_categories_mapping definition

-- Drop table

-- DROP TABLE public.import_component_categories_mapping;

CREATE TABLE public.import_component_categories_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id int4 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_component_categories_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_component_categories_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_component_categories_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_component_categories_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_component_categories_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_component_categories_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_component_categories_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_component_categories_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_component_categories_mapping_wello_id ON public.import_component_categories_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX uq_import_component_categories_mapping_provider_external ON public.import_component_categories_mapping USING btree (merchant_id, provider, external_id);
COMMENT ON INDEX public.uq_import_component_categories_mapping_provider_external IS 'Clé d''idempotence de l''import. Volontairement sans filtre sur enabled : même sémantique que uq_import_categories_mapping_provider_external (migration 080).';


-- public.import_components_mapping definition

-- Drop table

-- DROP TABLE public.import_components_mapping;

CREATE TABLE public.import_components_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id int4 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_components_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_components_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_components_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_components_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_components_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_components_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_components_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_components_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_components_mapping_wello_id ON public.import_components_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX uq_import_components_mapping_provider_external ON public.import_components_mapping USING btree (merchant_id, provider, external_id);
COMMENT ON INDEX public.uq_import_components_mapping_provider_external IS 'Clé d''idempotence de l''import. Volontairement sans filtre sur enabled : même sémantique que uq_import_categories_mapping_provider_external (migration 080).';


-- public.import_customers_mapping definition

-- Drop table

-- DROP TABLE public.import_customers_mapping;

CREATE TABLE public.import_customers_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id int4 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_customers_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_customers_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_customers_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_customers_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_customers_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_customers_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_customers_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_customers_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_customers_mapping_wello ON public.import_customers_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX ux_import_customers_mapping_ident ON public.import_customers_mapping USING btree (merchant_id, provider, external_id);
COMMENT ON INDEX public.ux_import_customers_mapping_ident IS 'Cle d''idempotence de l''import. Volontairement sans filtre sur enabled : un mapping desactive continue de bloquer un re-import du meme external_id, ce qui evite de recreer un doublon d''un client supprime cote Wello. Reactiver le mapping est une decision explicite.';


-- public.import_products_mapping definition

-- Drop table

-- DROP TABLE public.import_products_mapping;

CREATE TABLE public.import_products_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id int4 NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_products_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_products_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_products_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_products_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_products_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_products_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_products_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_products_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_products_mapping_wello_id ON public.import_products_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX uq_import_products_mapping_provider_external ON public.import_products_mapping USING btree (merchant_id, provider, external_id);


-- public.import_tags_mapping definition

-- Drop table

-- DROP TABLE public.import_tags_mapping;

CREATE TABLE public.import_tags_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	provider varchar(32) NOT NULL,
	external_id varchar(64) NOT NULL,
	wello_id varchar(42) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT import_tags_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT import_tags_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT import_tags_mapping_external_id_not_null NOT NULL external_id,
	CONSTRAINT import_tags_mapping_id_not_null NOT NULL id,
	CONSTRAINT import_tags_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT import_tags_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT import_tags_mapping_provider_not_null NOT NULL provider,
	CONSTRAINT import_tags_mapping_wello_id_not_null NOT NULL wello_id
);
CREATE INDEX idx_import_tags_mapping_wello_id ON public.import_tags_mapping USING btree (merchant_id, wello_id);
CREATE UNIQUE INDEX uq_import_tags_mapping_provider_external ON public.import_tags_mapping USING btree (merchant_id, provider, external_id);


-- public.integration_deliveroo definition

-- Drop table

-- DROP TABLE public.integration_deliveroo;

CREATE TABLE public.integration_deliveroo (
	merchant_id varchar(64) NOT NULL,
	location_id varchar(20) NOT NULL,
	brand_id varchar(150) NOT NULL,
	auto_accept_orders bool DEFAULT false NOT NULL,
	commission_rate int4 DEFAULT 0 NOT NULL,
	preparation_time_minutes int4 DEFAULT 60 NOT NULL,
	last_sync timestamptz NULL,
	synced_items int4 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT integration_deliveroo_auto_accept_orders_not_null NOT NULL auto_accept_orders,
	CONSTRAINT integration_deliveroo_brand_id_not_null NOT NULL brand_id,
	CONSTRAINT integration_deliveroo_commission_rate_not_null NOT NULL commission_rate,
	CONSTRAINT integration_deliveroo_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_deliveroo_location_id_not_null NOT NULL location_id,
	CONSTRAINT integration_deliveroo_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_deliveroo_pkey PRIMARY KEY (merchant_id, location_id),
	CONSTRAINT integration_deliveroo_preparation_time_minutes_not_null NOT NULL preparation_time_minutes,
	CONSTRAINT integration_deliveroo_synced_items_not_null NOT NULL synced_items
);
CREATE INDEX idx_integration_deliveroo_location_id ON public.integration_deliveroo USING btree (location_id);


-- public.integration_deliveroo_attributes_mapping definition

-- Drop table

-- DROP TABLE public.integration_deliveroo_attributes_mapping;

CREATE TABLE public.integration_deliveroo_attributes_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	configurable_attribute_id int4 NOT NULL,
	modifier_group_pos_id varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	location_id varchar(20) NULL,
	CONSTRAINT integration_deliveroo_attrib_configurable_attribute_id_not_null NOT NULL configurable_attribute_id,
	CONSTRAINT integration_deliveroo_attributes_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_deliveroo_attributes_mapping_id_not_null NOT NULL id,
	CONSTRAINT integration_deliveroo_attributes_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_deliveroo_attributes_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT integration_deliveroo_attributes_modifier_group_pos_id_not_null NOT NULL modifier_group_pos_id
);
CREATE INDEX idx_idr_attributes_mapping_location_id ON public.integration_deliveroo_attributes_mapping USING btree (merchant_id, location_id);
CREATE UNIQUE INDEX uq_integration_deliveroo_attributes_mapping_unique_mapping ON public.integration_deliveroo_attributes_mapping USING btree (merchant_id, modifier_group_pos_id);


-- public.integration_deliveroo_components_mapping definition

-- Drop table

-- DROP TABLE public.integration_deliveroo_components_mapping;

CREATE TABLE public.integration_deliveroo_components_mapping (
	id int4 NOT NULL,
	item_id varchar(50) NOT NULL,
	component_id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	location_id varchar(20) NULL,
	CONSTRAINT integration_deliveroo_components_mapping_component_id_not_null NOT NULL component_id,
	CONSTRAINT integration_deliveroo_components_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT integration_deliveroo_components_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_deliveroo_components_mapping_id_not_null NOT NULL id,
	CONSTRAINT integration_deliveroo_components_mapping_item_id_not_null NOT NULL item_id,
	CONSTRAINT integration_deliveroo_components_mapping_merchant_id_not_null NOT NULL merchant_id
);
CREATE INDEX idx_idr_components_mapping_location_id ON public.integration_deliveroo_components_mapping USING btree (merchant_id, location_id);


-- public.integration_deliveroo_options_mapping definition

-- Drop table

-- DROP TABLE public.integration_deliveroo_options_mapping;

CREATE TABLE public.integration_deliveroo_options_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	configurable_attribute_option_id int4 NOT NULL,
	item_id varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	location_id varchar(20) NULL,
	CONSTRAINT integration_deliveroo_optio_configurable_attribute_opt_not_null NOT NULL configurable_attribute_option_id,
	CONSTRAINT integration_deliveroo_options_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_deliveroo_options_mapping_id_not_null NOT NULL id,
	CONSTRAINT integration_deliveroo_options_mapping_item_id_not_null NOT NULL item_id,
	CONSTRAINT integration_deliveroo_options_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_deliveroo_options_mapping_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_idr_options_mapping_location_id ON public.integration_deliveroo_options_mapping USING btree (merchant_id, location_id);
CREATE UNIQUE INDEX uq_integration_deliveroo_options_mapping_unique_mapping ON public.integration_deliveroo_options_mapping USING btree (merchant_id, item_id);


-- public.integration_deliveroo_products_mapping definition

-- Drop table

-- DROP TABLE public.integration_deliveroo_products_mapping;

CREATE TABLE public.integration_deliveroo_products_mapping (
	item_id varchar(50) NOT NULL,
	item_name varchar(50) NOT NULL,
	product_id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	location_id varchar(20) NULL,
	CONSTRAINT integration_deliveroo_products_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT integration_deliveroo_products_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_deliveroo_products_mapping_item_id_not_null NOT NULL item_id,
	CONSTRAINT integration_deliveroo_products_mapping_item_name_not_null NOT NULL item_name,
	CONSTRAINT integration_deliveroo_products_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_deliveroo_products_mapping_pkey PRIMARY KEY (item_id, product_id, merchant_id),
	CONSTRAINT integration_deliveroo_products_mapping_product_id_not_null NOT NULL product_id
);
CREATE INDEX idx_idr_products_mapping_location_id ON public.integration_deliveroo_products_mapping USING btree (merchant_id, location_id);


-- public.integration_uber_direct definition

-- Drop table

-- DROP TABLE public.integration_uber_direct;

CREATE TABLE public.integration_uber_direct (
	merchant_id varchar(64) NOT NULL,
	bearer_token text NULL,
	customer_id text NOT NULL,
	client_id text NOT NULL,
	client_secret text NOT NULL,
	external_store_id varchar(50) NULL,
	CONSTRAINT integration_uber_direct_client_id_not_null NOT NULL client_id,
	CONSTRAINT integration_uber_direct_client_secret_not_null NOT NULL client_secret,
	CONSTRAINT integration_uber_direct_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT integration_uber_direct_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_uber_direct_pkey PRIMARY KEY (merchant_id)
);


-- public.integration_uber_eats definition

-- Drop table

-- DROP TABLE public.integration_uber_eats;

CREATE TABLE public.integration_uber_eats (
	merchant_id varchar(64) NOT NULL,
	store_id varchar(150) NOT NULL,
	pos_provisioning_token text NULL,
	pos_provisionning_refresh_token text NOT NULL,
	pos_provisionning_token_expiration_date timestamptz NOT NULL,
	estimated_preparation_time varchar(10) DEFAULT '30'::character varying NOT NULL,
	last_estimated_preparation_time varchar(10) DEFAULT '30'::character varying NOT NULL,
	delay_until timestamptz NULL,
	delay_duration int4 NOT NULL,
	closed_until timestamptz NULL,
	auto_accept_orders bool NOT NULL,
	bearer_token text NULL,
	refresh_token text NULL,
	bearer_token_expiration_date timestamptz NULL,
	expires_at timestamptz NULL,
	enabled bool DEFAULT false NOT NULL,
	unlink_date timestamptz NULL,
	commission_rate int4 DEFAULT 0 NOT NULL,
	last_sync timestamptz NULL,
	synced_items int4 DEFAULT 0 NOT NULL,
	CONSTRAINT integration_uber_eats_auto_accept_orders_not_null NOT NULL auto_accept_orders,
	CONSTRAINT integration_uber_eats_commission_rate_not_null NOT NULL commission_rate,
	CONSTRAINT integration_uber_eats_delay_duration_not_null NOT NULL delay_duration,
	CONSTRAINT integration_uber_eats_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_uber_eats_estimated_preparation_time_not_null NOT NULL estimated_preparation_time,
	CONSTRAINT integration_uber_eats_last_estimated_preparation_time_not_null NOT NULL last_estimated_preparation_time,
	CONSTRAINT integration_uber_eats_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_uber_eats_pkey PRIMARY KEY (merchant_id, store_id),
	CONSTRAINT integration_uber_eats_pos_provisionning_refresh_token_not_null NOT NULL pos_provisionning_refresh_token,
	CONSTRAINT integration_uber_eats_pos_provisionning_token_expirati_not_null NOT NULL pos_provisionning_token_expiration_date,
	CONSTRAINT integration_uber_eats_store_id_not_null NOT NULL store_id,
	CONSTRAINT integration_uber_eats_synced_items_not_null NOT NULL synced_items
);
CREATE INDEX idx_integration_uber_eats_store_id ON public.integration_uber_eats USING btree (store_id);


-- public.integration_uber_eats_attributes_mapping definition

-- Drop table

-- DROP TABLE public.integration_uber_eats_attributes_mapping;

CREATE TABLE public.integration_uber_eats_attributes_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	configurable_attribute_id varchar(64) NOT NULL,
	modifier_group_id varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	store_id varchar(150) NULL,
	CONSTRAINT integration_uber_eats_attrib_configurable_attribute_id_not_null NOT NULL configurable_attribute_id,
	CONSTRAINT integration_uber_eats_attributes_map_modifier_group_id_not_null NOT NULL modifier_group_id,
	CONSTRAINT integration_uber_eats_attributes_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_uber_eats_attributes_mapping_id_not_null NOT NULL id,
	CONSTRAINT integration_uber_eats_attributes_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_uber_eats_attributes_mapping_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_iue_attributes_mapping_store_id ON public.integration_uber_eats_attributes_mapping USING btree (merchant_id, store_id);
CREATE UNIQUE INDEX uq_integration_uber_eats_attributes_mapping_unique_mapping ON public.integration_uber_eats_attributes_mapping USING btree (merchant_id, modifier_group_id);


-- public.integration_uber_eats_components_mapping definition

-- Drop table

-- DROP TABLE public.integration_uber_eats_components_mapping;

CREATE TABLE public.integration_uber_eats_components_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	item_id varchar(50) NOT NULL,
	component_id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	store_id varchar(150) NULL,
	CONSTRAINT integration_uber_eats_components_mapping_component_id_not_null NOT NULL component_id,
	CONSTRAINT integration_uber_eats_components_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT integration_uber_eats_components_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_uber_eats_components_mapping_id_not_null NOT NULL id,
	CONSTRAINT integration_uber_eats_components_mapping_item_id_not_null NOT NULL item_id,
	CONSTRAINT integration_uber_eats_components_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_uber_eats_components_mapping_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_iue_components_mapping_store_id ON public.integration_uber_eats_components_mapping USING btree (merchant_id, store_id);


-- public.integration_uber_eats_options_mapping definition

-- Drop table

-- DROP TABLE public.integration_uber_eats_options_mapping;

CREATE TABLE public.integration_uber_eats_options_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	configurable_attribute_option_id int4 NOT NULL,
	item_id varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	store_id varchar(150) NULL,
	CONSTRAINT integration_uber_eats_optio_configurable_attribute_opt_not_null NOT NULL configurable_attribute_option_id,
	CONSTRAINT integration_uber_eats_options_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_uber_eats_options_mapping_id_not_null NOT NULL id,
	CONSTRAINT integration_uber_eats_options_mapping_item_id_not_null NOT NULL item_id,
	CONSTRAINT integration_uber_eats_options_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_uber_eats_options_mapping_pkey PRIMARY KEY (id)
);
CREATE INDEX idx_iue_options_mapping_store_id ON public.integration_uber_eats_options_mapping USING btree (merchant_id, store_id);
CREATE UNIQUE INDEX uq_integration_uber_eats_options_mapping_unique_mapping ON public.integration_uber_eats_options_mapping USING btree (merchant_id, item_id);


-- public.integration_uber_eats_products_mapping definition

-- Drop table

-- DROP TABLE public.integration_uber_eats_products_mapping;

CREATE TABLE public.integration_uber_eats_products_mapping (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	item_id varchar(50) NOT NULL,
	product_id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	deletion_date timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	store_id varchar(150) NULL,
	CONSTRAINT integration_uber_eats_products_mapping_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT integration_uber_eats_products_mapping_enabled_not_null NOT NULL enabled,
	CONSTRAINT integration_uber_eats_products_mapping_id_not_null NOT NULL id,
	CONSTRAINT integration_uber_eats_products_mapping_item_id_not_null NOT NULL item_id,
	CONSTRAINT integration_uber_eats_products_mapping_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT integration_uber_eats_products_mapping_pkey PRIMARY KEY (id),
	CONSTRAINT integration_uber_eats_products_mapping_product_id_not_null NOT NULL product_id
);
CREATE INDEX idx_iue_products_mapping_store_id ON public.integration_uber_eats_products_mapping USING btree (merchant_id, store_id);


-- public.integration_uber_eats_reports definition

-- Drop table

-- DROP TABLE public.integration_uber_eats_reports;

CREATE TABLE public.integration_uber_eats_reports (
	workflow_id varchar(255) NOT NULL,
	report_type varchar(60) NOT NULL,
	store_id varchar(150) NOT NULL,
	start_date date NOT NULL,
	end_date date NOT NULL,
	download_url text NULL,
	creation_date timestamptz NOT NULL,
	CONSTRAINT integration_uber_eats_reports_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT integration_uber_eats_reports_end_date_not_null NOT NULL end_date,
	CONSTRAINT integration_uber_eats_reports_pkey PRIMARY KEY (workflow_id),
	CONSTRAINT integration_uber_eats_reports_report_type_not_null NOT NULL report_type,
	CONSTRAINT integration_uber_eats_reports_start_date_not_null NOT NULL start_date,
	CONSTRAINT integration_uber_eats_reports_store_id_not_null NOT NULL store_id,
	CONSTRAINT integration_uber_eats_reports_workflow_id_not_null NOT NULL workflow_id
);


-- public.invoice_counters definition

-- Drop table

-- DROP TABLE public.invoice_counters;

CREATE TABLE public.invoice_counters (
	series varchar(16) NOT NULL,
	"year" int4 NOT NULL,
	last_number int4 DEFAULT 0 NOT NULL,
	CONSTRAINT invoice_counters_last_number_not_null NOT NULL last_number,
	CONSTRAINT invoice_counters_pkey PRIMARY KEY (series, year),
	CONSTRAINT invoice_counters_series_not_null NOT NULL series,
	CONSTRAINT invoice_counters_year_not_null NOT NULL year
);


-- public.invoices definition

-- Drop table

-- DROP TABLE public.invoices;

CREATE TABLE public.invoices (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	invoice_id varchar(50) NULL,
	merchant_id varchar(64) NOT NULL,
	order_id int4 NOT NULL,
	customer_email varchar(100) NOT NULL,
	CONSTRAINT invoices_customer_email_not_null NOT NULL customer_email,
	CONSTRAINT invoices_id_not_null NOT NULL id,
	CONSTRAINT invoices_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT invoices_order_id_not_null NOT NULL order_id,
	CONSTRAINT invoices_pkey PRIMARY KEY (id)
);


-- public.kiosk_device_tokens definition

-- Drop table

-- DROP TABLE public.kiosk_device_tokens;

CREATE TABLE public.kiosk_device_tokens (
	id varchar(64) NOT NULL,
	new_id varchar(64) NULL,
	kiosk_id varchar(64) NOT NULL,
	new_kiosk_id varchar(64) NULL,
	token_hash varchar(64) NOT NULL,
	expires_at timestamptz NOT NULL,
	revoked_at timestamptz NULL,
	last_used_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT kiosk_device_tokens_created_at_not_null NOT NULL created_at,
	CONSTRAINT kiosk_device_tokens_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT kiosk_device_tokens_id_not_null NOT NULL id,
	CONSTRAINT kiosk_device_tokens_kiosk_id_not_null NOT NULL kiosk_id,
	CONSTRAINT kiosk_device_tokens_token_hash_not_null NOT NULL token_hash
);
CREATE UNIQUE INDEX uq_kiosk_device_tokens_idx_device_token_hash ON public.kiosk_device_tokens USING btree (token_hash);


-- public.kiosk_enrollment_codes definition

-- Drop table

-- DROP TABLE public.kiosk_enrollment_codes;

CREATE TABLE public.kiosk_enrollment_codes (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	code_hash varchar(64) NOT NULL,
	kiosk_id varchar(64) NULL,
	expires_at timestamptz NOT NULL,
	used_at timestamptz NULL,
	created_by_user_id varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT kiosk_enrollment_codes_code_hash_not_null NOT NULL code_hash,
	CONSTRAINT kiosk_enrollment_codes_created_at_not_null NOT NULL created_at,
	CONSTRAINT kiosk_enrollment_codes_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT kiosk_enrollment_codes_id_not_null NOT NULL id,
	CONSTRAINT kiosk_enrollment_codes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT kiosk_enrollment_codes_pkey PRIMARY KEY (id)
);


-- public.kiosk_events definition

-- Drop table

-- DROP TABLE public.kiosk_events;

CREATE TABLE public.kiosk_events (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	event_type varchar(32) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	kiosk_id varchar(64) NOT NULL,
	session_id uuid NOT NULL,
	elapsed_ms int4 NULL,
	product_id varchar(64) NULL,
	amount_cents int4 NULL,
	detail varchar(32) NULL,
	step varchar(32) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT kiosk_events_created_at_not_null NOT NULL created_at,
	CONSTRAINT kiosk_events_event_type_not_null NOT NULL event_type,
	CONSTRAINT kiosk_events_id_not_null NOT NULL id,
	CONSTRAINT kiosk_events_kiosk_id_not_null NOT NULL kiosk_id,
	CONSTRAINT kiosk_events_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT kiosk_events_pkey PRIMARY KEY (id),
	CONSTRAINT kiosk_events_session_id_not_null NOT NULL session_id,
	CONSTRAINT kiosk_events_type_check CHECK (((event_type)::text = ANY ((ARRAY['session_start'::character varying, 'fulfillment_chosen'::character varying, 'product_view'::character varying, 'add_to_cart'::character varying, 'summary_view'::character varying, 'payment_start'::character varying, 'payment_failed'::character varying, 'order_created'::character varying, 'session_abandoned'::character varying])::text[])))
);
CREATE INDEX kiosk_events_created_at_idx ON public.kiosk_events USING btree (created_at);
CREATE INDEX kiosk_events_merchant_idx ON public.kiosk_events USING btree (merchant_id, created_at);


-- public.kiosk_marketing_media definition

-- Drop table

-- DROP TABLE public.kiosk_marketing_media;

CREATE TABLE public.kiosk_marketing_media (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	kind varchar(10) NOT NULL,
	url text NOT NULL,
	duration_seconds int4 NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz NULL,
	CONSTRAINT kiosk_marketing_media_created_at_not_null NOT NULL created_at,
	CONSTRAINT kiosk_marketing_media_duration_check CHECK (((duration_seconds >= 3) AND (duration_seconds <= 120))),
	CONSTRAINT kiosk_marketing_media_id_not_null NOT NULL id,
	CONSTRAINT kiosk_marketing_media_kind_check CHECK (((kind)::text = ANY ((ARRAY['image'::character varying, 'video'::character varying])::text[]))),
	CONSTRAINT kiosk_marketing_media_kind_not_null NOT NULL kind,
	CONSTRAINT kiosk_marketing_media_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT kiosk_marketing_media_pkey PRIMARY KEY (id),
	CONSTRAINT kiosk_marketing_media_sort_order_not_null NOT NULL sort_order,
	CONSTRAINT kiosk_marketing_media_url_not_null NOT NULL url
);
CREATE INDEX idx_kiosk_marketing_media_merchant ON public.kiosk_marketing_media USING btree (merchant_id, sort_order);


-- public.kiosk_settings definition

-- Drop table

-- DROP TABLE public.kiosk_settings;

CREATE TABLE public.kiosk_settings (
	merchant_id varchar(64) NOT NULL,
	fulfillment_dine_in bool DEFAULT true NOT NULL,
	fulfillment_take_away bool DEFAULT true NOT NULL,
	force_fulfillment_type varchar(20) NULL,
	pager_number_required bool DEFAULT false NOT NULL,
	show_allergens bool DEFAULT true NOT NULL,
	inactivity_timeout_sec int4 DEFAULT 90 NOT NULL,
	upsell_enabled bool DEFAULT true NOT NULL,
	pay_at_counter_enabled bool DEFAULT true NOT NULL,
	variable_fees numeric(10, 4) DEFAULT 0.0070 NOT NULL,
	fixed_fees int4 DEFAULT 15 NOT NULL,
	card_payment_enabled bool DEFAULT false NOT NULL,
	logo_url varchar(500) NULL,
	idle_image_url varchar(500) NULL,
	idle_video_url varchar(500) NULL,
	primary_color varchar(7) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz NULL,
	show_promo_badge bool DEFAULT true NOT NULL,
	card_payment_pos_toggle bool DEFAULT false NOT NULL,
	card_payment_closed_at timestamptz NULL,
	marketing_ribbon_enabled bool DEFAULT false NOT NULL,
	marketing_default_duration_seconds int4 DEFAULT 10 NOT NULL,
	CONSTRAINT kiosk_settings_card_payment_enabled_not_null NOT NULL card_payment_enabled,
	CONSTRAINT kiosk_settings_card_payment_pos_toggle_not_null NOT NULL card_payment_pos_toggle,
	CONSTRAINT kiosk_settings_created_at_not_null NOT NULL created_at,
	CONSTRAINT kiosk_settings_fixed_fees_not_null NOT NULL fixed_fees,
	CONSTRAINT kiosk_settings_fulfillment_dine_in_not_null NOT NULL fulfillment_dine_in,
	CONSTRAINT kiosk_settings_fulfillment_take_away_not_null NOT NULL fulfillment_take_away,
	CONSTRAINT kiosk_settings_inactivity_timeout_sec_not_null NOT NULL inactivity_timeout_sec,
	CONSTRAINT kiosk_settings_marketing_default_duration_check CHECK (((marketing_default_duration_seconds >= 3) AND (marketing_default_duration_seconds <= 120))),
	CONSTRAINT kiosk_settings_marketing_default_duration_seconds_not_null NOT NULL marketing_default_duration_seconds,
	CONSTRAINT kiosk_settings_marketing_ribbon_enabled_not_null NOT NULL marketing_ribbon_enabled,
	CONSTRAINT kiosk_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT kiosk_settings_pager_number_required_not_null NOT NULL pager_number_required,
	CONSTRAINT kiosk_settings_pay_at_counter_enabled_not_null NOT NULL pay_at_counter_enabled,
	CONSTRAINT kiosk_settings_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT kiosk_settings_show_allergens_not_null NOT NULL show_allergens,
	CONSTRAINT kiosk_settings_show_promo_badge_not_null NOT NULL show_promo_badge,
	CONSTRAINT kiosk_settings_upsell_enabled_not_null NOT NULL upsell_enabled,
	CONSTRAINT kiosk_settings_variable_fees_not_null NOT NULL variable_fees
);


-- public.kiosks definition

-- Drop table

-- DROP TABLE public.kiosks;

CREATE TABLE public.kiosks (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(100) NOT NULL,
	location_id varchar(64) NULL,
	status public."kiosks_status_enum" DEFAULT 'pending'::kiosks_status_enum NOT NULL,
	app_version varchar(20) NULL,
	hardware_model varchar(100) NULL,
	admin_pin_encrypted bytea NULL,
	os_version varchar(120) NULL,
	last_heartbeat_at timestamptz NULL,
	last_ip varchar(45) NULL,
	last_error text NULL,
	last_error_at timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz NULL,
	device_id varchar(191) DEFAULT NULL::character varying NULL,
	stripe_reader_id varchar(255) NULL,
	stripe_reader_label varchar(255) NULL,
	stripe_reader_serial varchar(255) NULL,
	version_code int4 NULL,
	CONSTRAINT kiosks_created_at_not_null NOT NULL created_at,
	CONSTRAINT kiosks_enabled_not_null NOT NULL enabled,
	CONSTRAINT kiosks_id_not_null NOT NULL id,
	CONSTRAINT kiosks_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT kiosks_name_not_null NOT NULL name,
	CONSTRAINT kiosks_pkey PRIMARY KEY (id),
	CONSTRAINT kiosks_status_not_null NOT NULL status
);
CREATE UNIQUE INDEX uq_kiosks_stripe_reader_id ON public.kiosks USING btree (stripe_reader_id) WHERE (stripe_reader_id IS NOT NULL);


-- public.labels definition

-- Drop table

-- DROP TABLE public.labels;

CREATE TABLE public.labels (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	label_value varchar(20) NOT NULL,
	label_type varchar(20) NOT NULL,
	lang varchar(5) NOT NULL,
	"label" varchar(150) NOT NULL,
	CONSTRAINT labels_id_not_null NOT NULL id,
	CONSTRAINT labels_label_not_null NOT NULL label,
	CONSTRAINT labels_label_type_not_null NOT NULL label_type,
	CONSTRAINT labels_label_value_not_null NOT NULL label_value,
	CONSTRAINT labels_lang_not_null NOT NULL lang,
	CONSTRAINT labels_pkey PRIMARY KEY (id)
);


-- public.labor_rules definition

-- Drop table

-- DROP TABLE public.labor_rules;

CREATE TABLE public.labor_rules (
	country_code bpchar(2) NOT NULL,
	"label" varchar(120) NOT NULL,
	min_daily_rest_hours numeric(4, 2) DEFAULT 11.00 NOT NULL,
	min_break_minutes int4 DEFAULT 45 NOT NULL,
	night_shift_start time DEFAULT '22:00:00'::time without time zone NOT NULL,
	night_shift_end time DEFAULT '06:00:00'::time without time zone NOT NULL,
	night_shift_multiplier numeric(4, 2) DEFAULT 1.25 NOT NULL,
	holiday_multiplier numeric(4, 2) DEFAULT 2.00 NOT NULL,
	max_weekly_hours numeric(5, 2) DEFAULT 48.00 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT labor_rules_country_code_not_null NOT NULL country_code,
	CONSTRAINT labor_rules_created_at_not_null NOT NULL created_at,
	CONSTRAINT labor_rules_enabled_not_null NOT NULL enabled,
	CONSTRAINT labor_rules_holiday_multiplier_not_null NOT NULL holiday_multiplier,
	CONSTRAINT labor_rules_label_not_null NOT NULL label,
	CONSTRAINT labor_rules_max_weekly_hours_not_null NOT NULL max_weekly_hours,
	CONSTRAINT labor_rules_min_break_minutes_not_null NOT NULL min_break_minutes,
	CONSTRAINT labor_rules_min_daily_rest_hours_not_null NOT NULL min_daily_rest_hours,
	CONSTRAINT labor_rules_night_shift_end_not_null NOT NULL night_shift_end,
	CONSTRAINT labor_rules_night_shift_multiplier_not_null NOT NULL night_shift_multiplier,
	CONSTRAINT labor_rules_night_shift_start_not_null NOT NULL night_shift_start,
	CONSTRAINT labor_rules_pkey PRIMARY KEY (country_code),
	CONSTRAINT labor_rules_updated_at_not_null NOT NULL updated_at
);


-- public.locations definition

-- Drop table

-- DROP TABLE public.locations;

CREATE TABLE public.locations (
	location_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	location_name varchar(20) NOT NULL,
	location_desc varchar(20) NULL,
	location_order int4 DEFAULT 0 NOT NULL,
	seats int4 NOT NULL,
	floor_id int4 NULL,
	shape varchar(20) NULL,
	x float4 NULL,
	current_x float4 NULL,
	y float4 NULL,
	current_y float4 NULL,
	width float4 NULL,
	current_width float4 NULL,
	height float4 NULL,
	current_height float4 NULL,
	angle float4 NULL,
	enabled bool DEFAULT true NOT NULL,
	"attributes" jsonb NULL,
	CONSTRAINT locations_enabled_not_null NOT NULL enabled,
	CONSTRAINT locations_location_id_not_null NOT NULL location_id,
	CONSTRAINT locations_location_name_not_null NOT NULL location_name,
	CONSTRAINT locations_location_order_not_null NOT NULL location_order,
	CONSTRAINT locations_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT locations_pkey PRIMARY KEY (location_id),
	CONSTRAINT locations_seats_not_null NOT NULL seats
);


-- public.loyalty_messages definition

-- Drop table

-- DROP TABLE public.loyalty_messages;

CREATE TABLE public.loyalty_messages (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id varchar(30) NOT NULL,
	kind varchar(20) NOT NULL,
	channel varchar(10) NULL,
	status varchar(30) NOT NULL,
	reward_ids text DEFAULT ''::text NOT NULL,
	"token" varchar(64) NOT NULL,
	provider_message_id varchar(255) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	sent_at timestamptz NULL,
	CONSTRAINT chk_loyalty_messages_channel CHECK (((channel IS NULL) OR ((channel)::text = ANY ((ARRAY['sms'::character varying, 'email'::character varying])::text[])))),
	CONSTRAINT chk_loyalty_messages_kind CHECK (((kind)::text = ANY ((ARRAY['announcement'::character varying, 'reminder'::character varying])::text[]))),
	CONSTRAINT chk_loyalty_messages_status CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'sent'::character varying, 'failed'::character varying, 'skipped_no_consent'::character varying, 'skipped_no_contact'::character varying])::text[]))),
	CONSTRAINT loyalty_messages_created_at_not_null NOT NULL created_at,
	CONSTRAINT loyalty_messages_customer_id_not_null NOT NULL customer_id,
	CONSTRAINT loyalty_messages_id_not_null NOT NULL id,
	CONSTRAINT loyalty_messages_kind_not_null NOT NULL kind,
	CONSTRAINT loyalty_messages_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT loyalty_messages_pkey PRIMARY KEY (id),
	CONSTRAINT loyalty_messages_reward_ids_not_null NOT NULL reward_ids,
	CONSTRAINT loyalty_messages_status_not_null NOT NULL status,
	CONSTRAINT loyalty_messages_token_not_null NOT NULL token,
	CONSTRAINT uq_loyalty_messages_token UNIQUE (token)
);
CREATE INDEX idx_loyalty_messages_customer ON public.loyalty_messages USING btree (merchant_id, customer_id, created_at);


-- public.marketing_categories definition

-- Drop table

-- DROP TABLE public.marketing_categories;

CREATE TABLE public.marketing_categories (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(191) NOT NULL,
	display_order int4 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	available bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	image_url varchar(512) NULL,
	CONSTRAINT marketing_categories_available_not_null NOT NULL available,
	CONSTRAINT marketing_categories_created_at_not_null NOT NULL created_at,
	CONSTRAINT marketing_categories_display_order_not_null NOT NULL display_order,
	CONSTRAINT marketing_categories_enabled_not_null NOT NULL enabled,
	CONSTRAINT marketing_categories_id_not_null NOT NULL id,
	CONSTRAINT marketing_categories_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT marketing_categories_name_not_null NOT NULL name,
	CONSTRAINT marketing_categories_pkey PRIMARY KEY (id),
	CONSTRAINT marketing_categories_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_marketing_categories_idx_marketing_categories_merchant_enab ON public.marketing_categories USING btree (merchant_id, enabled, display_order);
CREATE UNIQUE INDEX uq_marketing_categories_uq_marketing_categories_merchant_name ON public.marketing_categories USING btree (merchant_id, name);


-- public.marketplace_item_states definition

-- Drop table

-- DROP TABLE public.marketplace_item_states;

CREATE TABLE public.marketplace_item_states (
	platform varchar(20) NOT NULL,
	merchant_id varchar(20) NOT NULL,
	location_id varchar(150) NOT NULL,
	item_id varchar(100) NOT NULL,
	state varchar(20) NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT marketplace_item_states_item_id_not_null NOT NULL item_id,
	CONSTRAINT marketplace_item_states_location_id_not_null NOT NULL location_id,
	CONSTRAINT marketplace_item_states_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT marketplace_item_states_pkey PRIMARY KEY (platform, merchant_id, location_id, item_id),
	CONSTRAINT marketplace_item_states_platform_not_null NOT NULL platform,
	CONSTRAINT marketplace_item_states_state_not_null NOT NULL state,
	CONSTRAINT marketplace_item_states_updated_at_not_null NOT NULL updated_at
);


-- public.marketplace_menu_syncs definition

-- Drop table

-- DROP TABLE public.marketplace_menu_syncs;

CREATE TABLE public.marketplace_menu_syncs (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	platform varchar(20) NOT NULL,
	merchant_id varchar(20) NOT NULL,
	location_id varchar(50) NOT NULL,
	brand_id varchar(100) NULL,
	menu_id varchar(100) NOT NULL,
	origin varchar(30) NOT NULL,
	api_version varchar(5) NOT NULL,
	status varchar(20) NOT NULL,
	fingerprint varchar(64) NULL,
	item_count int4 DEFAULT 0 NOT NULL,
	item_ids jsonb NULL,
	job_id varchar(100) NULL,
	http_status int4 NULL,
	"error" text NULL,
	warnings jsonb NULL,
	upload_errors jsonb NULL,
	availability_status varchar(20) NULL,
	availability_error text NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	sent_at timestamptz NULL,
	finished_at timestamptz NULL,
	availability_applied_at timestamptz NULL,
	CONSTRAINT marketplace_menu_syncs_api_version_not_null NOT NULL api_version,
	CONSTRAINT marketplace_menu_syncs_created_at_not_null NOT NULL created_at,
	CONSTRAINT marketplace_menu_syncs_id_not_null NOT NULL id,
	CONSTRAINT marketplace_menu_syncs_item_count_not_null NOT NULL item_count,
	CONSTRAINT marketplace_menu_syncs_location_id_not_null NOT NULL location_id,
	CONSTRAINT marketplace_menu_syncs_menu_id_not_null NOT NULL menu_id,
	CONSTRAINT marketplace_menu_syncs_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT marketplace_menu_syncs_origin_not_null NOT NULL origin,
	CONSTRAINT marketplace_menu_syncs_pkey PRIMARY KEY (id),
	CONSTRAINT marketplace_menu_syncs_platform_not_null NOT NULL platform,
	CONSTRAINT marketplace_menu_syncs_status_not_null NOT NULL status
);
CREATE INDEX idx_marketplace_menu_syncs_account ON public.marketplace_menu_syncs USING btree (platform, merchant_id, location_id, id DESC);
CREATE INDEX idx_marketplace_menu_syncs_pending ON public.marketplace_menu_syncs USING btree (platform, location_id, menu_id, id DESC) WHERE ((status)::text = ANY ((ARRAY['sending'::character varying, 'processing'::character varying])::text[]));


-- public.marketplace_sync_state definition

-- Drop table

-- DROP TABLE public.marketplace_sync_state;

CREATE TABLE public.marketplace_sync_state (
	platform varchar(20) NOT NULL,
	merchant_id varchar(20) NOT NULL,
	location_id varchar(50) NOT NULL,
	next_check_at timestamptz NULL,
	check_kind varchar(20) NULL,
	check_attempts int4 DEFAULT 0 NOT NULL,
	menu_dirty_since timestamptz NULL,
	opening_hours jsonb NULL,
	time_zone varchar(64) NULL,
	opening_refreshed_at timestamptz NULL,
	last_check_at timestamptz NULL,
	last_error text NULL,
	CONSTRAINT marketplace_sync_state_check_attempts_not_null NOT NULL check_attempts,
	CONSTRAINT marketplace_sync_state_location_id_not_null NOT NULL location_id,
	CONSTRAINT marketplace_sync_state_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT marketplace_sync_state_pkey PRIMARY KEY (platform, merchant_id, location_id),
	CONSTRAINT marketplace_sync_state_platform_not_null NOT NULL platform
);
CREATE INDEX idx_marketplace_sync_state_dirty ON public.marketplace_sync_state USING btree (menu_dirty_since) WHERE (menu_dirty_since IS NOT NULL);
CREATE INDEX idx_marketplace_sync_state_due ON public.marketplace_sync_state USING btree (next_check_at) WHERE (next_check_at IS NOT NULL);


-- public.menu_import_ai_credits definition

-- Drop table

-- DROP TABLE public.menu_import_ai_credits;

CREATE TABLE public.menu_import_ai_credits (
	merchant_id varchar(64) NOT NULL,
	credits int4 NOT NULL,
	updated_by varchar(64) NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT menu_import_ai_credits_credits_check CHECK ((credits >= 0)),
	CONSTRAINT menu_import_ai_credits_credits_not_null NOT NULL credits,
	CONSTRAINT menu_import_ai_credits_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT menu_import_ai_credits_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT menu_import_ai_credits_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT menu_import_ai_credits_updated_by_not_null NOT NULL updated_by
);


-- public.menu_import_drafts definition

-- Drop table

-- DROP TABLE public.menu_import_drafts;

CREATE TABLE public.menu_import_drafts (
	id uuid NOT NULL,
	merchant_id varchar(64) NOT NULL,
	created_by varchar(64) NOT NULL,
	"source" varchar(32) DEFAULT 'ai_photo'::character varying NOT NULL,
	status varchar(16) NOT NULL,
	consumes_credit bool DEFAULT true NOT NULL,
	pages jsonb DEFAULT '[]'::jsonb NOT NULL,
	"error" text NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	expires_at timestamptz NOT NULL,
	committed_at timestamptz NULL,
	files_purged_at timestamptz NULL,
	CONSTRAINT chk_menu_import_drafts_status CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'processing'::character varying, 'ready'::character varying, 'failed'::character varying, 'committed'::character varying, 'expired'::character varying])::text[]))),
	CONSTRAINT menu_import_drafts_consumes_credit_not_null NOT NULL consumes_credit,
	CONSTRAINT menu_import_drafts_created_at_not_null NOT NULL created_at,
	CONSTRAINT menu_import_drafts_created_by_not_null NOT NULL created_by,
	CONSTRAINT menu_import_drafts_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT menu_import_drafts_id_not_null NOT NULL id,
	CONSTRAINT menu_import_drafts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT menu_import_drafts_pages_not_null NOT NULL pages,
	CONSTRAINT menu_import_drafts_pkey PRIMARY KEY (id),
	CONSTRAINT menu_import_drafts_source_not_null NOT NULL source,
	CONSTRAINT menu_import_drafts_status_not_null NOT NULL status,
	CONSTRAINT menu_import_drafts_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_menu_import_drafts_merchant ON public.menu_import_drafts USING btree (merchant_id, created_at DESC);
CREATE UNIQUE INDEX uq_menu_import_drafts_one_running ON public.menu_import_drafts USING btree (merchant_id) WHERE ((status)::text = ANY ((ARRAY['pending'::character varying, 'processing'::character varying])::text[]));


-- public.merchant_closing_modes definition

-- Drop table

-- DROP TABLE public.merchant_closing_modes;

CREATE TABLE public.merchant_closing_modes (
	id bigserial NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"mode" varchar(10) NOT NULL,
	effective_from date NOT NULL,
	created_by varchar(64) NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT chk_merchant_closing_modes_mode CHECK (((mode)::text = ANY ((ARRAY['MANUAL'::character varying, 'AUTO'::character varying])::text[]))),
	CONSTRAINT merchant_closing_modes_created_at_not_null NOT NULL created_at,
	CONSTRAINT merchant_closing_modes_created_by_not_null NOT NULL created_by,
	CONSTRAINT merchant_closing_modes_effective_from_not_null NOT NULL effective_from,
	CONSTRAINT merchant_closing_modes_id_not_null NOT NULL id,
	CONSTRAINT merchant_closing_modes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_closing_modes_mode_not_null NOT NULL mode,
	CONSTRAINT merchant_closing_modes_pkey PRIMARY KEY (id),
	CONSTRAINT uq_merchant_closing_modes_merchant_date UNIQUE (merchant_id, effective_from)
);


-- public.merchant_code definition

-- Drop table

-- DROP TABLE public.merchant_code;

CREATE TABLE public.merchant_code (
	code_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	code varchar(6) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT merchant_code_code_id_not_null NOT NULL code_id,
	CONSTRAINT merchant_code_code_not_null NOT NULL code,
	CONSTRAINT merchant_code_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT merchant_code_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_code_pkey PRIMARY KEY (code_id)
);


-- public.merchant_google_maps_monthly definition

-- Drop table

-- DROP TABLE public.merchant_google_maps_monthly;

CREATE TABLE public.merchant_google_maps_monthly (
	merchant_id varchar(64) NOT NULL,
	"month" date NOT NULL,
	call_count int4 DEFAULT 0 NOT NULL,
	CONSTRAINT merchant_google_maps_monthly_call_count_not_null NOT NULL call_count,
	CONSTRAINT merchant_google_maps_monthly_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_google_maps_monthly_month_not_null NOT NULL month,
	CONSTRAINT merchant_google_maps_monthly_pkey PRIMARY KEY (merchant_id, month)
);


-- public.merchant_loyalty_settings definition

-- Drop table

-- DROP TABLE public.merchant_loyalty_settings;

CREATE TABLE public.merchant_loyalty_settings (
	merchant_id varchar(64) NOT NULL,
	announcement_enabled bool DEFAULT false NOT NULL,
	reminder_enabled bool DEFAULT false NOT NULL,
	reminder_days_before int4 DEFAULT 7 NOT NULL,
	sms_enabled bool DEFAULT false NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT chk_loyalty_reminder_days CHECK (((reminder_days_before >= 1) AND (reminder_days_before <= 30))),
	CONSTRAINT merchant_loyalty_settings_announcement_enabled_not_null NOT NULL announcement_enabled,
	CONSTRAINT merchant_loyalty_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_loyalty_settings_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT merchant_loyalty_settings_reminder_days_before_not_null NOT NULL reminder_days_before,
	CONSTRAINT merchant_loyalty_settings_reminder_enabled_not_null NOT NULL reminder_enabled,
	CONSTRAINT merchant_loyalty_settings_sms_enabled_not_null NOT NULL sms_enabled,
	CONSTRAINT merchant_loyalty_settings_updated_at_not_null NOT NULL updated_at
);


-- public.merchant_marketing_settings definition

-- Drop table

-- DROP TABLE public.merchant_marketing_settings;

CREATE TABLE public.merchant_marketing_settings (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	sms_enabled bool DEFAULT true NULL,
	sms_unit_price int4 DEFAULT 7 NOT NULL,
	email_enabled bool DEFAULT true NULL,
	sms_sender_name varchar(20) NULL,
	email_sender_name varchar(100) NULL,
	sms_template text NULL,
	email_template text NULL,
	tracking_template text DEFAULT 'Votre commande #{order_id} est en cours de livraison. Suivez-la ici : {tracking_url}'::text NULL,
	messaggio_login varchar(255) DEFAULT 'd46j1e3un6tc738rv3tg'::character varying NOT NULL,
	messaggio_from varchar(255) DEFAULT 'd46j39jun6tc738rv3vg'::character varying NOT NULL,
	created_at timestamptz DEFAULT now() NULL,
	updated_at timestamptz DEFAULT now() NULL,
	delivery_sms_enabled bool DEFAULT false NOT NULL,
	CONSTRAINT merchant_marketing_settings_delivery_sms_enabled_not_null NOT NULL delivery_sms_enabled,
	CONSTRAINT merchant_marketing_settings_id_check CHECK ((id >= 0)),
	CONSTRAINT merchant_marketing_settings_id_not_null NOT NULL id,
	CONSTRAINT merchant_marketing_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_marketing_settings_messaggio_from_not_null NOT NULL messaggio_from,
	CONSTRAINT merchant_marketing_settings_messaggio_login_not_null NOT NULL messaggio_login,
	CONSTRAINT merchant_marketing_settings_pkey PRIMARY KEY (id),
	CONSTRAINT merchant_marketing_settings_sms_unit_price_not_null NOT NULL sms_unit_price
);


-- public.merchant_parameters definition

-- Drop table

-- DROP TABLE public.merchant_parameters;

CREATE TABLE public.merchant_parameters (
	merchant_id varchar(64) NOT NULL,
	manage_on_site bool DEFAULT true NOT NULL,
	manage_take_away bool DEFAULT true NOT NULL,
	manage_delivery bool DEFAULT true NOT NULL,
	last_menu_update timestamptz NOT NULL,
	concurrent_preparation_capacity int4 DEFAULT 1 NOT NULL,
	delivery_fees int4 DEFAULT 0 NOT NULL,
	delivery_fees_limit int4 DEFAULT 0 NOT NULL,
	delivery_distance_limit int4 DEFAULT 5000 NOT NULL,
	minimum_cart_for_delivery_order int4 DEFAULT 1000 NOT NULL,
	kitchen_show_only_paid bool DEFAULT false NOT NULL,
	kitchen_show_pending_approval bool DEFAULT false NOT NULL,
	kitchen_distribution_mode varchar(30) DEFAULT 'READY_FOR_DISTRIBUTION'::character varying NOT NULL,
	production_display_mode varchar(20) DEFAULT 'CLASSIC'::character varying NOT NULL,
	preparation_time_mode varchar(20) DEFAULT 'AUTO'::character varying NOT NULL,
	preparation_time int4 DEFAULT 15 NOT NULL,
	minimum_preparation_time int4 DEFAULT 300 NOT NULL,
	maximum_preparation_time int4 DEFAULT 3600 NOT NULL,
	disable_components_under_safety_stock bool DEFAULT false NOT NULL,
	service_required_for_ordering bool DEFAULT false NOT NULL,
	cash_register_required_for_ordering bool DEFAULT true NOT NULL,
	waiter_app_can_cash_in bool DEFAULT true NOT NULL,
	waiter_app_can_clock_in bool DEFAULT false NOT NULL,
	auto_complete_orders bool DEFAULT false NOT NULL,
	auto_complete_orders_delay int4 DEFAULT 10 NOT NULL,
	auto_accept_sno_delivery_orders bool DEFAULT false NOT NULL,
	auto_accept_sno_take_away_orders bool DEFAULT false NOT NULL,
	warning_new_order_not_paid bool DEFAULT true NOT NULL,
	enable_advance_orders bool DEFAULT false NOT NULL,
	advance_order_days int4 DEFAULT 3 NOT NULL,
	pager_number_required bool DEFAULT false NOT NULL,
	pos_auto_lock_enabled bool DEFAULT false NOT NULL,
	pos_auto_lock_delay_minutes int4 DEFAULT 5 NOT NULL,
	pos_upsell_enabled bool DEFAULT false NOT NULL,
	customer_form_requirements jsonb NULL,
	enabled_rating bool DEFAULT false NOT NULL,
	currency varchar(5) DEFAULT 'EUR'::character varying NOT NULL,
	is_open bool DEFAULT false NOT NULL,
	primary_color varchar(10) DEFAULT '#212529'::character varying NOT NULL,
	text_color_on_primary_color varchar(10) DEFAULT '#ffffff'::character varying NOT NULL,
	zoning_type varchar(20) NULL,
	radial_cone_count int4 DEFAULT 8 NOT NULL,
	radial_zone_ranges varchar(20) DEFAULT '0-3,3-5,5-999'::character varying NOT NULL,
	grid_cell_size_km int4 DEFAULT 2 NOT NULL,
	grid_origin_lat float8 NULL,
	grid_origin_lng float8 NULL,
	cardinal_cone_count int4 DEFAULT 4 NOT NULL,
	cardinal_zone_ranges varchar(30) DEFAULT '0-1,1-3,3-999'::character varying NOT NULL,
	enable_upsell bool DEFAULT false NOT NULL,
	upsell_max_items int4 DEFAULT 3 NOT NULL,
	enable_translation bool DEFAULT false NOT NULL,
	pos_covers_count_required bool DEFAULT false NOT NULL,
	sno_course_delay_minutes int4 DEFAULT 0 NOT NULL,
	customer_account_credit_limit int4 DEFAULT 0 NOT NULL,
	customer_account_cash_mode varchar(10) DEFAULT 'BLOCK'::character varying NOT NULL,
	customer_account_reminder_enabled bool DEFAULT false NOT NULL,
	customer_account_reminder_days int4 DEFAULT 30 NOT NULL,
	customer_account_reminder_max int4 DEFAULT 3 NOT NULL,
	customer_account_reminder_sms bool DEFAULT false NOT NULL,
	CONSTRAINT merchant_parameters_advance_order_days_not_null NOT NULL advance_order_days,
	CONSTRAINT merchant_parameters_auto_accept_sno_delivery_orders_not_null NOT NULL auto_accept_sno_delivery_orders,
	CONSTRAINT merchant_parameters_auto_accept_sno_take_away_orders_not_null NOT NULL auto_accept_sno_take_away_orders,
	CONSTRAINT merchant_parameters_auto_complete_orders_delay_not_null NOT NULL auto_complete_orders_delay,
	CONSTRAINT merchant_parameters_auto_complete_orders_not_null NOT NULL auto_complete_orders,
	CONSTRAINT merchant_parameters_cardinal_cone_count_not_null NOT NULL cardinal_cone_count,
	CONSTRAINT merchant_parameters_cardinal_zone_ranges_not_null NOT NULL cardinal_zone_ranges,
	CONSTRAINT merchant_parameters_cash_register_required_for_orderin_not_null NOT NULL cash_register_required_for_ordering,
	CONSTRAINT merchant_parameters_concurrent_preparation_capacity_not_null NOT NULL concurrent_preparation_capacity,
	CONSTRAINT merchant_parameters_currency_not_null NOT NULL currency,
	CONSTRAINT merchant_parameters_customer_account_cash_mode_not_null NOT NULL customer_account_cash_mode,
	CONSTRAINT merchant_parameters_customer_account_credit_limit_not_null NOT NULL customer_account_credit_limit,
	CONSTRAINT merchant_parameters_customer_account_reminder_days_not_null NOT NULL customer_account_reminder_days,
	CONSTRAINT merchant_parameters_customer_account_reminder_enabled_not_null NOT NULL customer_account_reminder_enabled,
	CONSTRAINT merchant_parameters_customer_account_reminder_max_not_null NOT NULL customer_account_reminder_max,
	CONSTRAINT merchant_parameters_customer_account_reminder_sms_not_null NOT NULL customer_account_reminder_sms,
	CONSTRAINT merchant_parameters_delivery_distance_limit_not_null NOT NULL delivery_distance_limit,
	CONSTRAINT merchant_parameters_delivery_fees_limit_not_null NOT NULL delivery_fees_limit,
	CONSTRAINT merchant_parameters_delivery_fees_not_null NOT NULL delivery_fees,
	CONSTRAINT merchant_parameters_disable_components_under_safety_st_not_null NOT NULL disable_components_under_safety_stock,
	CONSTRAINT merchant_parameters_enable_advance_orders_not_null NOT NULL enable_advance_orders,
	CONSTRAINT merchant_parameters_enable_translation_not_null NOT NULL enable_translation,
	CONSTRAINT merchant_parameters_enable_upsell_not_null NOT NULL enable_upsell,
	CONSTRAINT merchant_parameters_enabled_rating_not_null NOT NULL enabled_rating,
	CONSTRAINT merchant_parameters_grid_cell_size_km_not_null NOT NULL grid_cell_size_km,
	CONSTRAINT merchant_parameters_is_open_not_null NOT NULL is_open,
	CONSTRAINT merchant_parameters_kitchen_distribution_mode_not_null NOT NULL kitchen_distribution_mode,
	CONSTRAINT merchant_parameters_kitchen_show_only_paid_not_null NOT NULL kitchen_show_only_paid,
	CONSTRAINT merchant_parameters_kitchen_show_pending_approval_not_null NOT NULL kitchen_show_pending_approval,
	CONSTRAINT merchant_parameters_last_menu_update_not_null NOT NULL last_menu_update,
	CONSTRAINT merchant_parameters_manage_delivery_not_null NOT NULL manage_delivery,
	CONSTRAINT merchant_parameters_manage_on_site_not_null NOT NULL manage_on_site,
	CONSTRAINT merchant_parameters_manage_take_away_not_null NOT NULL manage_take_away,
	CONSTRAINT merchant_parameters_maximum_preparation_time_not_null NOT NULL maximum_preparation_time,
	CONSTRAINT merchant_parameters_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_parameters_minimum_cart_for_delivery_order_not_null NOT NULL minimum_cart_for_delivery_order,
	CONSTRAINT merchant_parameters_minimum_preparation_time_not_null NOT NULL minimum_preparation_time,
	CONSTRAINT merchant_parameters_pager_number_required_not_null NOT NULL pager_number_required,
	CONSTRAINT merchant_parameters_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT merchant_parameters_pos_auto_lock_delay_minutes_not_null NOT NULL pos_auto_lock_delay_minutes,
	CONSTRAINT merchant_parameters_pos_auto_lock_enabled_not_null NOT NULL pos_auto_lock_enabled,
	CONSTRAINT merchant_parameters_pos_covers_count_required_not_null NOT NULL pos_covers_count_required,
	CONSTRAINT merchant_parameters_pos_upsell_enabled_not_null NOT NULL pos_upsell_enabled,
	CONSTRAINT merchant_parameters_preparation_time_mode_not_null NOT NULL preparation_time_mode,
	CONSTRAINT merchant_parameters_preparation_time_not_null NOT NULL preparation_time,
	CONSTRAINT merchant_parameters_primary_color_not_null NOT NULL primary_color,
	CONSTRAINT merchant_parameters_production_display_mode_not_null NOT NULL production_display_mode,
	CONSTRAINT merchant_parameters_radial_cone_count_not_null NOT NULL radial_cone_count,
	CONSTRAINT merchant_parameters_radial_zone_ranges_not_null NOT NULL radial_zone_ranges,
	CONSTRAINT merchant_parameters_service_required_for_ordering_not_null NOT NULL service_required_for_ordering,
	CONSTRAINT merchant_parameters_sno_course_delay_minutes_not_null NOT NULL sno_course_delay_minutes,
	CONSTRAINT merchant_parameters_text_color_on_primary_color_not_null NOT NULL text_color_on_primary_color,
	CONSTRAINT merchant_parameters_upsell_max_items_not_null NOT NULL upsell_max_items,
	CONSTRAINT merchant_parameters_waiter_app_can_cash_in_not_null NOT NULL waiter_app_can_cash_in,
	CONSTRAINT merchant_parameters_waiter_app_can_clock_in_not_null NOT NULL waiter_app_can_clock_in,
	CONSTRAINT merchant_parameters_warning_new_order_not_paid_not_null NOT NULL warning_new_order_not_paid
);


-- public.merchant_presets definition

-- Drop table

-- DROP TABLE public.merchant_presets;

CREATE TABLE public.merchant_presets (
	id text NOT NULL,
	code text NOT NULL,
	"version" int4 NOT NULL,
	"label" text NOT NULL,
	description text NOT NULL,
	naf_codes _text DEFAULT '{}'::text[] NOT NULL,
	config jsonb NOT NULL,
	is_active bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT merchant_presets_code_not_null NOT NULL code,
	CONSTRAINT merchant_presets_code_version_key UNIQUE (code, version),
	CONSTRAINT merchant_presets_config_not_null NOT NULL config,
	CONSTRAINT merchant_presets_created_at_not_null NOT NULL created_at,
	CONSTRAINT merchant_presets_description_not_null NOT NULL description,
	CONSTRAINT merchant_presets_id_not_null NOT NULL id,
	CONSTRAINT merchant_presets_is_active_not_null NOT NULL is_active,
	CONSTRAINT merchant_presets_label_not_null NOT NULL label,
	CONSTRAINT merchant_presets_naf_codes_not_null NOT NULL naf_codes,
	CONSTRAINT merchant_presets_pkey PRIMARY KEY (id),
	CONSTRAINT merchant_presets_version_not_null NOT NULL version
);


-- public.merchant_sms_monthly definition

-- Drop table

-- DROP TABLE public.merchant_sms_monthly;

CREATE TABLE public.merchant_sms_monthly (
	merchant_id varchar(64) NOT NULL,
	"month" date NOT NULL,
	sms_count int4 DEFAULT 0 NOT NULL,
	total_cost int4 DEFAULT 0 NOT NULL,
	CONSTRAINT merchant_sms_monthly_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_sms_monthly_month_not_null NOT NULL month,
	CONSTRAINT merchant_sms_monthly_pkey PRIMARY KEY (merchant_id, month),
	CONSTRAINT merchant_sms_monthly_sms_count_not_null NOT NULL sms_count,
	CONSTRAINT merchant_sms_monthly_total_cost_not_null NOT NULL total_cost
);


-- public.migration_users definition

-- Drop table

-- DROP TABLE public.migration_users;

CREATE TABLE public.migration_users (
	_id varchar(50) NOT NULL,
	totalpoint int4 DEFAULT 0 NULL,
	totalgift int4 DEFAULT 0 NULL,
	archived bool DEFAULT false NULL,
	email varchar(100) NOT NULL,
	"password" varchar(255) NULL,
	phone varchar(20) NULL,
	first_name varchar(100) NULL,
	last_name varchar(100) NULL,
	"role" varchar(50) NULL,
	useridnotif varchar(255) NULL,
	code varchar(100) NULL,
	history___id varchar(24) NULL,
	history__title varchar(255) NULL,
	history__createdat timestamptz NULL,
	history__updatedat timestamptz NULL,
	createdat timestamptz DEFAULT now() NULL,
	updatedat timestamptz DEFAULT now() NULL,
	__v int4 DEFAULT 0 NULL,
	CONSTRAINT migration_users__id_not_null NOT NULL _id,
	CONSTRAINT migration_users_email_not_null NOT NULL email,
	CONSTRAINT migration_users_pkey PRIMARY KEY (_id)
);


-- public.notifications definition

-- Drop table

-- DROP TABLE public.notifications;

CREATE TABLE public.notifications (
	notification_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	notification_user_id varchar(64) NOT NULL,
	notification_title varchar(60) NOT NULL,
	notification_desc varchar(150) NOT NULL,
	done bool DEFAULT false NOT NULL,
	notification_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT notifications_done_not_null NOT NULL done,
	CONSTRAINT notifications_notification_date_not_null NOT NULL notification_date,
	CONSTRAINT notifications_notification_desc_not_null NOT NULL notification_desc,
	CONSTRAINT notifications_notification_id_not_null NOT NULL notification_id,
	CONSTRAINT notifications_notification_title_not_null NOT NULL notification_title,
	CONSTRAINT notifications_notification_user_id_not_null NOT NULL notification_user_id,
	CONSTRAINT notifications_pkey PRIMARY KEY (notification_id)
);


-- public.onboarding_tasks definition

-- Drop table

-- DROP TABLE public.onboarding_tasks;

CREATE TABLE public.onboarding_tasks (
	id text NOT NULL,
	merchant_id text NOT NULL,
	task_key text NOT NULL,
	status text DEFAULT 'pending'::text NOT NULL,
	completed_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	skip_reason text NULL,
	skipped_at timestamptz NULL,
	CONSTRAINT onboarding_tasks_created_at_not_null NOT NULL created_at,
	CONSTRAINT onboarding_tasks_id_not_null NOT NULL id,
	CONSTRAINT onboarding_tasks_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT onboarding_tasks_merchant_id_task_key_key UNIQUE (merchant_id, task_key),
	CONSTRAINT onboarding_tasks_pkey PRIMARY KEY (id),
	CONSTRAINT onboarding_tasks_status_not_null NOT NULL status,
	CONSTRAINT onboarding_tasks_task_key_not_null NOT NULL task_key,
	CONSTRAINT onboarding_tasks_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_onboarding_tasks_merchant_id ON public.onboarding_tasks USING btree (merchant_id);


-- public.order_changes_log definition

-- Drop table

-- DROP TABLE public.order_changes_log;

CREATE TABLE public.order_changes_log (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	order_id varchar(25) NOT NULL,
	changed_by_user_id varchar(25) NOT NULL,
	change_type varchar(50) NOT NULL,
	change_date timestamptz NOT NULL,
	field_changed varchar(50) NOT NULL,
	old_value varchar(50) NULL,
	new_value varchar(50) NOT NULL,
	change_reason varchar(255) NULL,
	origin varchar(255) NULL,
	CONSTRAINT order_changes_log_change_date_not_null NOT NULL change_date,
	CONSTRAINT order_changes_log_change_type_not_null NOT NULL change_type,
	CONSTRAINT order_changes_log_changed_by_user_id_not_null NOT NULL changed_by_user_id,
	CONSTRAINT order_changes_log_field_changed_not_null NOT NULL field_changed,
	CONSTRAINT order_changes_log_id_not_null NOT NULL id,
	CONSTRAINT order_changes_log_new_value_not_null NOT NULL new_value,
	CONSTRAINT order_changes_log_order_id_not_null NOT NULL order_id,
	CONSTRAINT order_changes_log_pkey PRIMARY KEY (id)
);


-- public.order_comments definition

-- Drop table

-- DROP TABLE public.order_comments;

CREATE TABLE public.order_comments (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	order_id int4 NOT NULL,
	order_item_id int4 NULL,
	user_id varchar(200) NULL,
	"content" text NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT order_comments_content_not_null NOT NULL content,
	CONSTRAINT order_comments_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT order_comments_id_not_null NOT NULL id,
	CONSTRAINT order_comments_order_id_not_null NOT NULL order_id,
	CONSTRAINT order_comments_pkey PRIMARY KEY (id)
);


-- public.order_courses definition

-- Drop table

-- DROP TABLE public.order_courses;

CREATE TABLE public.order_courses (
	order_id int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	course int2 NOT NULL,
	delay_minutes int4 NULL,
	fire_at timestamptz NULL,
	fired_at timestamptz NULL,
	fired_by varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT order_courses_course_check CHECK ((course > 0)),
	CONSTRAINT order_courses_course_not_null NOT NULL course,
	CONSTRAINT order_courses_created_at_not_null NOT NULL created_at,
	CONSTRAINT order_courses_delay_minutes_check CHECK (((delay_minutes IS NULL) OR (delay_minutes > 0))),
	CONSTRAINT order_courses_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT order_courses_order_id_not_null NOT NULL order_id,
	CONSTRAINT order_courses_pkey PRIMARY KEY (order_id, course)
);
CREATE INDEX idx_order_courses_due ON public.order_courses USING btree (fire_at) WHERE ((fired_at IS NULL) AND (fire_at IS NOT NULL));


-- public.order_item_configuration definition

-- Drop table

-- DROP TABLE public.order_item_configuration;

CREATE TABLE public.order_item_configuration (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	order_item_id int4 NOT NULL,
	configuration_attribute_id varchar(64) NOT NULL,
	configuration_attribute_option_id int4 NOT NULL,
	quantity int4 DEFAULT 1 NOT NULL,
	cost_price_unit int4 NULL,
	cost_price_reason varchar(20) NULL,
	extra_price int4 NULL,
	CONSTRAINT chk_oic_cost_price_reason CHECK (((cost_price_reason IS NULL) OR ((cost_price_reason)::text = ANY ((ARRAY['NO_RECIPE'::character varying, 'INCOMPLETE_RECIPE'::character varying])::text[])))),
	CONSTRAINT order_item_configuration_configuration_attribute_id_not_null NOT NULL configuration_attribute_id,
	CONSTRAINT order_item_configuration_configuration_attribute_optio_not_null NOT NULL configuration_attribute_option_id,
	CONSTRAINT order_item_configuration_id_not_null NOT NULL id,
	CONSTRAINT order_item_configuration_order_item_id_not_null NOT NULL order_item_id,
	CONSTRAINT order_item_configuration_pkey PRIMARY KEY (id),
	CONSTRAINT order_item_configuration_quantity_not_null NOT NULL quantity
);
CREATE INDEX idx_order_item_configuration_idx_order_item_configuration_confi ON public.order_item_configuration USING btree (configuration_attribute_option_id);
CREATE INDEX idx_order_item_configuration_idx_order_item_configuration_order ON public.order_item_configuration USING btree (order_item_id);


-- public.order_item_remakes definition

-- Drop table

-- DROP TABLE public.order_item_remakes;

CREATE TABLE public.order_item_remakes (
	id bigserial NOT NULL,
	merchant_id varchar(64) NOT NULL,
	order_id varchar(64) NOT NULL,
	order_item_id varchar(64) NOT NULL,
	product_id varchar(64) NOT NULL,
	quantity int4 NOT NULL,
	reason varchar(32) NULL,
	created_by varchar(64) NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT chk_order_item_remakes_reason CHECK (((reason IS NULL) OR ((reason)::text = ANY ((ARRAY['PREPARATION_ERROR'::character varying, 'DROPPED'::character varying, 'CUSTOMER_COMPLAINT'::character varying, 'OTHER'::character varying])::text[])))),
	CONSTRAINT order_item_remakes_created_at_not_null NOT NULL created_at,
	CONSTRAINT order_item_remakes_created_by_not_null NOT NULL created_by,
	CONSTRAINT order_item_remakes_id_not_null NOT NULL id,
	CONSTRAINT order_item_remakes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT order_item_remakes_order_id_not_null NOT NULL order_id,
	CONSTRAINT order_item_remakes_order_item_id_not_null NOT NULL order_item_id,
	CONSTRAINT order_item_remakes_pkey PRIMARY KEY (id),
	CONSTRAINT order_item_remakes_product_id_not_null NOT NULL product_id,
	CONSTRAINT order_item_remakes_quantity_check CHECK ((quantity > 0)),
	CONSTRAINT order_item_remakes_quantity_not_null NOT NULL quantity
);
CREATE INDEX idx_order_item_remakes_merchant ON public.order_item_remakes USING btree (merchant_id, created_at DESC);
CREATE INDEX idx_order_item_remakes_order ON public.order_item_remakes USING btree (order_id);


-- public.order_location definition

-- Drop table

-- DROP TABLE public.order_location;

CREATE TABLE public.order_location (
	order_id int4 NOT NULL,
	location_id int4 NOT NULL,
	CONSTRAINT order_location_location_id_not_null NOT NULL location_id,
	CONSTRAINT order_location_order_id_not_null NOT NULL order_id,
	CONSTRAINT order_location_pkey PRIMARY KEY (order_id, location_id)
);


-- public.order_ratings definition

-- Drop table

-- DROP TABLE public.order_ratings;

CREATE TABLE public.order_ratings (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	order_id varchar(255) NOT NULL,
	delivery_rating int2 NOT NULL,
	"comment" text NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT order_ratings_created_at_not_null NOT NULL created_at,
	CONSTRAINT order_ratings_delivery_rating_check CHECK ((delivery_rating >= 0)),
	CONSTRAINT order_ratings_delivery_rating_not_null NOT NULL delivery_rating,
	CONSTRAINT order_ratings_id_check CHECK ((id >= 0)),
	CONSTRAINT order_ratings_id_not_null NOT NULL id,
	CONSTRAINT order_ratings_order_id_not_null NOT NULL order_id,
	CONSTRAINT order_ratings_pkey PRIMARY KEY (id)
);
CREATE UNIQUE INDEX uq_order_ratings_uniq_order_id ON public.order_ratings USING btree (order_id);


-- public.orderitems definition

-- Drop table

-- DROP TABLE public.orderitems;

CREATE TABLE public.orderitems (
	order_item_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	brand_order_item_id varchar(100) NULL,
	order_id int4 NOT NULL,
	product_id int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	quantity int4 NOT NULL,
	paid_quantity int4 DEFAULT 0 NOT NULL,
	distributed_quantity int4 DEFAULT 0 NOT NULL,
	ready_for_distribution_quantity int4 DEFAULT 0 NOT NULL,
	discount_id int4 NULL,
	price int4 NOT NULL,
	base_price int4 NULL,
	ispaid bool DEFAULT false NOT NULL,
	isdistributed bool DEFAULT false NOT NULL,
	production_status varchar(20) DEFAULT 'TODO'::character varying NOT NULL,
	production_status_done_quantity int4 DEFAULT 0 NOT NULL,
	delay_id int4 DEFAULT 0 NULL,
	is_upsell bool DEFAULT false NOT NULL,
	distributed_on timestamptz NULL,
	ordered_on timestamptz DEFAULT now() NOT NULL,
	cost_price_unit int4 NULL,
	cost_price_reason varchar(20) NULL,
	remake_quantity int4 DEFAULT 0 NOT NULL,
	tva_id int4 NULL,
	tva_rate float4 NULL,
	tva_reconstructed bool DEFAULT false NOT NULL,
	reward_id int4 NULL,
	course int2 NULL,
	reward_discount int4 DEFAULT 0 NOT NULL,
	CONSTRAINT chk_orderitems_cost_price_reason CHECK (((cost_price_reason IS NULL) OR ((cost_price_reason)::text = ANY ((ARRAY['NO_RECIPE'::character varying, 'INCOMPLETE_RECIPE'::character varying])::text[])))),
	CONSTRAINT orderitems_distributed_quantity_not_null NOT NULL distributed_quantity,
	CONSTRAINT orderitems_is_upsell_not_null NOT NULL is_upsell,
	CONSTRAINT orderitems_isdistributed_not_null NOT NULL isdistributed,
	CONSTRAINT orderitems_ispaid_not_null NOT NULL ispaid,
	CONSTRAINT orderitems_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT orderitems_order_id_not_null NOT NULL order_id,
	CONSTRAINT orderitems_order_item_id_not_null NOT NULL order_item_id,
	CONSTRAINT orderitems_ordered_on_not_null NOT NULL ordered_on,
	CONSTRAINT orderitems_paid_quantity_not_null NOT NULL paid_quantity,
	CONSTRAINT orderitems_pkey PRIMARY KEY (order_item_id, order_id, product_id),
	CONSTRAINT orderitems_price_not_null NOT NULL price,
	CONSTRAINT orderitems_product_id_not_null NOT NULL product_id,
	CONSTRAINT orderitems_production_status_done_quantity_not_null NOT NULL production_status_done_quantity,
	CONSTRAINT orderitems_production_status_not_null NOT NULL production_status,
	CONSTRAINT orderitems_quantity_not_null NOT NULL quantity,
	CONSTRAINT orderitems_ready_for_distribution_quantity_not_null NOT NULL ready_for_distribution_quantity,
	CONSTRAINT orderitems_remake_quantity_not_null NOT NULL remake_quantity,
	CONSTRAINT orderitems_reward_discount_not_null NOT NULL reward_discount,
	CONSTRAINT orderitems_tva_reconstructed_not_null NOT NULL tva_reconstructed,
	CONSTRAINT uq_orderitems_order_item_id UNIQUE (order_item_id)
);
CREATE INDEX idx_orderitems_distributed_ordered_on ON public.orderitems USING btree (ordered_on) WHERE ((distributed_quantity > 0) AND (distributed_on IS NOT NULL));
CREATE INDEX idx_orderitems_idx_orderitems_product_id ON public.orderitems USING btree (product_id);
CREATE INDEX idx_orderitems_order_id ON public.orderitems USING btree (order_id);


-- public.orders definition

-- Drop table

-- DROP TABLE public.orders;

CREATE TABLE public.orders (
	order_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	public_id varchar(64) NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id int4 NULL,
	use_customer_temporary_address bool DEFAULT false NULL,
	cash_register_id varchar(11) NULL,
	kiosk_id varchar(64) NULL,
	order_num int4 NOT NULL,
	brand varchar(20) DEFAULT 'WELLO_RESTO'::character varying NOT NULL,
	brand_order_id varchar(50) NULL,
	parent_order_id varchar(50) NULL,
	brand_order_num varchar(10) NULL,
	brand_status varchar(30) NOT NULL,
	scheduled bool DEFAULT false NOT NULL,
	order_type varchar(30) NULL,
	state varchar(30) DEFAULT 'OPEN'::character varying NOT NULL,
	"location" text NULL,
	places_settings int4 DEFAULT 0 NOT NULL,
	pager_number varchar(5) NULL,
	price int4 NOT NULL,
	delivery_start timestamptz NULL,
	delivered_on timestamptz NULL,
	tva int4 NOT NULL,
	ht int4 NOT NULL,
	delivery_fees int4 DEFAULT 0 NOT NULL,
	"comment" text NULL,
	cutlery_notes bool DEFAULT false NULL,
	merchant_approval varchar(30) DEFAULT 'ACCEPTED'::character varying NOT NULL,
	status int4 DEFAULT 2 NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	created_by varchar(64) NOT NULL,
	means_of_payement text NULL,
	monnaie float4 DEFAULT 0 NOT NULL,
	ispaid bool DEFAULT false NOT NULL,
	isdistributed bool DEFAULT false NOT NULL,
	responsible int4 NULL,
	fulfillment_type varchar(64) DEFAULT 'DELIVERY_BY_RESTAURANT'::character varying NOT NULL,
	estimated_ready timestamptz NULL,
	deletion_reason_id varchar(32) NULL,
	deletion_comment varchar(255) NULL,
	last_update timestamptz DEFAULT now() NOT NULL,
	hash varchar(64) NULL,
	signature text NULL,
	previous_hash varchar(64) NULL,
	cart_discount_amount int4 DEFAULT 0 NOT NULL,
	delivery_travel_seconds int4 NULL,
	production_ready_at timestamp NULL,
	delivery_arrival_at timestamp NULL,
	order_source varchar(30) NULL,
	cancelled_by_type varchar(20) NULL,
	customer_stats_counted_at timestamptz NULL,
	brand_store_id varchar(150) NULL,
	delivery_fees_tva_rate float4 NULL,
	delivery_fees_tva_reconstructed bool DEFAULT false NOT NULL,
	hash_version int2 DEFAULT 1 NOT NULL,
	production_ready_manual bool DEFAULT false NOT NULL,
	expected_mop varchar(20) NULL,
	expected_tender_amount int4 NULL,
	CONSTRAINT chk_orders_cancelled_by_type CHECK (((cancelled_by_type IS NULL) OR ((cancelled_by_type)::text = ANY ((ARRAY['STAFF'::character varying, 'CUSTOMER'::character varying, 'SYSTEM'::character varying, 'PLATFORM'::character varying])::text[])))),
	CONSTRAINT chk_orders_order_source CHECK (((order_source IS NULL) OR ((order_source)::text = ANY ((ARRAY['WELLO_RESTO_POS'::character varying, 'KIOSK'::character varying, 'SCANNORDER'::character varying, 'UBER_EATS'::character varying, 'DELIVEROO'::character varying])::text[])))),
	CONSTRAINT orders_brand_not_null NOT NULL brand,
	CONSTRAINT orders_brand_status_not_null NOT NULL brand_status,
	CONSTRAINT orders_cart_discount_amount_not_null NOT NULL cart_discount_amount,
	CONSTRAINT orders_created_by_not_null NOT NULL created_by,
	CONSTRAINT orders_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT orders_delivery_fees_not_null NOT NULL delivery_fees,
	CONSTRAINT orders_delivery_fees_tva_reconstructed_not_null NOT NULL delivery_fees_tva_reconstructed,
	CONSTRAINT orders_fulfillment_type_not_null NOT NULL fulfillment_type,
	CONSTRAINT orders_hash_version_not_null NOT NULL hash_version,
	CONSTRAINT orders_ht_not_null NOT NULL ht,
	CONSTRAINT orders_isdistributed_not_null NOT NULL isdistributed,
	CONSTRAINT orders_ispaid_not_null NOT NULL ispaid,
	CONSTRAINT orders_last_update_not_null NOT NULL last_update,
	CONSTRAINT orders_merchant_approval_not_null NOT NULL merchant_approval,
	CONSTRAINT orders_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT orders_monnaie_not_null NOT NULL monnaie,
	CONSTRAINT orders_order_id_not_null NOT NULL order_id,
	CONSTRAINT orders_order_num_not_null NOT NULL order_num,
	CONSTRAINT orders_pkey PRIMARY KEY (order_id),
	CONSTRAINT orders_places_settings_not_null NOT NULL places_settings,
	CONSTRAINT orders_price_not_null NOT NULL price,
	CONSTRAINT orders_production_ready_manual_not_null NOT NULL production_ready_manual,
	CONSTRAINT orders_scheduled_not_null NOT NULL scheduled,
	CONSTRAINT orders_state_not_null NOT NULL state,
	CONSTRAINT orders_tva_not_null NOT NULL tva
);
CREATE INDEX idx_orders_brand_store_id ON public.orders USING btree (merchant_id, brand, brand_store_id);
CREATE INDEX idx_orders_idx_orders_brand_status ON public.orders USING btree (brand_status);
CREATE INDEX idx_orders_idx_orders_merchant_id ON public.orders USING btree (merchant_id);
CREATE INDEX idx_orders_idx_orders_state ON public.orders USING btree (state);
CREATE INDEX idx_orders_merchant_closed ON public.orders USING btree (merchant_id, delivered_on) WHERE ((state)::text = 'CLOSED'::text);
CREATE INDEX idx_orders_merchant_creation ON public.orders USING btree (merchant_id, creation_date);
CREATE UNIQUE INDEX idx_orders_public_id ON public.orders USING btree (public_id);


-- public.outbound_messages definition

-- Drop table

-- DROP TABLE public.outbound_messages;

CREATE TABLE public.outbound_messages (
	id varchar(64) NOT NULL,
	channel varchar(16) NOT NULL,
	provider varchar(32) NOT NULL,
	provider_message_id varchar(255) NOT NULL,
	"domain" varchar(64) NOT NULL,
	domain_ref_id varchar(64) NOT NULL,
	recipient varchar(255) NOT NULL,
	status varchar(32) NOT NULL,
	sent_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	updated_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	CONSTRAINT outbound_messages_channel_not_null NOT NULL channel,
	CONSTRAINT outbound_messages_domain_not_null NOT NULL domain,
	CONSTRAINT outbound_messages_domain_ref_id_not_null NOT NULL domain_ref_id,
	CONSTRAINT outbound_messages_id_not_null NOT NULL id,
	CONSTRAINT outbound_messages_pkey PRIMARY KEY (id),
	CONSTRAINT outbound_messages_provider_message_id_not_null NOT NULL provider_message_id,
	CONSTRAINT outbound_messages_provider_not_null NOT NULL provider,
	CONSTRAINT outbound_messages_recipient_not_null NOT NULL recipient,
	CONSTRAINT outbound_messages_sent_at_not_null NOT NULL sent_at,
	CONSTRAINT outbound_messages_status_not_null NOT NULL status,
	CONSTRAINT outbound_messages_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_outbound_messages_domain_ref ON public.outbound_messages USING btree (domain, domain_ref_id);
CREATE INDEX idx_outbound_messages_provider_message_id ON public.outbound_messages USING btree (provider_message_id);


-- public.packages definition

-- Drop table

-- DROP TABLE public.packages;

CREATE TABLE public.packages (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	package_name varchar(50) NOT NULL,
	stripe_price_id varchar(200) NOT NULL,
	trial_period_days int4 DEFAULT 0 NOT NULL,
	allow_waiter_account bool DEFAULT false NOT NULL,
	allow_delivery_account bool DEFAULT false NOT NULL,
	scannorder_ready bool DEFAULT true NOT NULL,
	stock_management int4 DEFAULT 0 NOT NULL,
	hr_management bool DEFAULT false NOT NULL,
	planning_enabled bool DEFAULT false NOT NULL,
	haccp_enabled bool DEFAULT false NOT NULL,
	stock_enabled bool DEFAULT false NOT NULL,
	scannorder_enabled bool DEFAULT true NOT NULL,
	bookings_enabled bool DEFAULT false NOT NULL,
	kiosks_enabled bool DEFAULT false NOT NULL,
	delivery_enabled bool DEFAULT true NOT NULL,
	CONSTRAINT packages_allow_delivery_account_not_null NOT NULL allow_delivery_account,
	CONSTRAINT packages_allow_waiter_account_not_null NOT NULL allow_waiter_account,
	CONSTRAINT packages_bookings_enabled_not_null NOT NULL bookings_enabled,
	CONSTRAINT packages_delivery_enabled_not_null NOT NULL delivery_enabled,
	CONSTRAINT packages_haccp_enabled_not_null NOT NULL haccp_enabled,
	CONSTRAINT packages_hr_management_not_null NOT NULL hr_management,
	CONSTRAINT packages_id_not_null NOT NULL id,
	CONSTRAINT packages_kiosks_enabled_not_null NOT NULL kiosks_enabled,
	CONSTRAINT packages_package_name_not_null NOT NULL package_name,
	CONSTRAINT packages_pkey PRIMARY KEY (id),
	CONSTRAINT packages_planning_enabled_not_null NOT NULL planning_enabled,
	CONSTRAINT packages_scannorder_enabled_not_null NOT NULL scannorder_enabled,
	CONSTRAINT packages_scannorder_ready_not_null NOT NULL scannorder_ready,
	CONSTRAINT packages_stock_enabled_not_null NOT NULL stock_enabled,
	CONSTRAINT packages_stock_management_not_null NOT NULL stock_management,
	CONSTRAINT packages_stripe_price_id_not_null NOT NULL stripe_price_id,
	CONSTRAINT packages_trial_period_days_not_null NOT NULL trial_period_days
);


-- public.password_resets definition

-- Drop table

-- DROP TABLE public.password_resets;

CREATE TABLE public.password_resets (
	id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	token_hash varchar(64) NOT NULL,
	expires_at timestamptz NOT NULL,
	used_at timestamptz NULL,
	requested_ip varchar(45) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT password_resets_created_at_not_null NOT NULL created_at,
	CONSTRAINT password_resets_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT password_resets_id_not_null NOT NULL id,
	CONSTRAINT password_resets_pkey PRIMARY KEY (id),
	CONSTRAINT password_resets_token_hash_not_null NOT NULL token_hash,
	CONSTRAINT password_resets_user_id_not_null NOT NULL user_id
);
CREATE INDEX idx_password_resets_created_at ON public.password_resets USING btree (created_at);
CREATE INDEX idx_password_resets_user_created ON public.password_resets USING btree (user_id, created_at);
CREATE UNIQUE INDEX uq_password_resets_token_hash ON public.password_resets USING btree (token_hash);


-- public.payments definition

-- Drop table

-- DROP TABLE public.payments;

CREATE TABLE public.payments (
	payment_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	cash_register_id varchar(20) NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	order_id int4 NOT NULL,
	amount int4 NOT NULL,
	mop varchar(20) NOT NULL,
	fee int4 DEFAULT 0 NOT NULL,
	net_amount int4 DEFAULT 0 NOT NULL,
	"comment" varchar(250) NULL,
	status_check varchar(2) NULL,
	hash varchar(64) NULL,
	signature text NULL,
	previous_hash varchar(64) NULL,
	operation_type varchar(20) DEFAULT 'SALE'::character varying NOT NULL,
	payment_date timestamptz DEFAULT now() NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	hash_version int2 DEFAULT 1 NOT NULL,
	collected_by varchar(64) NULL,
	customer_id int4 NULL,
	CONSTRAINT payments_amount_not_null NOT NULL amount,
	CONSTRAINT payments_enabled_not_null NOT NULL enabled,
	CONSTRAINT payments_fee_not_null NOT NULL fee,
	CONSTRAINT payments_hash_version_not_null NOT NULL hash_version,
	CONSTRAINT payments_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT payments_mop_not_null NOT NULL mop,
	CONSTRAINT payments_net_amount_not_null NOT NULL net_amount,
	CONSTRAINT payments_operation_type_not_null NOT NULL operation_type,
	CONSTRAINT payments_order_id_not_null NOT NULL order_id,
	CONSTRAINT payments_payment_date_not_null NOT NULL payment_date,
	CONSTRAINT payments_payment_id_not_null NOT NULL payment_id,
	CONSTRAINT payments_pkey PRIMARY KEY (payment_id),
	CONSTRAINT payments_user_id_not_null NOT NULL user_id
);
CREATE INDEX idx_payments_account_customer ON public.payments USING btree (merchant_id, customer_id) WHERE ((mop)::text = 'ACCOUNT'::text);
CREATE INDEX idx_payments_fiscal_chain_head ON public.payments USING btree (merchant_id, payment_date DESC, payment_id DESC) WHERE (hash IS NOT NULL);
CREATE INDEX idx_payments_merchant_date ON public.payments USING btree (merchant_id, payment_date);
CREATE INDEX idx_payments_order_id ON public.payments USING btree (order_id);


-- public.payout_documents definition

-- Drop table

-- DROP TABLE public.payout_documents;

CREATE TABLE public.payout_documents (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	payout_id varchar(64) NOT NULL,
	stripe_account_id varchar(64) NOT NULL,
	merchant_id varchar(64) NULL,
	amount int8 NOT NULL,
	currency varchar(8) DEFAULT 'eur'::character varying NOT NULL,
	arrival_date timestamptz NOT NULL,
	status varchar(16) DEFAULT 'pending'::character varying NOT NULL,
	attempts int4 DEFAULT 0 NOT NULL,
	last_error text NULL,
	recipient varchar(255) NULL,
	statement_key varchar(512) NULL,
	invoice_key varchar(512) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	sent_at timestamptz NULL,
	scannorder_amount int8 DEFAULT 0 NOT NULL,
	kiosk_amount int8 DEFAULT 0 NOT NULL,
	other_amount int8 DEFAULT 0 NOT NULL,
	refunds_amount int8 DEFAULT 0 NOT NULL,
	adjustments_amount int8 DEFAULT 0 NOT NULL,
	commission_ttc int8 DEFAULT 0 NOT NULL,
	stripe_fees int8 DEFAULT 0 NOT NULL,
	discrepancy int8 DEFAULT 0 NOT NULL,
	invoicing_state varchar(16) DEFAULT 'pending'::character varying NOT NULL,
	commission_invoice_id int8 NULL,
	CONSTRAINT payout_documents_adjustments_amount_not_null NOT NULL adjustments_amount,
	CONSTRAINT payout_documents_amount_not_null NOT NULL amount,
	CONSTRAINT payout_documents_arrival_date_not_null NOT NULL arrival_date,
	CONSTRAINT payout_documents_attempts_not_null NOT NULL attempts,
	CONSTRAINT payout_documents_commission_ttc_not_null NOT NULL commission_ttc,
	CONSTRAINT payout_documents_created_at_not_null NOT NULL created_at,
	CONSTRAINT payout_documents_currency_not_null NOT NULL currency,
	CONSTRAINT payout_documents_discrepancy_not_null NOT NULL discrepancy,
	CONSTRAINT payout_documents_id_not_null NOT NULL id,
	CONSTRAINT payout_documents_invoicing_state_check CHECK (((invoicing_state)::text = ANY ((ARRAY['pending'::character varying, 'invoiced'::character varying, 'skipped'::character varying])::text[]))),
	CONSTRAINT payout_documents_invoicing_state_not_null NOT NULL invoicing_state,
	CONSTRAINT payout_documents_kiosk_amount_not_null NOT NULL kiosk_amount,
	CONSTRAINT payout_documents_other_amount_not_null NOT NULL other_amount,
	CONSTRAINT payout_documents_payout_id_not_null NOT NULL payout_id,
	CONSTRAINT payout_documents_pkey PRIMARY KEY (id),
	CONSTRAINT payout_documents_refunds_amount_not_null NOT NULL refunds_amount,
	CONSTRAINT payout_documents_scannorder_amount_not_null NOT NULL scannorder_amount,
	CONSTRAINT payout_documents_status_check CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'done'::character varying, 'failed'::character varying])::text[]))),
	CONSTRAINT payout_documents_status_not_null NOT NULL status,
	CONSTRAINT payout_documents_stripe_account_id_not_null NOT NULL stripe_account_id,
	CONSTRAINT payout_documents_stripe_fees_not_null NOT NULL stripe_fees,
	CONSTRAINT uq_payout_documents_payout UNIQUE (payout_id)
);
CREATE INDEX idx_payout_documents_pending ON public.payout_documents USING btree (id) WHERE ((status)::text = 'pending'::text);
CREATE INDEX idx_payout_documents_to_invoice ON public.payout_documents USING btree (merchant_id, arrival_date) WHERE (((status)::text = 'done'::text) AND ((invoicing_state)::text = 'pending'::text));


-- public.permissions definition

-- Drop table

-- DROP TABLE public.permissions;

CREATE TABLE public.permissions (
	"key" varchar(64) NOT NULL,
	"domain" varchar(32) NOT NULL,
	"label" varchar(150) NOT NULL,
	description text DEFAULT ''::text NOT NULL,
	is_sensitive bool DEFAULT false NOT NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	deprecated_at timestamptz NULL,
	CONSTRAINT permissions_description_not_null NOT NULL description,
	CONSTRAINT permissions_domain_not_null NOT NULL domain,
	CONSTRAINT permissions_is_sensitive_not_null NOT NULL is_sensitive,
	CONSTRAINT permissions_key_not_null NOT NULL key,
	CONSTRAINT permissions_label_not_null NOT NULL label,
	CONSTRAINT permissions_pkey PRIMARY KEY (key),
	CONSTRAINT permissions_sort_order_not_null NOT NULL sort_order
);


-- public.pictures definition

-- Drop table

-- DROP TABLE public.pictures;

CREATE TABLE public.pictures (
	picture_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	img text NOT NULL,
	CONSTRAINT pictures_img_not_null NOT NULL img,
	CONSTRAINT pictures_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT pictures_picture_id_not_null NOT NULL picture_id,
	CONSTRAINT pictures_pkey PRIMARY KEY (picture_id)
);


-- public.planned_shifts definition

-- Drop table

-- DROP TABLE public.planned_shifts;

CREATE TABLE public.planned_shifts (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	created_by int4 NOT NULL,
	planning_role_id int4 NOT NULL,
	user_id varchar(64) NOT NULL,
	start_date timestamptz NOT NULL,
	end_date timestamptz NOT NULL,
	department_id int4 NULL,
	"comment" varchar(50) NULL,
	enabled int4 DEFAULT 1 NOT NULL,
	CONSTRAINT planned_shifts_created_by_not_null NOT NULL created_by,
	CONSTRAINT planned_shifts_enabled_not_null NOT NULL enabled,
	CONSTRAINT planned_shifts_end_date_not_null NOT NULL end_date,
	CONSTRAINT planned_shifts_id_not_null NOT NULL id,
	CONSTRAINT planned_shifts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planned_shifts_pkey PRIMARY KEY (id),
	CONSTRAINT planned_shifts_planning_role_id_not_null NOT NULL planning_role_id,
	CONSTRAINT planned_shifts_start_date_not_null NOT NULL start_date,
	CONSTRAINT planned_shifts_user_id_not_null NOT NULL user_id
);


-- public.planning_day_comments definition

-- Drop table

-- DROP TABLE public.planning_day_comments;

CREATE TABLE public.planning_day_comments (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	comment_date date NOT NULL,
	"comment" text NOT NULL,
	created_by varchar(64) NULL,
	updated_by varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_day_comments_comment_date_not_null NOT NULL comment_date,
	CONSTRAINT planning_day_comments_comment_not_null NOT NULL comment,
	CONSTRAINT planning_day_comments_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_day_comments_id_not_null NOT NULL id,
	CONSTRAINT planning_day_comments_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_day_comments_pkey PRIMARY KEY (id),
	CONSTRAINT planning_day_comments_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_day_comments_idx_planning_day_comments_merchant_ra ON public.planning_day_comments USING btree (merchant_id, comment_date);
CREATE UNIQUE INDEX uq_planning_day_comments_uq_planning_day_comments_merchant_date ON public.planning_day_comments USING btree (merchant_id, comment_date);


-- public.planning_holiday_overrides definition

-- Drop table

-- DROP TABLE public.planning_holiday_overrides;

CREATE TABLE public.planning_holiday_overrides (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	holiday_date date NOT NULL,
	"label" varchar(150) NULL,
	is_open bool NULL,
	count_as_holiday bool NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_holiday_overrides_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_holiday_overrides_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_holiday_overrides_holiday_date_not_null NOT NULL holiday_date,
	CONSTRAINT planning_holiday_overrides_id_not_null NOT NULL id,
	CONSTRAINT planning_holiday_overrides_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_holiday_overrides_pkey PRIMARY KEY (id),
	CONSTRAINT planning_holiday_overrides_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_holiday_overrides_idx_planning_holiday_overrides_d ON public.planning_holiday_overrides USING btree (holiday_date);
CREATE INDEX idx_planning_holiday_overrides_idx_planning_holiday_overrides_m ON public.planning_holiday_overrides USING btree (merchant_id);
CREATE UNIQUE INDEX uq_planning_holiday_overrides_uq_planning_holiday_overrides_mer ON public.planning_holiday_overrides USING btree (merchant_id, holiday_date);


-- public.planning_leave_requests definition

-- Drop table

-- DROP TABLE public.planning_leave_requests;

CREATE TABLE public.planning_leave_requests (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	employee_id varchar(64) NOT NULL,
	leave_type public."planning_leave_requests_leave_type_enum" DEFAULT 'paid'::planning_leave_requests_leave_type_enum NOT NULL,
	start_date date NOT NULL,
	end_date date NOT NULL,
	status public."planning_leave_requests_status_enum" DEFAULT 'pending'::planning_leave_requests_status_enum NOT NULL,
	reason text NULL,
	manager_note text NULL,
	requested_by_user_id varchar(64) NULL,
	processed_by_user_id varchar(64) NULL,
	processed_at timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_leave_requests_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_leave_requests_employee_id_not_null NOT NULL employee_id,
	CONSTRAINT planning_leave_requests_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_leave_requests_end_date_not_null NOT NULL end_date,
	CONSTRAINT planning_leave_requests_id_not_null NOT NULL id,
	CONSTRAINT planning_leave_requests_leave_type_not_null NOT NULL leave_type,
	CONSTRAINT planning_leave_requests_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_leave_requests_pkey PRIMARY KEY (id),
	CONSTRAINT planning_leave_requests_start_date_not_null NOT NULL start_date,
	CONSTRAINT planning_leave_requests_status_not_null NOT NULL status,
	CONSTRAINT planning_leave_requests_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_leave_requests_idx_planning_leave_requests_merchan ON public.planning_leave_requests USING btree (merchant_id, employee_id);
CREATE INDEX idx_planning_leave_requests_idx_planning_leave_requests_process ON public.planning_leave_requests USING btree (processed_by_user_id);
CREATE INDEX idx_planning_leave_requests_idx_planning_leave_requests_range ON public.planning_leave_requests USING btree (start_date, end_date);
CREATE INDEX idx_planning_leave_requests_idx_planning_leave_requests_request ON public.planning_leave_requests USING btree (requested_by_user_id);
CREATE INDEX idx_planning_leave_requests_idx_planning_leave_requests_status ON public.planning_leave_requests USING btree (status);


-- public.planning_positions definition

-- Drop table

-- DROP TABLE public.planning_positions;

CREATE TABLE public.planning_positions (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"label" varchar(150) NOT NULL,
	color bpchar(7) NOT NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	active bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_positions_active_not_null NOT NULL active,
	CONSTRAINT planning_positions_color_not_null NOT NULL color,
	CONSTRAINT planning_positions_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_positions_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_positions_id_not_null NOT NULL id,
	CONSTRAINT planning_positions_label_not_null NOT NULL label,
	CONSTRAINT planning_positions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_positions_pkey PRIMARY KEY (id),
	CONSTRAINT planning_positions_sort_order_not_null NOT NULL sort_order,
	CONSTRAINT planning_positions_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_positions_idx_planning_positions_merchant ON public.planning_positions USING btree (merchant_id);
CREATE INDEX idx_planning_positions_idx_planning_positions_merchant_label ON public.planning_positions USING btree (merchant_id, label);
CREATE INDEX idx_planning_positions_idx_planning_positions_merchant_sort ON public.planning_positions USING btree (merchant_id, sort_order);


-- public.planning_published_shift_snapshots definition

-- Drop table

-- DROP TABLE public.planning_published_shift_snapshots;

CREATE TABLE public.planning_published_shift_snapshots (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	week_id varchar(64) NOT NULL,
	employee_id varchar(64) NOT NULL,
	shift_date date NOT NULL,
	start_time time NOT NULL,
	end_time time NOT NULL,
	position_label varchar(150) NULL,
	published_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	created_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	CONSTRAINT planning_published_shift_snapshots_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_published_shift_snapshots_employee_id_not_null NOT NULL employee_id,
	CONSTRAINT planning_published_shift_snapshots_end_time_not_null NOT NULL end_time,
	CONSTRAINT planning_published_shift_snapshots_id_not_null NOT NULL id,
	CONSTRAINT planning_published_shift_snapshots_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_published_shift_snapshots_pkey PRIMARY KEY (id),
	CONSTRAINT planning_published_shift_snapshots_published_at_not_null NOT NULL published_at,
	CONSTRAINT planning_published_shift_snapshots_shift_date_not_null NOT NULL shift_date,
	CONSTRAINT planning_published_shift_snapshots_start_time_not_null NOT NULL start_time,
	CONSTRAINT planning_published_shift_snapshots_week_id_not_null NOT NULL week_id
);


-- public.planning_revenue_forecasts definition

-- Drop table

-- DROP TABLE public.planning_revenue_forecasts;

CREATE TABLE public.planning_revenue_forecasts (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	forecast_date date NOT NULL,
	amount_ht_cents int8 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_revenue_forecasts_amount_ht_cents_not_null NOT NULL amount_ht_cents,
	CONSTRAINT planning_revenue_forecasts_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_revenue_forecasts_forecast_date_not_null NOT NULL forecast_date,
	CONSTRAINT planning_revenue_forecasts_id_not_null NOT NULL id,
	CONSTRAINT planning_revenue_forecasts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_revenue_forecasts_pkey PRIMARY KEY (id),
	CONSTRAINT planning_revenue_forecasts_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_revenue_forecasts_idx_planning_revenue_forecasts_m ON public.planning_revenue_forecasts USING btree (merchant_id);
CREATE UNIQUE INDEX uq_planning_revenue_forecasts_uq_planning_revenue_forecasts_mer ON public.planning_revenue_forecasts USING btree (merchant_id, forecast_date);


-- public.planning_roles definition

-- Drop table

-- DROP TABLE public.planning_roles;

CREATE TABLE public.planning_roles (
	role_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	role_name varchar(50) NOT NULL,
	role_color varchar(11) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_roles_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT planning_roles_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_roles_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_roles_pkey PRIMARY KEY (role_id),
	CONSTRAINT planning_roles_role_color_not_null NOT NULL role_color,
	CONSTRAINT planning_roles_role_id_not_null NOT NULL role_id,
	CONSTRAINT planning_roles_role_name_not_null NOT NULL role_name
);


-- public.planning_settings definition

-- Drop table

-- DROP TABLE public.planning_settings;

CREATE TABLE public.planning_settings (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	labor_country_code bpchar(2) DEFAULT 'FR'::bpchar NOT NULL,
	min_daily_rest_hours numeric(4, 2) DEFAULT 11.00 NOT NULL,
	min_break_minutes int4 DEFAULT 45 NOT NULL,
	night_shift_start time DEFAULT '22:00:00'::time without time zone NOT NULL,
	night_shift_end time DEFAULT '06:00:00'::time without time zone NOT NULL,
	night_shift_multiplier numeric(4, 2) DEFAULT 1.25 NOT NULL,
	holiday_multiplier numeric(4, 2) DEFAULT 2.00 NOT NULL,
	allow_override_warnings bool DEFAULT true NOT NULL,
	attendance_source varchar(32) DEFAULT 'pointage'::character varying NOT NULL,
	shift_swap_approval_mode varchar(25) DEFAULT 'none'::character varying NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	planning_sms_notifications_enabled bool DEFAULT false NOT NULL,
	sunday_multiplier numeric(4, 2) DEFAULT 1.00 NOT NULL,
	premium_cumulation_mode varchar(16) DEFAULT 'highest'::character varying NOT NULL,
	night_sunday_combined_multiplier numeric(4, 2) NULL,
	CONSTRAINT planning_settings_allow_override_warnings_not_null NOT NULL allow_override_warnings,
	CONSTRAINT planning_settings_attendance_source_not_null NOT NULL attendance_source,
	CONSTRAINT planning_settings_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_settings_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_settings_holiday_multiplier_not_null NOT NULL holiday_multiplier,
	CONSTRAINT planning_settings_id_not_null NOT NULL id,
	CONSTRAINT planning_settings_labor_country_code_not_null NOT NULL labor_country_code,
	CONSTRAINT planning_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_settings_min_break_minutes_not_null NOT NULL min_break_minutes,
	CONSTRAINT planning_settings_min_daily_rest_hours_not_null NOT NULL min_daily_rest_hours,
	CONSTRAINT planning_settings_night_shift_end_not_null NOT NULL night_shift_end,
	CONSTRAINT planning_settings_night_shift_multiplier_not_null NOT NULL night_shift_multiplier,
	CONSTRAINT planning_settings_night_shift_start_not_null NOT NULL night_shift_start,
	CONSTRAINT planning_settings_pkey PRIMARY KEY (id),
	CONSTRAINT planning_settings_planning_sms_notifications_enabled_not_null NOT NULL planning_sms_notifications_enabled,
	CONSTRAINT planning_settings_premium_cumulation_mode_not_null NOT NULL premium_cumulation_mode,
	CONSTRAINT planning_settings_shift_swap_approval_mode_not_null NOT NULL shift_swap_approval_mode,
	CONSTRAINT planning_settings_sunday_multiplier_not_null NOT NULL sunday_multiplier,
	CONSTRAINT planning_settings_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_settings_idx_planning_settings_labor_country_code ON public.planning_settings USING btree (labor_country_code);
CREATE INDEX idx_planning_settings_idx_planning_settings_merchant ON public.planning_settings USING btree (merchant_id);
CREATE UNIQUE INDEX uq_planning_settings_uq_planning_settings_merchant ON public.planning_settings USING btree (merchant_id);


-- public.planning_shift_swap_requests definition

-- Drop table

-- DROP TABLE public.planning_shift_swap_requests;

CREATE TABLE public.planning_shift_swap_requests (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	requester_employee_id varchar(64) NOT NULL,
	requester_shift_id varchar(64) NOT NULL,
	target_employee_id varchar(64) NOT NULL,
	target_shift_id varchar(64) NOT NULL,
	status public."planning_shift_swap_requests_status_enum" DEFAULT 'pending'::planning_shift_swap_requests_status_enum NOT NULL,
	reason text NULL,
	manager_note text NULL,
	requested_by_user_id varchar(64) NULL,
	processed_by_user_id varchar(64) NULL,
	processed_at timestamptz NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_shift_swap_requests_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_shift_swap_requests_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_shift_swap_requests_id_not_null NOT NULL id,
	CONSTRAINT planning_shift_swap_requests_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_shift_swap_requests_pkey PRIMARY KEY (id),
	CONSTRAINT planning_shift_swap_requests_requester_employee_id_not_null NOT NULL requester_employee_id,
	CONSTRAINT planning_shift_swap_requests_requester_shift_id_not_null NOT NULL requester_shift_id,
	CONSTRAINT planning_shift_swap_requests_status_not_null NOT NULL status,
	CONSTRAINT planning_shift_swap_requests_target_employee_id_not_null NOT NULL target_employee_id,
	CONSTRAINT planning_shift_swap_requests_target_shift_id_not_null NOT NULL target_shift_id,
	CONSTRAINT planning_shift_swap_requests_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_requ_2 ON public.planning_shift_swap_requests USING btree (status);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_requ_3 ON public.planning_shift_swap_requests USING btree (requester_employee_id);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_requ_4 ON public.planning_shift_swap_requests USING btree (target_employee_id);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_requ_5 ON public.planning_shift_swap_requests USING btree (requester_shift_id);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_requ_6 ON public.planning_shift_swap_requests USING btree (target_shift_id);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_requ_7 ON public.planning_shift_swap_requests USING btree (requested_by_user_id);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_requ_8 ON public.planning_shift_swap_requests USING btree (processed_by_user_id);
CREATE INDEX idx_planning_shift_swap_requests_idx_planning_shift_swap_reques ON public.planning_shift_swap_requests USING btree (merchant_id);


-- public.planning_shift_templates definition

-- Drop table

-- DROP TABLE public.planning_shift_templates;

CREATE TABLE public.planning_shift_templates (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"label" varchar(150) NOT NULL,
	start_time time NOT NULL,
	end_time time NOT NULL,
	break_minutes int4 DEFAULT 0 NOT NULL,
	position_id varchar(64) NULL,
	color bpchar(7) NOT NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	active bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_shift_templates_active_not_null NOT NULL active,
	CONSTRAINT planning_shift_templates_break_minutes_not_null NOT NULL break_minutes,
	CONSTRAINT planning_shift_templates_color_not_null NOT NULL color,
	CONSTRAINT planning_shift_templates_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_shift_templates_end_time_not_null NOT NULL end_time,
	CONSTRAINT planning_shift_templates_id_not_null NOT NULL id,
	CONSTRAINT planning_shift_templates_label_not_null NOT NULL label,
	CONSTRAINT planning_shift_templates_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_shift_templates_pkey PRIMARY KEY (id),
	CONSTRAINT planning_shift_templates_sort_order_not_null NOT NULL sort_order,
	CONSTRAINT planning_shift_templates_start_time_not_null NOT NULL start_time,
	CONSTRAINT planning_shift_templates_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_shift_templates_idx_planning_shift_templates_merch ON public.planning_shift_templates USING btree (merchant_id);


-- public.planning_shifts definition

-- Drop table

-- DROP TABLE public.planning_shifts;

CREATE TABLE public.planning_shifts (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	week_id varchar(64) NOT NULL,
	employee_id varchar(64) NULL,
	position_id varchar(64) NULL,
	shift_date date NOT NULL,
	start_time time NOT NULL,
	end_time time NOT NULL,
	break_minutes int4 DEFAULT 0 NOT NULL,
	"position" varchar(150) NULL,
	notes text NULL,
	status public."planning_shifts_status_enum" DEFAULT 'planned'::planning_shifts_status_enum NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_shifts_break_minutes_not_null NOT NULL break_minutes,
	CONSTRAINT planning_shifts_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_shifts_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_shifts_end_time_not_null NOT NULL end_time,
	CONSTRAINT planning_shifts_id_not_null NOT NULL id,
	CONSTRAINT planning_shifts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_shifts_pkey PRIMARY KEY (id),
	CONSTRAINT planning_shifts_shift_date_not_null NOT NULL shift_date,
	CONSTRAINT planning_shifts_start_time_not_null NOT NULL start_time,
	CONSTRAINT planning_shifts_status_not_null NOT NULL status,
	CONSTRAINT planning_shifts_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT planning_shifts_week_id_not_null NOT NULL week_id
);
CREATE INDEX idx_planning_shifts_idx_planning_shifts_date ON public.planning_shifts USING btree (shift_date);
CREATE INDEX idx_planning_shifts_idx_planning_shifts_employee_date ON public.planning_shifts USING btree (employee_id, shift_date);
CREATE INDEX idx_planning_shifts_idx_planning_shifts_merchant ON public.planning_shifts USING btree (merchant_id);
CREATE INDEX idx_planning_shifts_idx_planning_shifts_position_id ON public.planning_shifts USING btree (position_id);
CREATE INDEX idx_planning_shifts_idx_planning_shifts_week ON public.planning_shifts USING btree (week_id);


-- public.planning_time_entries definition

-- Drop table

-- DROP TABLE public.planning_time_entries;

CREATE TABLE public.planning_time_entries (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	employee_id varchar(64) NOT NULL,
	shift_id varchar(64) NULL,
	attendance_source varchar(32) NOT NULL,
	clock_in_at timestamptz NOT NULL,
	clock_out_at timestamptz NULL,
	clock_in_note text NULL,
	clock_out_note text NULL,
	modified_by varchar(255) NULL,
	modified_at timestamptz NULL,
	modification_reason varchar(255) NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_time_entries_attendance_source_not_null NOT NULL attendance_source,
	CONSTRAINT planning_time_entries_clock_in_at_not_null NOT NULL clock_in_at,
	CONSTRAINT planning_time_entries_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_time_entries_employee_id_not_null NOT NULL employee_id,
	CONSTRAINT planning_time_entries_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_time_entries_id_not_null NOT NULL id,
	CONSTRAINT planning_time_entries_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_time_entries_pkey PRIMARY KEY (id),
	CONSTRAINT planning_time_entries_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_time_entries_idx_planning_time_entries_attendance_ ON public.planning_time_entries USING btree (attendance_source);
CREATE INDEX idx_planning_time_entries_idx_planning_time_entries_clock_in ON public.planning_time_entries USING btree (clock_in_at);
CREATE INDEX idx_planning_time_entries_idx_planning_time_entries_merchant_em ON public.planning_time_entries USING btree (merchant_id, employee_id);
CREATE INDEX idx_planning_time_entries_idx_planning_time_entries_open ON public.planning_time_entries USING btree (employee_id, clock_out_at);
CREATE INDEX idx_planning_time_entries_idx_planning_time_entries_shift ON public.planning_time_entries USING btree (shift_id);


-- public.planning_vacation_periods definition

-- Drop table

-- DROP TABLE public.planning_vacation_periods;

CREATE TABLE public.planning_vacation_periods (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"label" varchar(255) NULL,
	start_at timestamp NOT NULL,
	end_at timestamp NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	deleted_at timestamptz NULL,
	CONSTRAINT planning_vacation_periods_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_vacation_periods_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_vacation_periods_end_at_not_null NOT NULL end_at,
	CONSTRAINT planning_vacation_periods_id_not_null NOT NULL id,
	CONSTRAINT planning_vacation_periods_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_vacation_periods_pkey PRIMARY KEY (id),
	CONSTRAINT planning_vacation_periods_start_at_not_null NOT NULL start_at,
	CONSTRAINT planning_vacation_periods_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_vacation_periods_merchant_range ON public.planning_vacation_periods USING btree (merchant_id, start_at, end_at);


-- public.planning_week_template_shifts definition

-- Drop table

-- DROP TABLE public.planning_week_template_shifts;

CREATE TABLE public.planning_week_template_shifts (
	id varchar(64) NOT NULL,
	week_template_id varchar(64) NOT NULL,
	day_of_week int2 NOT NULL,
	employee_id varchar(64) NULL,
	position_id varchar(64) NULL,
	title varchar(120) NULL,
	start_time time NOT NULL,
	end_time time NOT NULL,
	break_minutes int4 DEFAULT 0 NOT NULL,
	"location" varchar(120) NULL,
	notes text NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_week_template_shifts_break_minutes_not_null NOT NULL break_minutes,
	CONSTRAINT planning_week_template_shifts_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_week_template_shifts_day_of_week_not_null NOT NULL day_of_week,
	CONSTRAINT planning_week_template_shifts_end_time_not_null NOT NULL end_time,
	CONSTRAINT planning_week_template_shifts_id_not_null NOT NULL id,
	CONSTRAINT planning_week_template_shifts_pkey PRIMARY KEY (id),
	CONSTRAINT planning_week_template_shifts_start_time_not_null NOT NULL start_time,
	CONSTRAINT planning_week_template_shifts_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT planning_week_template_shifts_week_template_id_not_null NOT NULL week_template_id
);
CREATE INDEX idx_planning_week_template_shifts_idx_planning_week_template_sh ON public.planning_week_template_shifts USING btree (week_template_id);


-- public.planning_week_templates definition

-- Drop table

-- DROP TABLE public.planning_week_templates;

CREATE TABLE public.planning_week_templates (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"label" varchar(120) NOT NULL,
	notes text NULL,
	active bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_week_templates_active_not_null NOT NULL active,
	CONSTRAINT planning_week_templates_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_week_templates_id_not_null NOT NULL id,
	CONSTRAINT planning_week_templates_label_not_null NOT NULL label,
	CONSTRAINT planning_week_templates_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_week_templates_pkey PRIMARY KEY (id),
	CONSTRAINT planning_week_templates_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_week_templates_idx_planning_week_templates_merchan ON public.planning_week_templates USING btree (merchant_id);


-- public.planning_weeks definition

-- Drop table

-- DROP TABLE public.planning_weeks;

CREATE TABLE public.planning_weeks (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"label" varchar(150) NULL,
	start_date date NOT NULL,
	end_date date NOT NULL,
	status public."planning_weeks_status_enum" DEFAULT 'draft'::planning_weeks_status_enum NOT NULL,
	published_at timestamptz NULL,
	notes text NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT planning_weeks_created_at_not_null NOT NULL created_at,
	CONSTRAINT planning_weeks_enabled_not_null NOT NULL enabled,
	CONSTRAINT planning_weeks_end_date_not_null NOT NULL end_date,
	CONSTRAINT planning_weeks_id_not_null NOT NULL id,
	CONSTRAINT planning_weeks_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT planning_weeks_pkey PRIMARY KEY (id),
	CONSTRAINT planning_weeks_start_date_not_null NOT NULL start_date,
	CONSTRAINT planning_weeks_status_not_null NOT NULL status,
	CONSTRAINT planning_weeks_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_planning_weeks_idx_planning_weeks_merchant ON public.planning_weeks USING btree (merchant_id);
CREATE INDEX idx_planning_weeks_idx_planning_weeks_merchant_start ON public.planning_weeks USING btree (merchant_id, start_date, enabled);
CREATE INDEX idx_planning_weeks_idx_planning_weeks_range ON public.planning_weeks USING btree (start_date, end_date);


-- public.platform_billing_customers definition

-- Drop table

-- DROP TABLE public.platform_billing_customers;

CREATE TABLE public.platform_billing_customers (
	id text NOT NULL,
	merchant_id text NOT NULL,
	stripe_customer_id text NOT NULL,
	is_primary_for_merchant bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT platform_billing_customers_created_at_not_null NOT NULL created_at,
	CONSTRAINT platform_billing_customers_id_not_null NOT NULL id,
	CONSTRAINT platform_billing_customers_is_primary_for_merchant_not_null NOT NULL is_primary_for_merchant,
	CONSTRAINT platform_billing_customers_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT platform_billing_customers_pkey PRIMARY KEY (id),
	CONSTRAINT platform_billing_customers_stripe_customer_id_not_null NOT NULL stripe_customer_id
);
CREATE UNIQUE INDEX idx_platform_billing_customers_merchant_id ON public.platform_billing_customers USING btree (merchant_id);
CREATE INDEX idx_platform_billing_customers_stripe_customer_id ON public.platform_billing_customers USING btree (stripe_customer_id);


-- public.pricing_catalog definition

-- Drop table

-- DROP TABLE public.pricing_catalog;

CREATE TABLE public.pricing_catalog (
	id text NOT NULL,
	kind text NOT NULL,
	code text NOT NULL,
	package_name text NULL,
	"label" text NOT NULL,
	monthly_price_cents int4 NOT NULL,
	annual_price_cents int4 NULL,
	included_modules_count int4 NULL,
	per_unit_price_cents int4 NULL,
	per_unit_label text NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	stripe_price_id text NULL,
	per_unit_stripe_price_id text NULL,
	CONSTRAINT pricing_catalog_code_not_null NOT NULL code,
	CONSTRAINT pricing_catalog_created_at_not_null NOT NULL created_at,
	CONSTRAINT pricing_catalog_id_not_null NOT NULL id,
	CONSTRAINT pricing_catalog_kind_code_key UNIQUE (kind, code),
	CONSTRAINT pricing_catalog_kind_not_null NOT NULL kind,
	CONSTRAINT pricing_catalog_label_not_null NOT NULL label,
	CONSTRAINT pricing_catalog_monthly_price_cents_not_null NOT NULL monthly_price_cents,
	CONSTRAINT pricing_catalog_pkey PRIMARY KEY (id)
);


-- public.printers definition

-- Drop table

-- DROP TABLE public.printers;

CREATE TABLE public.printers (
	printer_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(255) NOT NULL,
	connection_type varchar(20) NOT NULL,
	ip_address varchar(45) NULL,
	port int4 DEFAULT 9100 NOT NULL,
	bluetooth_address varchar(17) NULL,
	"language" varchar(10) NOT NULL,
	"role" varchar(30) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	production_product_ids text NULL,
	created_at timestamptz DEFAULT now() NULL,
	updated_at timestamptz DEFAULT now() NULL,
	paper_width_mm int4 DEFAULT 80 NOT NULL,
	label_format varchar(30) NULL,
	CONSTRAINT printers_connection_type_not_null NOT NULL connection_type,
	CONSTRAINT printers_enabled_not_null NOT NULL enabled,
	CONSTRAINT printers_language_not_null NOT NULL language,
	CONSTRAINT printers_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT printers_name_not_null NOT NULL name,
	CONSTRAINT printers_paper_width_mm_not_null NOT NULL paper_width_mm,
	CONSTRAINT printers_pkey PRIMARY KEY (printer_id),
	CONSTRAINT printers_port_not_null NOT NULL port,
	CONSTRAINT printers_printer_id_not_null NOT NULL printer_id,
	CONSTRAINT printers_role_not_null NOT NULL role
);


-- public.product_allergens definition

-- Drop table

-- DROP TABLE public.product_allergens;

CREATE TABLE public.product_allergens (
	product_id varchar(255) NOT NULL,
	allergen_id varchar(255) NOT NULL,
	CONSTRAINT product_allergens_allergen_id_not_null NOT NULL allergen_id,
	CONSTRAINT product_allergens_pkey PRIMARY KEY (product_id, allergen_id),
	CONSTRAINT product_allergens_product_id_not_null NOT NULL product_id
);


-- public.product_configurable_attribute definition

-- Drop table

-- DROP TABLE public.product_configurable_attribute;

CREATE TABLE public.product_configurable_attribute (
	product_id varchar(64) NOT NULL,
	configurable_attribute_id varchar(64) NOT NULL,
	num_order int4 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT product_configurable_attribu_configurable_attribute_id_not_null NOT NULL configurable_attribute_id,
	CONSTRAINT product_configurable_attribute_enabled_not_null NOT NULL enabled,
	CONSTRAINT product_configurable_attribute_num_order_not_null NOT NULL num_order,
	CONSTRAINT product_configurable_attribute_pkey PRIMARY KEY (configurable_attribute_id, product_id),
	CONSTRAINT product_configurable_attribute_product_id_not_null NOT NULL product_id
);


-- public.product_marketing_categories definition

-- Drop table

-- DROP TABLE public.product_marketing_categories;

CREATE TABLE public.product_marketing_categories (
	product_id varchar(64) NOT NULL,
	marketing_category_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT product_marketing_categories_created_at_not_null NOT NULL created_at,
	CONSTRAINT product_marketing_categories_marketing_category_id_not_null NOT NULL marketing_category_id,
	CONSTRAINT product_marketing_categories_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT product_marketing_categories_pkey PRIMARY KEY (product_id),
	CONSTRAINT product_marketing_categories_product_id_not_null NOT NULL product_id,
	CONSTRAINT product_marketing_categories_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_product_marketing_categories_idx_product_marketing_categori ON public.product_marketing_categories USING btree (merchant_id, marketing_category_id);


-- public.product_production_profiles definition

-- Drop table

-- DROP TABLE public.product_production_profiles;

CREATE TABLE public.product_production_profiles (
	production_profile_id varchar(64) NOT NULL,
	product_id varchar(64) NOT NULL,
	should_produce bool DEFAULT false NOT NULL,
	should_monitor bool DEFAULT false NOT NULL,
	CONSTRAINT product_production_profiles_pkey PRIMARY KEY (production_profile_id, product_id),
	CONSTRAINT product_production_profiles_product_id_not_null NOT NULL product_id,
	CONSTRAINT product_production_profiles_production_profile_id_not_null NOT NULL production_profile_id,
	CONSTRAINT product_production_profiles_should_monitor_not_null NOT NULL should_monitor,
	CONSTRAINT product_production_profiles_should_produce_not_null NOT NULL should_produce
);


-- public.product_tags definition

-- Drop table

-- DROP TABLE public.product_tags;

CREATE TABLE public.product_tags (
	product_id varchar(255) NOT NULL,
	tag_id varchar(255) NOT NULL,
	CONSTRAINT product_tags_pkey PRIMARY KEY (product_id, tag_id),
	CONSTRAINT product_tags_product_id_not_null NOT NULL product_id,
	CONSTRAINT product_tags_tag_id_not_null NOT NULL tag_id
);


-- public.productcateg definition

-- Drop table

-- DROP TABLE public.productcateg;

CREATE TABLE public.productcateg (
	categ_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	merchant_categ_id varchar(20) NOT NULL,
	categ_name text NOT NULL,
	categ_order int4 NOT NULL,
	bg_color varchar(9) DEFAULT '#ffffff'::character varying NOT NULL,
	available bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	image_url varchar(512) NULL,
	course_step int2 NULL,
	CONSTRAINT chk_productcateg_course_step CHECK (((course_step IS NULL) OR ((course_step >= 1) AND (course_step <= 20)))),
	CONSTRAINT productcateg_available_not_null NOT NULL available,
	CONSTRAINT productcateg_bg_color_not_null NOT NULL bg_color,
	CONSTRAINT productcateg_categ_id_not_null NOT NULL categ_id,
	CONSTRAINT productcateg_categ_name_not_null NOT NULL categ_name,
	CONSTRAINT productcateg_categ_order_not_null NOT NULL categ_order,
	CONSTRAINT productcateg_enabled_not_null NOT NULL enabled,
	CONSTRAINT productcateg_merchant_categ_id_not_null NOT NULL merchant_categ_id,
	CONSTRAINT productcateg_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT productcateg_pkey PRIMARY KEY (categ_id)
);


-- public.production_profiles definition

-- Drop table

-- DROP TABLE public.production_profiles;

CREATE TABLE public.production_profiles (
	production_profile_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(255) NOT NULL,
	split_by_source bool DEFAULT true NOT NULL,
	display_only_paid_orders bool DEFAULT false NOT NULL,
	load_slot_interval_minutes int4 DEFAULT 15 NOT NULL,
	load_slot_duration_hours int4 DEFAULT 4 NOT NULL,
	load_max_capacity_count int4 DEFAULT 15 NOT NULL,
	created_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	updated_at timestamp DEFAULT CURRENT_TIMESTAMP NOT NULL,
	CONSTRAINT production_profiles_created_at_not_null NOT NULL created_at,
	CONSTRAINT production_profiles_display_only_paid_orders_not_null NOT NULL display_only_paid_orders,
	CONSTRAINT production_profiles_load_max_capacity_count_not_null NOT NULL load_max_capacity_count,
	CONSTRAINT production_profiles_load_slot_duration_hours_not_null NOT NULL load_slot_duration_hours,
	CONSTRAINT production_profiles_load_slot_interval_minutes_not_null NOT NULL load_slot_interval_minutes,
	CONSTRAINT production_profiles_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT production_profiles_name_not_null NOT NULL name,
	CONSTRAINT production_profiles_pkey PRIMARY KEY (production_profile_id),
	CONSTRAINT production_profiles_production_profile_id_not_null NOT NULL production_profile_id,
	CONSTRAINT production_profiles_split_by_source_not_null NOT NULL split_by_source,
	CONSTRAINT production_profiles_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_production_profiles_merchant ON public.production_profiles USING btree (merchant_id);


-- public.products definition

-- Drop table

-- DROP TABLE public.products;

CREATE TABLE public.products (
	product_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	by_product_of int4 NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(255) NOT NULL,
	product_desc text NULL,
	img text NULL,
	image_url text NULL,
	bg_color varchar(11) DEFAULT '#ffffff'::character varying NOT NULL,
	production_color varchar(11) NULL,
	display_order int4 DEFAULT 0 NOT NULL,
	price int4 NOT NULL,
	price_take_away int4 DEFAULT 0 NOT NULL,
	price_delivery int4 DEFAULT 0 NOT NULL,
	price_uber_eats int4 DEFAULT 0 NOT NULL,
	price_deliveroo int4 DEFAULT 0 NOT NULL,
	available_in bool DEFAULT true NOT NULL,
	available_take_away bool DEFAULT true NOT NULL,
	available_delivery bool DEFAULT true NOT NULL,
	tva_in_id int4 DEFAULT 0 NOT NULL,
	tva_delivery_id int4 DEFAULT 0 NOT NULL,
	tva_take_away_id int4 DEFAULT 0 NOT NULL,
	category varchar(30) NOT NULL,
	status varchar(20) DEFAULT '1'::character varying NOT NULL,
	is_product_group bool DEFAULT false NOT NULL,
	is_available_on_sno bool DEFAULT true NOT NULL,
	is_available_on_kiosk bool DEFAULT true NOT NULL,
	sync_deliveroo bool DEFAULT true NOT NULL,
	sync_uber_eats bool DEFAULT true NOT NULL,
	available bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	is_popular bool DEFAULT false NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	contains_alcohol bool DEFAULT false NOT NULL,
	CONSTRAINT products_available_delivery_not_null NOT NULL available_delivery,
	CONSTRAINT products_available_in_not_null NOT NULL available_in,
	CONSTRAINT products_available_not_null NOT NULL available,
	CONSTRAINT products_available_take_away_not_null NOT NULL available_take_away,
	CONSTRAINT products_bg_color_not_null NOT NULL bg_color,
	CONSTRAINT products_category_not_null NOT NULL category,
	CONSTRAINT products_contains_alcohol_not_null NOT NULL contains_alcohol,
	CONSTRAINT products_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT products_display_order_not_null NOT NULL display_order,
	CONSTRAINT products_enabled_not_null NOT NULL enabled,
	CONSTRAINT products_is_available_on_kiosk_not_null NOT NULL is_available_on_kiosk,
	CONSTRAINT products_is_available_on_sno_not_null NOT NULL is_available_on_sno,
	CONSTRAINT products_is_product_group_not_null NOT NULL is_product_group,
	CONSTRAINT products_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT products_name_not_null NOT NULL name,
	CONSTRAINT products_pkey PRIMARY KEY (product_id, merchant_id),
	CONSTRAINT products_price_deliveroo_not_null NOT NULL price_deliveroo,
	CONSTRAINT products_price_delivery_not_null NOT NULL price_delivery,
	CONSTRAINT products_price_not_null NOT NULL price,
	CONSTRAINT products_price_take_away_not_null NOT NULL price_take_away,
	CONSTRAINT products_price_uber_eats_not_null NOT NULL price_uber_eats,
	CONSTRAINT products_product_id_not_null NOT NULL product_id,
	CONSTRAINT products_status_not_null NOT NULL status,
	CONSTRAINT products_sync_deliveroo_not_null NOT NULL sync_deliveroo,
	CONSTRAINT products_sync_uber_eats_not_null NOT NULL sync_uber_eats,
	CONSTRAINT products_tva_delivery_id_not_null NOT NULL tva_delivery_id,
	CONSTRAINT products_tva_in_id_not_null NOT NULL tva_in_id,
	CONSTRAINT products_tva_take_away_id_not_null NOT NULL tva_take_away_id
);


-- public.purchased_components definition

-- Drop table

-- DROP TABLE public.purchased_components;

CREATE TABLE public.purchased_components (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	component_id int4 NOT NULL,
	barcode varchar(25) NOT NULL,
	price float4 NOT NULL,
	quantity int4 NOT NULL,
	uom int4 NOT NULL,
	remaining_quantity float4 DEFAULT 0 NOT NULL,
	bought_quantity int4 NOT NULL,
	registration_date timestamptz DEFAULT now() NOT NULL,
	empty_date timestamptz DEFAULT now() NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT purchased_components_barcode_not_null NOT NULL barcode,
	CONSTRAINT purchased_components_bought_quantity_not_null NOT NULL bought_quantity,
	CONSTRAINT purchased_components_component_id_not_null NOT NULL component_id,
	CONSTRAINT purchased_components_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT purchased_components_empty_date_not_null NOT NULL empty_date,
	CONSTRAINT purchased_components_id_not_null NOT NULL id,
	CONSTRAINT purchased_components_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT purchased_components_pkey PRIMARY KEY (id),
	CONSTRAINT purchased_components_price_not_null NOT NULL price,
	CONSTRAINT purchased_components_quantity_not_null NOT NULL quantity,
	CONSTRAINT purchased_components_registration_date_not_null NOT NULL registration_date,
	CONSTRAINT purchased_components_remaining_quantity_not_null NOT NULL remaining_quantity,
	CONSTRAINT purchased_components_uom_not_null NOT NULL uom
);


-- public.qrcodes definition

-- Drop table

-- DROP TABLE public.qrcodes;

CREATE TABLE public.qrcodes (
	qr_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	description varchar(70) NULL,
	user_id varchar(64) NULL,
	location_id int4 NULL,
	menu_only bool DEFAULT false NOT NULL,
	delivery int2 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	mywelloresto_flag bool DEFAULT false NOT NULL,
	code text NOT NULL,
	last_waiter_call timestamptz NULL,
	creation_date timestamptz DEFAULT now() NULL,
	deleted bool DEFAULT false NOT NULL,
	CONSTRAINT qrcodes_code_not_null NOT NULL code,
	CONSTRAINT qrcodes_deleted_not_null NOT NULL deleted,
	CONSTRAINT qrcodes_delivery_not_null NOT NULL delivery,
	CONSTRAINT qrcodes_enabled_not_null NOT NULL enabled,
	CONSTRAINT qrcodes_menu_only_not_null NOT NULL menu_only,
	CONSTRAINT qrcodes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT qrcodes_mywelloresto_flag_not_null NOT NULL mywelloresto_flag,
	CONSTRAINT qrcodes_pkey PRIMARY KEY (qr_id),
	CONSTRAINT qrcodes_qr_id_not_null NOT NULL qr_id
);
CREATE UNIQUE INDEX qrcodes_code_key ON public.qrcodes USING btree (code);


-- public.receipts definition

-- Drop table

-- DROP TABLE public.receipts;

CREATE TABLE public.receipts (
	receipt_id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	order_id int4 NOT NULL,
	receipt_number varchar(50) NOT NULL,
	total_ttc int4 NOT NULL,
	total_ht int4 NOT NULL,
	tax_details jsonb NOT NULL,
	items_snapshot jsonb NOT NULL,
	payments_snapshot jsonb NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	prev_hash varchar(64) NULL,
	hash varchar(64) NOT NULL,
	signature text NOT NULL,
	hash_version int2 DEFAULT 1 NOT NULL,
	CONSTRAINT receipts_created_at_not_null NOT NULL created_at,
	CONSTRAINT receipts_hash_not_null NOT NULL hash,
	CONSTRAINT receipts_hash_version_not_null NOT NULL hash_version,
	CONSTRAINT receipts_items_snapshot_not_null NOT NULL items_snapshot,
	CONSTRAINT receipts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT receipts_order_id_not_null NOT NULL order_id,
	CONSTRAINT receipts_payments_snapshot_not_null NOT NULL payments_snapshot,
	CONSTRAINT receipts_pkey PRIMARY KEY (receipt_id),
	CONSTRAINT receipts_receipt_id_not_null NOT NULL receipt_id,
	CONSTRAINT receipts_receipt_number_not_null NOT NULL receipt_number,
	CONSTRAINT receipts_signature_not_null NOT NULL signature,
	CONSTRAINT receipts_tax_details_not_null NOT NULL tax_details,
	CONSTRAINT receipts_total_ht_not_null NOT NULL total_ht,
	CONSTRAINT receipts_total_ttc_not_null NOT NULL total_ttc
);
CREATE INDEX idx_receipts_fiscal_chain_head ON public.receipts USING btree (merchant_id, created_at DESC, receipt_number DESC);
CREATE INDEX idx_receipts_order_id ON public.receipts USING btree (order_id, created_at DESC);
CREATE UNIQUE INDEX uq_receipts_merchant_receipt_number ON public.receipts USING btree (merchant_id, receipt_number);


-- public.recipes definition

-- Drop table

-- DROP TABLE public.recipes;

CREATE TABLE public.recipes (
	recipe_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	product_id int4 NOT NULL,
	preparation_time int4 DEFAULT 0 NOT NULL,
	CONSTRAINT recipes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT recipes_pkey PRIMARY KEY (recipe_id),
	CONSTRAINT recipes_preparation_time_not_null NOT NULL preparation_time,
	CONSTRAINT recipes_product_id_not_null NOT NULL product_id,
	CONSTRAINT recipes_recipe_id_not_null NOT NULL recipe_id
);


-- public.requires definition

-- Drop table

-- DROP TABLE public.requires;

CREATE TABLE public.requires (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	recipe_id int4 NOT NULL,
	component_id int4 NULL,
	consumable_id int4 NULL,
	quantity float8 DEFAULT 0 NOT NULL,
	unit_of_measure int4 NOT NULL,
	in_orders bool DEFAULT true NOT NULL,
	take_away_orders bool DEFAULT true NOT NULL,
	delivery_orders bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	last_update timestamptz NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT requires_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT requires_delivery_orders_not_null NOT NULL delivery_orders,
	CONSTRAINT requires_enabled_not_null NOT NULL enabled,
	CONSTRAINT requires_id_not_null NOT NULL id,
	CONSTRAINT requires_in_orders_not_null NOT NULL in_orders,
	CONSTRAINT requires_pkey PRIMARY KEY (id),
	CONSTRAINT requires_quantity_not_null NOT NULL quantity,
	CONSTRAINT requires_recipe_id_not_null NOT NULL recipe_id,
	CONSTRAINT requires_take_away_orders_not_null NOT NULL take_away_orders,
	CONSTRAINT requires_unit_of_measure_not_null NOT NULL unit_of_measure
);


-- public.restaurant_ticket definition

-- Drop table

-- DROP TABLE public.restaurant_ticket;

CREATE TABLE public.restaurant_ticket (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	payment_id int4 NULL,
	barcode varchar(20) NULL,
	CONSTRAINT restaurant_ticket_id_not_null NOT NULL id,
	CONSTRAINT restaurant_ticket_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT restaurant_ticket_pkey PRIMARY KEY (id)
);


-- public.review_request_optouts definition

-- Drop table

-- DROP TABLE public.review_request_optouts;

CREATE TABLE public.review_request_optouts (
	merchant_id varchar(64) NOT NULL,
	email_hash bpchar(64) NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT review_request_optouts_created_at_not_null NOT NULL created_at,
	CONSTRAINT review_request_optouts_email_hash_not_null NOT NULL email_hash,
	CONSTRAINT review_request_optouts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT review_request_optouts_pkey PRIMARY KEY (merchant_id, email_hash)
);


-- public.review_requests definition

-- Drop table

-- DROP TABLE public.review_requests;

CREATE TABLE public.review_requests (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	order_id varchar(64) NOT NULL,
	email_hash bpchar(64) NOT NULL,
	"token" varchar(64) NOT NULL,
	status varchar(20) NOT NULL,
	provider_message_id varchar(255) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	sent_at timestamptz NULL,
	CONSTRAINT chk_review_requests_status CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'sent'::character varying, 'failed'::character varying, 'skipped_opt_out'::character varying, 'skipped_recent'::character varying, 'skipped_invalid'::character varying])::text[]))),
	CONSTRAINT review_requests_created_at_not_null NOT NULL created_at,
	CONSTRAINT review_requests_email_hash_not_null NOT NULL email_hash,
	CONSTRAINT review_requests_id_not_null NOT NULL id,
	CONSTRAINT review_requests_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT review_requests_order_id_not_null NOT NULL order_id,
	CONSTRAINT review_requests_pkey PRIMARY KEY (id),
	CONSTRAINT review_requests_status_not_null NOT NULL status,
	CONSTRAINT review_requests_token_not_null NOT NULL token,
	CONSTRAINT uq_review_requests_order UNIQUE (order_id),
	CONSTRAINT uq_review_requests_token UNIQUE (token)
);
CREATE INDEX idx_review_requests_merchant_email ON public.review_requests USING btree (merchant_id, email_hash, created_at);


-- public.roles definition

-- Drop table

-- DROP TABLE public.roles;

CREATE TABLE public.roles (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(150) NOT NULL,
	description text DEFAULT ''::text NOT NULL,
	system_key varchar(16) NULL,
	"version" int4 DEFAULT 1 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	archived_at timestamptz NULL,
	CONSTRAINT roles_created_at_not_null NOT NULL created_at,
	CONSTRAINT roles_description_not_null NOT NULL description,
	CONSTRAINT roles_id_not_null NOT NULL id,
	CONSTRAINT roles_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT roles_name_not_null NOT NULL name,
	CONSTRAINT roles_pkey PRIMARY KEY (id),
	CONSTRAINT roles_system_key_check CHECK (((system_key IS NULL) OR ((system_key)::text = ANY ((ARRAY['admin'::character varying, 'staff'::character varying])::text[])))),
	CONSTRAINT roles_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT roles_version_not_null NOT NULL version
);
CREATE INDEX idx_roles_merchant_id ON public.roles USING btree (merchant_id);
CREATE UNIQUE INDEX idx_roles_merchant_name_active ON public.roles USING btree (merchant_id, lower((name)::text)) WHERE (archived_at IS NULL);
CREATE UNIQUE INDEX idx_roles_merchant_system_key ON public.roles USING btree (merchant_id, system_key) WHERE (system_key IS NOT NULL);


-- public.scannorder_session definition

-- Drop table

-- DROP TABLE public.scannorder_session;

CREATE TABLE public.scannorder_session (
	user_code varchar(255) NOT NULL,
	user_name varchar(40) NOT NULL,
	CONSTRAINT scannorder_session_pkey PRIMARY KEY (user_code),
	CONSTRAINT scannorder_session_user_code_not_null NOT NULL user_code,
	CONSTRAINT scannorder_session_user_name_not_null NOT NULL user_name
);


-- public.scannorder_settings definition

-- Drop table

-- DROP TABLE public.scannorder_settings;

CREATE TABLE public.scannorder_settings (
	merchant_id varchar(64) NOT NULL,
	activated bool DEFAULT false NOT NULL,
	show_address bool DEFAULT false NOT NULL,
	header_background text NULL,
	header_background_url varchar(255) NULL,
	home_page bool DEFAULT false NOT NULL,
	home_page_title varchar(50) NULL,
	home_page_desc text NULL,
	info_popup_enabled bool DEFAULT false NOT NULL,
	info_popup_title text DEFAULT 'Wow, Attends une seconde !'::text NOT NULL,
	info_popup_content text DEFAULT '''La vente d\''alcool est réservée à un public majeur. L\''abus d\''alcool est dangereux pour la santé, consommez avec modération !'''::text NOT NULL,
	info_popup_button_content text DEFAULT 'J''ai compris !'::text NOT NULL,
	product_bg_color varchar(9) DEFAULT '#ffffff'::character varying NOT NULL,
	nav_bg_color varchar(9) DEFAULT '#ffffff'::character varying NOT NULL,
	bg_color varchar(9) DEFAULT '#f5f5f5'::character varying NOT NULL,
	btn_color varchar(9) DEFAULT '#0259b6'::character varying NOT NULL,
	btn_text_color varchar(9) DEFAULT '#ffffff'::character varying NOT NULL,
	product_categ_bg_color varchar(9) DEFAULT '#ffffff'::character varying NOT NULL,
	product_categ_text_color varchar(9) DEFAULT '#927c0c'::character varying NOT NULL,
	popup_bg_color varchar(9) DEFAULT '#f2f2f2'::character varying NOT NULL,
	popup_text_color varchar(9) DEFAULT '#000000'::character varying NOT NULL,
	ad_text_color varchar(9) DEFAULT '#b3b3b3'::character varying NOT NULL,
	home_text_color varchar(9) DEFAULT '#5e5e5e'::character varying NOT NULL,
	product_text_color varchar(9) DEFAULT '#000000'::character varying NOT NULL,
	discount_color varchar(11) DEFAULT '#227e00'::character varying NOT NULL,
	discount_text_color varchar(11) DEFAULT '#ffffff'::character varying NOT NULL,
	border_radius varchar(8) DEFAULT '21'::character varying NOT NULL,
	shadow_style varchar(8) DEFAULT '0'::character varying NOT NULL,
	delivery_type int4 DEFAULT 1 NOT NULL,
	enable_payments bool DEFAULT false NOT NULL,
	variable_fees float8 DEFAULT 0.007 NOT NULL,
	fixed_fees int4 DEFAULT 15 NOT NULL,
	users_default_name varchar(40) DEFAULT 'Utilisateur'::character varying NOT NULL,
	take_away_enabled bool DEFAULT true NOT NULL,
	take_away_available bool DEFAULT true NOT NULL,
	delivery_enabled bool DEFAULT true NOT NULL,
	delivery_available bool DEFAULT true NOT NULL,
	in_enabled bool DEFAULT false NOT NULL,
	in_available bool DEFAULT false NOT NULL,
	seo_title varchar(255) NOT NULL,
	seo_description varchar(512) NOT NULL,
	seo_keywords varchar(512) NOT NULL,
	seo_cuisine_type varchar(255) NOT NULL,
	commission_rate int4 DEFAULT 0 NOT NULL,
	last_sync timestamptz NULL,
	synced_items int4 DEFAULT 0 NOT NULL,
	logo_url varchar(512) NULL,
	banner_url varchar(512) NULL,
	header_title varchar(255) NULL,
	header_text varchar(512) NULL,
	cgv_link varchar(512) NULL,
	return_policy_link varchar(512) NULL,
	legal_notices_link varchar(512) NULL,
	takeaway_auto_accept bool DEFAULT false NOT NULL,
	delivery_auto_accept bool DEFAULT false NOT NULL,
	closed_until timestamptz NULL,
	extra_prep_minutes int4 NULL,
	extra_prep_until timestamptz NULL,
	storefront_enabled bool DEFAULT true NOT NULL,
	seo_links text NULL,
	seo_updated_at timestamptz NULL,
	google_place_id varchar(255) NULL,
	google_maps_url text NULL,
	google_review_url text NULL,
	review_request_enabled bool DEFAULT false NOT NULL,
	CONSTRAINT scannorder_settings_activated_not_null NOT NULL activated,
	CONSTRAINT scannorder_settings_ad_text_color_not_null NOT NULL ad_text_color,
	CONSTRAINT scannorder_settings_bg_color_not_null NOT NULL bg_color,
	CONSTRAINT scannorder_settings_border_radius_not_null NOT NULL border_radius,
	CONSTRAINT scannorder_settings_btn_color_not_null NOT NULL btn_color,
	CONSTRAINT scannorder_settings_btn_text_color_not_null NOT NULL btn_text_color,
	CONSTRAINT scannorder_settings_commission_rate_not_null NOT NULL commission_rate,
	CONSTRAINT scannorder_settings_delivery_auto_accept_not_null NOT NULL delivery_auto_accept,
	CONSTRAINT scannorder_settings_delivery_available_not_null NOT NULL delivery_available,
	CONSTRAINT scannorder_settings_delivery_enabled_not_null NOT NULL delivery_enabled,
	CONSTRAINT scannorder_settings_delivery_type_not_null NOT NULL delivery_type,
	CONSTRAINT scannorder_settings_discount_color_not_null NOT NULL discount_color,
	CONSTRAINT scannorder_settings_discount_text_color_not_null NOT NULL discount_text_color,
	CONSTRAINT scannorder_settings_enable_payments_not_null NOT NULL enable_payments,
	CONSTRAINT scannorder_settings_fixed_fees_not_null NOT NULL fixed_fees,
	CONSTRAINT scannorder_settings_home_page_not_null NOT NULL home_page,
	CONSTRAINT scannorder_settings_home_text_color_not_null NOT NULL home_text_color,
	CONSTRAINT scannorder_settings_in_available_not_null NOT NULL in_available,
	CONSTRAINT scannorder_settings_in_enabled_not_null NOT NULL in_enabled,
	CONSTRAINT scannorder_settings_info_popup_button_content_not_null NOT NULL info_popup_button_content,
	CONSTRAINT scannorder_settings_info_popup_content_not_null NOT NULL info_popup_content,
	CONSTRAINT scannorder_settings_info_popup_enabled_not_null NOT NULL info_popup_enabled,
	CONSTRAINT scannorder_settings_info_popup_title_not_null NOT NULL info_popup_title,
	CONSTRAINT scannorder_settings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT scannorder_settings_nav_bg_color_not_null NOT NULL nav_bg_color,
	CONSTRAINT scannorder_settings_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT scannorder_settings_popup_bg_color_not_null NOT NULL popup_bg_color,
	CONSTRAINT scannorder_settings_popup_text_color_not_null NOT NULL popup_text_color,
	CONSTRAINT scannorder_settings_product_bg_color_not_null NOT NULL product_bg_color,
	CONSTRAINT scannorder_settings_product_categ_bg_color_not_null NOT NULL product_categ_bg_color,
	CONSTRAINT scannorder_settings_product_categ_text_color_not_null NOT NULL product_categ_text_color,
	CONSTRAINT scannorder_settings_product_text_color_not_null NOT NULL product_text_color,
	CONSTRAINT scannorder_settings_review_request_enabled_not_null NOT NULL review_request_enabled,
	CONSTRAINT scannorder_settings_seo_cuisine_type_not_null NOT NULL seo_cuisine_type,
	CONSTRAINT scannorder_settings_seo_description_not_null NOT NULL seo_description,
	CONSTRAINT scannorder_settings_seo_keywords_not_null NOT NULL seo_keywords,
	CONSTRAINT scannorder_settings_seo_title_not_null NOT NULL seo_title,
	CONSTRAINT scannorder_settings_shadow_style_not_null NOT NULL shadow_style,
	CONSTRAINT scannorder_settings_show_address_not_null NOT NULL show_address,
	CONSTRAINT scannorder_settings_storefront_enabled_not_null NOT NULL storefront_enabled,
	CONSTRAINT scannorder_settings_synced_items_not_null NOT NULL synced_items,
	CONSTRAINT scannorder_settings_take_away_available_not_null NOT NULL take_away_available,
	CONSTRAINT scannorder_settings_take_away_enabled_not_null NOT NULL take_away_enabled,
	CONSTRAINT scannorder_settings_takeaway_auto_accept_not_null NOT NULL takeaway_auto_accept,
	CONSTRAINT scannorder_settings_users_default_name_not_null NOT NULL users_default_name,
	CONSTRAINT scannorder_settings_variable_fees_not_null NOT NULL variable_fees
);


-- public.sepa_mandates definition

-- Drop table

-- DROP TABLE public.sepa_mandates;

CREATE TABLE public.sepa_mandates (
	id text NOT NULL,
	merchant_id text NOT NULL,
	stripe_payment_method_id text NOT NULL,
	status text NOT NULL,
	last4_iban_masked text NULL,
	accepted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT sepa_mandates_created_at_not_null NOT NULL created_at,
	CONSTRAINT sepa_mandates_id_not_null NOT NULL id,
	CONSTRAINT sepa_mandates_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT sepa_mandates_pkey PRIMARY KEY (id),
	CONSTRAINT sepa_mandates_status_not_null NOT NULL status,
	CONSTRAINT sepa_mandates_stripe_payment_method_id_not_null NOT NULL stripe_payment_method_id
);
CREATE INDEX idx_sepa_mandates_merchant_id ON public.sepa_mandates USING btree (merchant_id);


-- public.services_performed definition

-- Drop table

-- DROP TABLE public.services_performed;

CREATE TABLE public.services_performed (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	cash_desk_id int4 NOT NULL,
	cash_register_id int4 NULL,
	planned_shift_id int4 NULL,
	start_date timestamptz DEFAULT now() NOT NULL,
	clock_in_photo_url text NULL,
	end_date timestamptz NULL,
	clock_out_photo_url text NULL,
	shift_offset int4 NULL,
	shift_duration int4 NULL,
	extra_hours int4 NULL,
	confirmed bool NULL,
	CONSTRAINT services_performed_cash_desk_id_not_null NOT NULL cash_desk_id,
	CONSTRAINT services_performed_id_not_null NOT NULL id,
	CONSTRAINT services_performed_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT services_performed_pkey PRIMARY KEY (id),
	CONSTRAINT services_performed_start_date_not_null NOT NULL start_date,
	CONSTRAINT services_performed_user_id_not_null NOT NULL user_id
);


-- public.session_orderitem definition

-- Drop table

-- DROP TABLE public.session_orderitem;

CREATE TABLE public.session_orderitem (
	user_code varchar(255) NOT NULL,
	order_item_id int4 NOT NULL,
	quantity int4 NOT NULL,
	paid_quantity int4 DEFAULT 0 NOT NULL,
	payment_intent_quantity int4 DEFAULT 0 NOT NULL,
	CONSTRAINT session_orderitem_order_item_id_not_null NOT NULL order_item_id,
	CONSTRAINT session_orderitem_paid_quantity_not_null NOT NULL paid_quantity,
	CONSTRAINT session_orderitem_payment_intent_quantity_not_null NOT NULL payment_intent_quantity,
	CONSTRAINT session_orderitem_pkey PRIMARY KEY (user_code, order_item_id),
	CONSTRAINT session_orderitem_quantity_not_null NOT NULL quantity,
	CONSTRAINT session_orderitem_user_code_not_null NOT NULL user_code
);


-- public.shift_templates definition

-- Drop table

-- DROP TABLE public.shift_templates;

CREATE TABLE public.shift_templates (
	shift_template_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	created_by int4 NOT NULL,
	template_name varchar(50) NOT NULL,
	planning_role_id int4 NOT NULL,
	start_hour time NOT NULL,
	end_hour time NOT NULL,
	creation_date timestamptz NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT shift_templates_created_by_not_null NOT NULL created_by,
	CONSTRAINT shift_templates_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT shift_templates_enabled_not_null NOT NULL enabled,
	CONSTRAINT shift_templates_end_hour_not_null NOT NULL end_hour,
	CONSTRAINT shift_templates_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT shift_templates_pkey PRIMARY KEY (shift_template_id),
	CONSTRAINT shift_templates_planning_role_id_not_null NOT NULL planning_role_id,
	CONSTRAINT shift_templates_shift_template_id_not_null NOT NULL shift_template_id,
	CONSTRAINT shift_templates_start_hour_not_null NOT NULL start_hour,
	CONSTRAINT shift_templates_template_name_not_null NOT NULL template_name
);


-- public.shift_templates_items definition

-- Drop table

-- DROP TABLE public.shift_templates_items;

CREATE TABLE public.shift_templates_items (
	item_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	shift_template_id int4 NOT NULL,
	week_day int4 NOT NULL,
	CONSTRAINT shift_templates_items_item_id_not_null NOT NULL item_id,
	CONSTRAINT shift_templates_items_pkey PRIMARY KEY (item_id),
	CONSTRAINT shift_templates_items_shift_template_id_not_null NOT NULL shift_template_id,
	CONSTRAINT shift_templates_items_week_day_not_null NOT NULL week_day
);


-- public.signup_sessions definition

-- Drop table

-- DROP TABLE public.signup_sessions;

CREATE TABLE public.signup_sessions (
	id text NOT NULL,
	email text NULL,
	provider text NOT NULL,
	state text DEFAULT 'pending'::text NOT NULL,
	context_token text NULL,
	payload jsonb NULL,
	expires_at timestamptz NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT signup_sessions_created_at_not_null NOT NULL created_at,
	CONSTRAINT signup_sessions_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT signup_sessions_id_not_null NOT NULL id,
	CONSTRAINT signup_sessions_pkey PRIMARY KEY (id),
	CONSTRAINT signup_sessions_provider_not_null NOT NULL provider,
	CONSTRAINT signup_sessions_state_not_null NOT NULL state,
	CONSTRAINT signup_sessions_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_signup_sessions_created_at ON public.signup_sessions USING btree (created_at);


-- public.sno_events definition

-- Drop table

-- DROP TABLE public.sno_events;

CREATE TABLE public.sno_events (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	event_type varchar(32) NOT NULL,
	merchant_id varchar(64) NULL,
	franchise_id varchar(64) NULL,
	visit_id uuid NULL,
	"source" varchar(32) NULL,
	product_id varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT sno_events_created_at_not_null NOT NULL created_at,
	CONSTRAINT sno_events_event_type_not_null NOT NULL event_type,
	CONSTRAINT sno_events_id_not_null NOT NULL id,
	CONSTRAINT sno_events_pkey PRIMARY KEY (id),
	CONSTRAINT sno_events_type_check CHECK (((event_type)::text = ANY ((ARRAY['hub_view'::character varying, 'hub_order_click'::character varying, 'hub_reservation_click'::character varying, 'menu_view'::character varying, 'product_view'::character varying, 'add_to_cart'::character varying, 'checkout_start'::character varying, 'payment_redirect'::character varying, 'order_created'::character varying, 'reservation_click'::character varying])::text[])))
);
CREATE INDEX sno_events_created_at_idx ON public.sno_events USING btree (created_at);
CREATE INDEX sno_events_franchise_idx ON public.sno_events USING btree (franchise_id, created_at) WHERE (franchise_id IS NOT NULL);
CREATE INDEX sno_events_merchant_idx ON public.sno_events USING btree (merchant_id, created_at) WHERE (merchant_id IS NOT NULL);


-- public.sno_order_attributions definition

-- Drop table

-- DROP TABLE public.sno_order_attributions;

CREATE TABLE public.sno_order_attributions (
	order_id int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	visit_id uuid NULL,
	"source" varchar(32) NULL,
	franchise_id varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT sno_order_attributions_created_at_not_null NOT NULL created_at,
	CONSTRAINT sno_order_attributions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT sno_order_attributions_order_id_not_null NOT NULL order_id,
	CONSTRAINT sno_order_attributions_pkey PRIMARY KEY (order_id)
);
CREATE INDEX sno_order_attributions_merchant_idx ON public.sno_order_attributions USING btree (merchant_id, created_at);


-- public.stock_evolution_records definition

-- Drop table

-- DROP TABLE public.stock_evolution_records;

CREATE TABLE public.stock_evolution_records (
	record_date date NOT NULL,
	component_id int4 NOT NULL,
	stock float4 NOT NULL,
	CONSTRAINT stock_evolution_records_component_id_not_null NOT NULL component_id,
	CONSTRAINT stock_evolution_records_pkey PRIMARY KEY (record_date, component_id),
	CONSTRAINT stock_evolution_records_record_date_not_null NOT NULL record_date,
	CONSTRAINT stock_evolution_records_stock_not_null NOT NULL stock
);


-- public.stock_movements definition

-- Drop table

-- DROP TABLE public.stock_movements;

CREATE TABLE public.stock_movements (
	id varchar(50) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	component_id varchar(50) NULL,
	consumable_id varchar(50) NULL,
	product_id varchar(50) NULL,
	order_item_id varchar(50) NULL,
	order_id int4 NULL,
	"source" varchar(20) NOT NULL,
	movement varchar(20) NOT NULL,
	quantity float4 NOT NULL,
	unit_of_measure varchar(50) NOT NULL,
	"comment" varchar(255) NULL,
	component_cost int4 NULL,
	movement_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT stock_movements_id_not_null NOT NULL id,
	CONSTRAINT stock_movements_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT stock_movements_movement_date_not_null NOT NULL movement_date,
	CONSTRAINT stock_movements_movement_not_null NOT NULL movement,
	CONSTRAINT stock_movements_pkey PRIMARY KEY (id),
	CONSTRAINT stock_movements_quantity_not_null NOT NULL quantity,
	CONSTRAINT stock_movements_source_not_null NOT NULL source,
	CONSTRAINT stock_movements_unit_of_measure_not_null NOT NULL unit_of_measure,
	CONSTRAINT stock_movements_user_id_not_null NOT NULL user_id
);
CREATE INDEX idx_stock_movements_idx_stock_movements_order_id ON public.stock_movements USING btree (order_id);


-- public.stock_movements_desc definition

-- Drop table

-- DROP TABLE public.stock_movements_desc;

CREATE TABLE public.stock_movements_desc (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	lang varchar(2) NOT NULL,
	movement_desc varchar(40) NOT NULL,
	multiplier int4 NOT NULL,
	CONSTRAINT stock_movements_desc_id_not_null NOT NULL id,
	CONSTRAINT stock_movements_desc_lang_not_null NOT NULL lang,
	CONSTRAINT stock_movements_desc_movement_desc_not_null NOT NULL movement_desc,
	CONSTRAINT stock_movements_desc_multiplier_not_null NOT NULL multiplier,
	CONSTRAINT stock_movements_desc_pkey PRIMARY KEY (id, lang)
);


-- public.stock_movements_source definition

-- Drop table

-- DROP TABLE public.stock_movements_source;

CREATE TABLE public.stock_movements_source (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	lang varchar(2) NOT NULL,
	movement_source varchar(40) NOT NULL,
	CONSTRAINT stock_movements_source_id_not_null NOT NULL id,
	CONSTRAINT stock_movements_source_lang_not_null NOT NULL lang,
	CONSTRAINT stock_movements_source_movement_source_not_null NOT NULL movement_source,
	CONSTRAINT stock_movements_source_pkey PRIMARY KEY (id, lang)
);


-- public.stripe_accounts definition

-- Drop table

-- DROP TABLE public.stripe_accounts;

CREATE TABLE public.stripe_accounts (
	account_id varchar(255) NOT NULL,
	customer_id varchar(50) NULL,
	merchant_id varchar(64) NOT NULL,
	verification_status varchar(50) DEFAULT 'action_required'::character varying NOT NULL,
	terminal_location_id varchar(255) NULL,
	CONSTRAINT stripe_accounts_account_id_not_null NOT NULL account_id,
	CONSTRAINT stripe_accounts_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT stripe_accounts_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT stripe_accounts_verification_status_not_null NOT NULL verification_status
);


-- public.stripe_payments definition

-- Drop table

-- DROP TABLE public.stripe_payments;

CREATE TABLE public.stripe_payments (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	link_key varchar(100) NULL,
	order_id int4 NOT NULL,
	payment_id int4 NULL,
	payment_intent_id varchar(200) NULL,
	payment_intent_status varchar(30) DEFAULT 'REQUIRES_CONFIRMATION'::character varying NOT NULL,
	checkout_session_id text NULL,
	success_key varchar(100) NOT NULL,
	customer_email text NULL,
	stripe_session_date timestamptz DEFAULT now() NOT NULL,
	wello_resto_total_fees int4 DEFAULT 0 NOT NULL,
	stripe_total_fees int4 DEFAULT 0 NOT NULL,
	kiosk_id varchar(64) NULL,
	card_brand varchar(30) NULL,
	card_last4 varchar(4) NULL,
	card_application_preferred_name varchar(100) NULL,
	card_dedicated_file_name varchar(100) NULL,
	card_authorization_code varchar(50) NULL,
	CONSTRAINT stripe_payments_id_not_null NOT NULL id,
	CONSTRAINT stripe_payments_order_id_not_null NOT NULL order_id,
	CONSTRAINT stripe_payments_payment_intent_status_not_null NOT NULL payment_intent_status,
	CONSTRAINT stripe_payments_pkey PRIMARY KEY (id),
	CONSTRAINT stripe_payments_stripe_session_date_not_null NOT NULL stripe_session_date,
	CONSTRAINT stripe_payments_stripe_total_fees_not_null NOT NULL stripe_total_fees,
	CONSTRAINT stripe_payments_success_key_not_null NOT NULL success_key,
	CONSTRAINT stripe_payments_wello_resto_total_fees_not_null NOT NULL wello_resto_total_fees
);
CREATE UNIQUE INDEX uq_stripe_payments_stripe_order_link ON public.stripe_payments USING btree (link_key);


-- public.stripe_webhook_events definition

-- Drop table

-- DROP TABLE public.stripe_webhook_events;

CREATE TABLE public.stripe_webhook_events (
	event_id text NOT NULL,
	event_type varchar(100) NOT NULL,
	processed_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT stripe_webhook_events_event_id_not_null NOT NULL event_id,
	CONSTRAINT stripe_webhook_events_event_type_not_null NOT NULL event_type,
	CONSTRAINT stripe_webhook_events_pkey PRIMARY KEY (event_id),
	CONSTRAINT stripe_webhook_events_processed_at_not_null NOT NULL processed_at
);


-- public.sub_cash_registers definition

-- Drop table

-- DROP TABLE public.sub_cash_registers;

CREATE TABLE public.sub_cash_registers (
	cash_register_id int4 NOT NULL,
	sub_cash_register_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	device_id varchar(50) NOT NULL,
	cash_fund int4 NOT NULL,
	start_date timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT sub_cash_registers_cash_fund_not_null NOT NULL cash_fund,
	CONSTRAINT sub_cash_registers_cash_register_id_not_null NOT NULL cash_register_id,
	CONSTRAINT sub_cash_registers_device_id_not_null NOT NULL device_id,
	CONSTRAINT sub_cash_registers_pkey PRIMARY KEY (sub_cash_register_id, cash_register_id),
	CONSTRAINT sub_cash_registers_start_date_not_null NOT NULL start_date,
	CONSTRAINT sub_cash_registers_sub_cash_register_id_not_null NOT NULL sub_cash_register_id
);


-- public.subscription_dunning definition

-- Drop table

-- DROP TABLE public.subscription_dunning;

CREATE TABLE public.subscription_dunning (
	merchant_id text NOT NULL,
	first_failed_at timestamptz NOT NULL,
	second_failed_at timestamptz NULL,
	suspension_deadline timestamptz NULL,
	reminder_count int4 DEFAULT 0 NOT NULL,
	last_reminder_sent_at timestamptz NULL,
	final_notice_sent_at timestamptz NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT subscription_dunning_first_failed_at_not_null NOT NULL first_failed_at,
	CONSTRAINT subscription_dunning_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT subscription_dunning_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT subscription_dunning_reminder_count_not_null NOT NULL reminder_count,
	CONSTRAINT subscription_dunning_updated_at_not_null NOT NULL updated_at
);


-- public.subscription_invoice_documents definition

-- Drop table

-- DROP TABLE public.subscription_invoice_documents;

CREATE TABLE public.subscription_invoice_documents (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	stripe_invoice_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"number" varchar(64) NULL,
	amount_paid int8 NOT NULL,
	currency varchar(8) DEFAULT 'eur'::character varying NOT NULL,
	period_start timestamptz NULL,
	period_end timestamptz NULL,
	paid_at timestamptz NULL,
	status varchar(16) DEFAULT 'pending'::character varying NOT NULL,
	attempts int4 DEFAULT 0 NOT NULL,
	last_error text NULL,
	recipient varchar(255) NULL,
	pdf_key varchar(512) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	sent_at timestamptz NULL,
	CONSTRAINT subscription_invoice_documents_amount_paid_not_null NOT NULL amount_paid,
	CONSTRAINT subscription_invoice_documents_attempts_not_null NOT NULL attempts,
	CONSTRAINT subscription_invoice_documents_created_at_not_null NOT NULL created_at,
	CONSTRAINT subscription_invoice_documents_currency_not_null NOT NULL currency,
	CONSTRAINT subscription_invoice_documents_id_not_null NOT NULL id,
	CONSTRAINT subscription_invoice_documents_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT subscription_invoice_documents_pkey PRIMARY KEY (id),
	CONSTRAINT subscription_invoice_documents_status_check CHECK (((status)::text = ANY ((ARRAY['pending'::character varying, 'done'::character varying, 'failed'::character varying])::text[]))),
	CONSTRAINT subscription_invoice_documents_status_not_null NOT NULL status,
	CONSTRAINT subscription_invoice_documents_stripe_invoice_id_not_null NOT NULL stripe_invoice_id,
	CONSTRAINT uq_subscription_invoice_documents_invoice UNIQUE (stripe_invoice_id)
);
CREATE INDEX idx_subscription_invoice_documents_merchant ON public.subscription_invoice_documents USING btree (merchant_id, paid_at);
CREATE INDEX idx_subscription_invoice_documents_pending ON public.subscription_invoice_documents USING btree (id) WHERE ((status)::text = 'pending'::text);


-- public.subscription_invoices definition

-- Drop table

-- DROP TABLE public.subscription_invoices;

CREATE TABLE public.subscription_invoices (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	invoice_id varchar(50) NOT NULL,
	status int4 DEFAULT 0 NOT NULL,
	invoice_date timestamptz DEFAULT now() NOT NULL,
	amount int4 NOT NULL,
	payment_date timestamptz NULL,
	"comment" varchar(150) NULL,
	CONSTRAINT subscription_invoices_amount_not_null NOT NULL amount,
	CONSTRAINT subscription_invoices_id_not_null NOT NULL id,
	CONSTRAINT subscription_invoices_invoice_date_not_null NOT NULL invoice_date,
	CONSTRAINT subscription_invoices_invoice_id_not_null NOT NULL invoice_id,
	CONSTRAINT subscription_invoices_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT subscription_invoices_pkey PRIMARY KEY (id),
	CONSTRAINT subscription_invoices_status_not_null NOT NULL status
);


-- public.subscription_items definition

-- Drop table

-- DROP TABLE public.subscription_items;

CREATE TABLE public.subscription_items (
	id text NOT NULL,
	merchant_id text NOT NULL,
	code text NOT NULL,
	kind text NOT NULL,
	quantity int4 DEFAULT 1 NOT NULL,
	unit_price_cents int4 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	removed_at timestamptz NULL,
	CONSTRAINT subscription_items_code_not_null NOT NULL code,
	CONSTRAINT subscription_items_created_at_not_null NOT NULL created_at,
	CONSTRAINT subscription_items_id_not_null NOT NULL id,
	CONSTRAINT subscription_items_kind_not_null NOT NULL kind,
	CONSTRAINT subscription_items_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT subscription_items_pkey PRIMARY KEY (id),
	CONSTRAINT subscription_items_quantity_not_null NOT NULL quantity,
	CONSTRAINT subscription_items_unit_price_cents_not_null NOT NULL unit_price_cents,
	CONSTRAINT subscription_items_updated_at_not_null NOT NULL updated_at
);
CREATE UNIQUE INDEX idx_subscription_items_merchant_code_active ON public.subscription_items USING btree (merchant_id, code) WHERE (removed_at IS NULL);
CREATE INDEX idx_subscription_items_merchant_id ON public.subscription_items USING btree (merchant_id);


-- public.subscription_overrides definition

-- Drop table

-- DROP TABLE public.subscription_overrides;

CREATE TABLE public.subscription_overrides (
	id text NOT NULL,
	merchant_id text NOT NULL,
	kind text NOT NULL,
	"target" text NOT NULL,
	reason text NOT NULL,
	note text NULL,
	created_by text NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	expires_at timestamptz NULL,
	revoked_at timestamptz NULL,
	trial_ends_at timestamptz NULL,
	trial_reminder_7d_sent_at timestamptz NULL,
	trial_reminder_1d_sent_at timestamptz NULL,
	CONSTRAINT subscription_overrides_created_at_not_null NOT NULL created_at,
	CONSTRAINT subscription_overrides_created_by_not_null NOT NULL created_by,
	CONSTRAINT subscription_overrides_id_not_null NOT NULL id,
	CONSTRAINT subscription_overrides_kind_not_null NOT NULL kind,
	CONSTRAINT subscription_overrides_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT subscription_overrides_pkey PRIMARY KEY (id),
	CONSTRAINT subscription_overrides_reason_not_null NOT NULL reason,
	CONSTRAINT subscription_overrides_target_not_null NOT NULL target
);
CREATE INDEX idx_subscription_overrides_active_created_at ON public.subscription_overrides USING btree (created_at) WHERE (revoked_at IS NULL);
CREATE INDEX idx_subscription_overrides_merchant_id ON public.subscription_overrides USING btree (merchant_id);


-- public.subscriptions definition

-- Drop table

-- DROP TABLE public.subscriptions;

CREATE TABLE public.subscriptions (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	stripe_subscription_id varchar(150) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	package_id int4 NOT NULL,
	planning_enabled bool DEFAULT false NOT NULL,
	haccp_enabled bool DEFAULT false NOT NULL,
	stock_enabled bool DEFAULT false NOT NULL,
	scannorder_enabled bool DEFAULT true NOT NULL,
	bookings_enabled bool DEFAULT false NOT NULL,
	kiosks_enabled bool DEFAULT false NOT NULL,
	max_kiosks int4 DEFAULT 0 NOT NULL,
	delivery_enabled bool DEFAULT false NOT NULL,
	override_price_cents int4 NULL,
	billing_cycle text DEFAULT 'monthly'::text NOT NULL,
	current_period_end timestamptz NULL,
	status text DEFAULT 'setup'::text NOT NULL,
	CONSTRAINT subscriptions_billing_cycle_not_null NOT NULL billing_cycle,
	CONSTRAINT subscriptions_bookings_enabled_not_null NOT NULL bookings_enabled,
	CONSTRAINT subscriptions_delivery_enabled_not_null NOT NULL delivery_enabled,
	CONSTRAINT subscriptions_haccp_enabled_not_null NOT NULL haccp_enabled,
	CONSTRAINT subscriptions_id_not_null NOT NULL id,
	CONSTRAINT subscriptions_kiosks_enabled_not_null NOT NULL kiosks_enabled,
	CONSTRAINT subscriptions_max_kiosks_not_null NOT NULL max_kiosks,
	CONSTRAINT subscriptions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT subscriptions_package_id_not_null NOT NULL package_id,
	CONSTRAINT subscriptions_pkey PRIMARY KEY (id, merchant_id, package_id),
	CONSTRAINT subscriptions_planning_enabled_not_null NOT NULL planning_enabled,
	CONSTRAINT subscriptions_scannorder_enabled_not_null NOT NULL scannorder_enabled,
	CONSTRAINT subscriptions_status_not_null NOT NULL status,
	CONSTRAINT subscriptions_stock_enabled_not_null NOT NULL stock_enabled,
	CONSTRAINT subscriptions_stripe_subscription_id_not_null NOT NULL stripe_subscription_id
);


-- public.sys_attendance_sources definition

-- Drop table

-- DROP TABLE public.sys_attendance_sources;

CREATE TABLE public.sys_attendance_sources (
	code varchar(32) NOT NULL,
	"label" varchar(80) NOT NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	active bool DEFAULT true NOT NULL,
	CONSTRAINT sys_attendance_sources_active_not_null NOT NULL active,
	CONSTRAINT sys_attendance_sources_code_not_null NOT NULL code,
	CONSTRAINT sys_attendance_sources_label_not_null NOT NULL label,
	CONSTRAINT sys_attendance_sources_pkey PRIMARY KEY (code),
	CONSTRAINT sys_attendance_sources_sort_order_not_null NOT NULL sort_order
);


-- public.sys_contract_types definition

-- Drop table

-- DROP TABLE public.sys_contract_types;

CREATE TABLE public.sys_contract_types (
	code varchar(32) NOT NULL,
	"label" varchar(80) NOT NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	active bool DEFAULT true NOT NULL,
	CONSTRAINT sys_contract_types_active_not_null NOT NULL active,
	CONSTRAINT sys_contract_types_code_not_null NOT NULL code,
	CONSTRAINT sys_contract_types_label_not_null NOT NULL label,
	CONSTRAINT sys_contract_types_pkey PRIMARY KEY (code),
	CONSTRAINT sys_contract_types_sort_order_not_null NOT NULL sort_order
);


-- public.sys_planning_event_types definition

-- Drop table

-- DROP TABLE public.sys_planning_event_types;

CREATE TABLE public.sys_planning_event_types (
	code varchar(32) NOT NULL,
	"label" varchar(80) NOT NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	active bool DEFAULT true NOT NULL,
	CONSTRAINT sys_planning_event_types_active_not_null NOT NULL active,
	CONSTRAINT sys_planning_event_types_code_not_null NOT NULL code,
	CONSTRAINT sys_planning_event_types_label_not_null NOT NULL label,
	CONSTRAINT sys_planning_event_types_pkey PRIMARY KEY (code),
	CONSTRAINT sys_planning_event_types_sort_order_not_null NOT NULL sort_order
);


-- public.tags definition

-- Drop table

-- DROP TABLE public.tags;

CREATE TABLE public.tags (
	tag_id varchar(42) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(50) NOT NULL,
	color varchar(9) DEFAULT '#ffffff'::character varying NOT NULL,
	display_order int4 DEFAULT 0 NOT NULL,
	CONSTRAINT tags_color_not_null NOT NULL color,
	CONSTRAINT tags_display_order_not_null NOT NULL display_order,
	CONSTRAINT tags_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT tags_name_not_null NOT NULL name,
	CONSTRAINT tags_pkey PRIMARY KEY (tag_id),
	CONSTRAINT tags_tag_id_not_null NOT NULL tag_id
);


-- public.temperature_reading_corrective_actions definition

-- Drop table

-- DROP TABLE public.temperature_reading_corrective_actions;

CREATE TABLE public.temperature_reading_corrective_actions (
	id varchar(64) NOT NULL,
	reading_id varchar(64) NOT NULL,
	action_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	note text NULL,
	photo_url varchar(512) NULL,
	follow_up_value numeric(5, 2) NULL,
	created_by varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT temperature_reading_corrective_actions_action_id_not_null NOT NULL action_id,
	CONSTRAINT temperature_reading_corrective_actions_created_at_not_null NOT NULL created_at,
	CONSTRAINT temperature_reading_corrective_actions_created_by_not_null NOT NULL created_by,
	CONSTRAINT temperature_reading_corrective_actions_enabled_not_null NOT NULL enabled,
	CONSTRAINT temperature_reading_corrective_actions_id_not_null NOT NULL id,
	CONSTRAINT temperature_reading_corrective_actions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT temperature_reading_corrective_actions_pkey PRIMARY KEY (id),
	CONSTRAINT temperature_reading_corrective_actions_reading_id_not_null NOT NULL reading_id,
	CONSTRAINT temperature_reading_corrective_actions_updated_at_not_null NOT NULL updated_at
);
CREATE INDEX idx_temperature_reading_corrective_actions_idx_trca_action ON public.temperature_reading_corrective_actions USING btree (action_id);
CREATE INDEX idx_temperature_reading_corrective_actions_idx_trca_merchant ON public.temperature_reading_corrective_actions USING btree (merchant_id);
CREATE INDEX idx_temperature_reading_corrective_actions_idx_trca_reading ON public.temperature_reading_corrective_actions USING btree (reading_id);


-- public.temperature_readings definition

-- Drop table

-- DROP TABLE public.temperature_readings;

CREATE TABLE public.temperature_readings (
	id varchar(64) NOT NULL,
	session_id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	zone_id varchar(64) NOT NULL,
	value numeric(5, 2) NOT NULL,
	status public."temperature_readings_status_enum" DEFAULT 'ok'::temperature_readings_status_enum NOT NULL,
	photo_url varchar(512) NULL,
	signature text NULL,
	"comment" text NULL,
	created_by varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT temperature_readings_created_at_not_null NOT NULL created_at,
	CONSTRAINT temperature_readings_created_by_not_null NOT NULL created_by,
	CONSTRAINT temperature_readings_enabled_not_null NOT NULL enabled,
	CONSTRAINT temperature_readings_id_not_null NOT NULL id,
	CONSTRAINT temperature_readings_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT temperature_readings_pkey PRIMARY KEY (id),
	CONSTRAINT temperature_readings_session_id_not_null NOT NULL session_id,
	CONSTRAINT temperature_readings_status_not_null NOT NULL status,
	CONSTRAINT temperature_readings_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT temperature_readings_value_not_null NOT NULL value,
	CONSTRAINT temperature_readings_zone_id_not_null NOT NULL zone_id
);


-- public.temperature_sessions definition

-- Drop table

-- DROP TABLE public.temperature_sessions;

CREATE TABLE public.temperature_sessions (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	created_by varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT temperature_sessions_created_at_not_null NOT NULL created_at,
	CONSTRAINT temperature_sessions_created_by_not_null NOT NULL created_by,
	CONSTRAINT temperature_sessions_enabled_not_null NOT NULL enabled,
	CONSTRAINT temperature_sessions_id_not_null NOT NULL id,
	CONSTRAINT temperature_sessions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT temperature_sessions_pkey PRIMARY KEY (id),
	CONSTRAINT temperature_sessions_updated_at_not_null NOT NULL updated_at
);


-- public.temperature_zones definition

-- Drop table

-- DROP TABLE public.temperature_zones;

CREATE TABLE public.temperature_zones (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	"name" varchar(150) NOT NULL,
	target_temp_min numeric(5, 2) NOT NULL,
	target_temp_max numeric(5, 2) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	deleted_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT temperature_zones_created_at_not_null NOT NULL created_at,
	CONSTRAINT temperature_zones_enabled_not_null NOT NULL enabled,
	CONSTRAINT temperature_zones_id_not_null NOT NULL id,
	CONSTRAINT temperature_zones_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT temperature_zones_name_not_null NOT NULL name,
	CONSTRAINT temperature_zones_pkey PRIMARY KEY (id),
	CONSTRAINT temperature_zones_target_temp_max_not_null NOT NULL target_temp_max,
	CONSTRAINT temperature_zones_target_temp_min_not_null NOT NULL target_temp_min,
	CONSTRAINT temperature_zones_updated_at_not_null NOT NULL updated_at
);


-- public.timezone_info definition

-- Drop table

-- DROP TABLE public.timezone_info;

CREATE TABLE public.timezone_info (
	timezone varchar(30) NOT NULL,
	"offset" varchar(6) NOT NULL,
	CONSTRAINT timezone_info_offset_not_null NOT NULL "offset",
	CONSTRAINT timezone_info_timezone_not_null NOT NULL timezone
);


-- public.tva_categories definition

-- Drop table

-- DROP TABLE public.tva_categories;

CREATE TABLE public.tva_categories (
	tva_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	delivery_type varchar(20) NOT NULL,
	tva_title varchar(30) NOT NULL,
	tva_desc varchar(150) NOT NULL,
	tva_rate float4 NOT NULL,
	show_in_report bool DEFAULT true NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT tva_categories_delivery_type_not_null NOT NULL delivery_type,
	CONSTRAINT tva_categories_enabled_not_null NOT NULL enabled,
	CONSTRAINT tva_categories_pkey PRIMARY KEY (tva_id),
	CONSTRAINT tva_categories_show_in_report_not_null NOT NULL show_in_report,
	CONSTRAINT tva_categories_tva_desc_not_null NOT NULL tva_desc,
	CONSTRAINT tva_categories_tva_id_not_null NOT NULL tva_id,
	CONSTRAINT tva_categories_tva_rate_not_null NOT NULL tva_rate,
	CONSTRAINT tva_categories_tva_title_not_null NOT NULL tva_title
);


-- public.unit_of_measure definition

-- Drop table

-- DROP TABLE public.unit_of_measure;

CREATE TABLE public.unit_of_measure (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	uom varchar(5) NOT NULL,
	CONSTRAINT unit_of_measure_id_not_null NOT NULL id,
	CONSTRAINT unit_of_measure_pkey PRIMARY KEY (id),
	CONSTRAINT unit_of_measure_uom_not_null NOT NULL uom
);


-- public.unit_of_measure_convert definition

-- Drop table

-- DROP TABLE public.unit_of_measure_convert;

CREATE TABLE public.unit_of_measure_convert (
	id_from int4 NOT NULL,
	id_to int4 NOT NULL,
	ratio float4 NOT NULL,
	CONSTRAINT unit_of_measure_convert_id_from_not_null NOT NULL id_from,
	CONSTRAINT unit_of_measure_convert_id_to_not_null NOT NULL id_to,
	CONSTRAINT unit_of_measure_convert_pkey PRIMARY KEY (id_from, id_to),
	CONSTRAINT unit_of_measure_convert_ratio_not_null NOT NULL ratio
);


-- public.unit_of_measure_desc definition

-- Drop table

-- DROP TABLE public.unit_of_measure_desc;

CREATE TABLE public.unit_of_measure_desc (
	id int4 NOT NULL,
	lang varchar(3) NOT NULL,
	uom_desc text NOT NULL,
	uom_short_desc varchar(20) NULL,
	CONSTRAINT unit_of_measure_desc_id_not_null NOT NULL id,
	CONSTRAINT unit_of_measure_desc_lang_not_null NOT NULL lang,
	CONSTRAINT unit_of_measure_desc_pkey PRIMARY KEY (id, lang),
	CONSTRAINT unit_of_measure_desc_uom_desc_not_null NOT NULL uom_desc
);


-- public.upsell_suggestions definition

-- Drop table

-- DROP TABLE public.upsell_suggestions;

CREATE TABLE public.upsell_suggestions (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	order_id int4 NULL,
	cart_signature varchar(64) NOT NULL,
	suggested_items jsonb NOT NULL,
	"source" varchar(32) NOT NULL,
	accepted_items jsonb NULL,
	revenue_impact numeric(10, 2) NULL,
	llm_provider varchar(32) NULL,
	llm_model varchar(64) NULL,
	tokens_in int4 NULL,
	tokens_out int4 NULL,
	latency_ms int4 NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	staff_member_id varchar(64) NULL,
	channel public."upsell_suggestions_channel_enum" DEFAULT 'POS'::upsell_suggestions_channel_enum NOT NULL,
	CONSTRAINT upsell_suggestions_cart_signature_not_null NOT NULL cart_signature,
	CONSTRAINT upsell_suggestions_channel_not_null NOT NULL channel,
	CONSTRAINT upsell_suggestions_created_at_not_null NOT NULL created_at,
	CONSTRAINT upsell_suggestions_id_not_null NOT NULL id,
	CONSTRAINT upsell_suggestions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT upsell_suggestions_pkey PRIMARY KEY (id),
	CONSTRAINT upsell_suggestions_source_not_null NOT NULL source,
	CONSTRAINT upsell_suggestions_suggested_items_not_null NOT NULL suggested_items
);
CREATE INDEX idx_upsell_suggestions_idx_upsell_acceptance ON public.upsell_suggestions USING btree (merchant_id);
CREATE INDEX idx_upsell_suggestions_idx_upsell_cart_merchant ON public.upsell_suggestions USING btree (cart_signature, merchant_id);
CREATE INDEX idx_upsell_suggestions_idx_upsell_merchant_created ON public.upsell_suggestions USING btree (merchant_id, created_at);


-- public.user_id_remap definition

-- Drop table

-- DROP TABLE public.user_id_remap;

CREATE TABLE public.user_id_remap (
	legacy_user_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	remapped_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT user_id_remap_legacy_user_id_not_null NOT NULL legacy_user_id,
	CONSTRAINT user_id_remap_pkey PRIMARY KEY (legacy_user_id),
	CONSTRAINT user_id_remap_remapped_at_not_null NOT NULL remapped_at,
	CONSTRAINT user_id_remap_user_id_key UNIQUE (user_id),
	CONSTRAINT user_id_remap_user_id_not_null NOT NULL user_id
);


-- public.user_vacations definition

-- Drop table

-- DROP TABLE public.user_vacations;

CREATE TABLE public.user_vacations (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id varchar(64) NOT NULL,
	start_date timestamptz NOT NULL,
	end_date timestamptz NOT NULL,
	reason varchar(255) NULL,
	created_at timestamptz DEFAULT now() NULL,
	CONSTRAINT user_vacations_end_date_not_null NOT NULL end_date,
	CONSTRAINT user_vacations_id_not_null NOT NULL id,
	CONSTRAINT user_vacations_pkey PRIMARY KEY (id),
	CONSTRAINT user_vacations_start_date_not_null NOT NULL start_date,
	CONSTRAINT user_vacations_user_id_not_null NOT NULL user_id
);


-- public.users definition

-- Drop table

-- DROP TABLE public.users;

CREATE TABLE public.users (
	user_id varchar(64) NOT NULL,
	merchant_id varchar(64) NULL,
	"name" varchar(255) NOT NULL,
	first_name varchar(40) NOT NULL,
	last_name varchar(40) NOT NULL,
	"password" varchar(255) NOT NULL,
	pin_code varchar(6) NULL,
	mfa_type varchar(25) NULL,
	mfa_status varchar(25) NULL,
	mfa_verified_at timestamptz NULL,
	mfa_otp_sent_at timestamptz NULL,
	mfa_secret varchar(50) NULL,
	username varchar(20) NULL,
	email varchar(255) NOT NULL,
	email_verified_at timestamptz NULL,
	dob date NULL,
	tel varchar(20) NULL,
	tel_verified_at timestamptz NULL,
	address varchar(255) NULL,
	street_number varchar(20) NULL,
	street varchar(255) NULL,
	city varchar(255) NULL,
	country varchar(255) NULL,
	zip_code varchar(9) NULL,
	lat text NULL,
	lng text NULL,
	heading int4 DEFAULT 0 NOT NULL,
	profile_picture text NULL,
	planning_color varchar(11) DEFAULT '#28B2FC'::character varying NOT NULL,
	isreception bool DEFAULT false NOT NULL,
	iswaiter bool DEFAULT false NOT NULL,
	isdelivery int4 DEFAULT 0 NOT NULL,
	"admin" bool DEFAULT false NOT NULL,
	access_id int4 NULL,
	waiter_device_token varchar(255) NULL,
	reception_device_token varchar(255) NULL,
	delivery_device_token varchar(255) NULL,
	"token" varchar(64) NOT NULL,
	terms_of_use_accepted bool DEFAULT false NOT NULL,
	creationdate timestamptz DEFAULT now() NOT NULL,
	created_at timestamptz DEFAULT now() NULL,
	lastaccess timestamptz NULL,
	last_activity timestamptz DEFAULT now() NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	last_login_at timestamptz NULL,
	last_position_at timestamptz NULL,
	auth_provider text DEFAULT 'password'::text NOT NULL,
	google_sub text NULL,
	accepts_marketing bool DEFAULT false NOT NULL,
	is_platform_staff bool DEFAULT false NOT NULL,
	haccp_temp_reminders bool DEFAULT true NOT NULL,
	CONSTRAINT uq_users_google_sub UNIQUE (google_sub),
	CONSTRAINT users_accepts_marketing_not_null NOT NULL accepts_marketing,
	CONSTRAINT users_admin_not_null NOT NULL admin,
	CONSTRAINT users_auth_provider_not_null NOT NULL auth_provider,
	CONSTRAINT users_creationdate_not_null NOT NULL creationdate,
	CONSTRAINT users_email_not_null NOT NULL email,
	CONSTRAINT users_enabled_not_null NOT NULL enabled,
	CONSTRAINT users_first_name_not_null NOT NULL first_name,
	CONSTRAINT users_haccp_temp_reminders_not_null NOT NULL haccp_temp_reminders,
	CONSTRAINT users_heading_not_null NOT NULL heading,
	CONSTRAINT users_is_platform_staff_not_null NOT NULL is_platform_staff,
	CONSTRAINT users_isdelivery_not_null NOT NULL isdelivery,
	CONSTRAINT users_isreception_not_null NOT NULL isreception,
	CONSTRAINT users_iswaiter_not_null NOT NULL iswaiter,
	CONSTRAINT users_last_activity_not_null NOT NULL last_activity,
	CONSTRAINT users_last_name_not_null NOT NULL last_name,
	CONSTRAINT users_name_not_null NOT NULL name,
	CONSTRAINT users_password_not_null NOT NULL password,
	CONSTRAINT users_pkey PRIMARY KEY (user_id),
	CONSTRAINT users_planning_color_not_null NOT NULL planning_color,
	CONSTRAINT users_terms_of_use_accepted_not_null NOT NULL terms_of_use_accepted,
	CONSTRAINT users_token_not_null NOT NULL token,
	CONSTRAINT users_user_id_not_null NOT NULL user_id
);
CREATE UNIQUE INDEX uq_users_name ON public.users USING btree (name);


-- public.users_devices definition

-- Drop table

-- DROP TABLE public.users_devices;

CREATE TABLE public.users_devices (
	user_id varchar(64) NOT NULL,
	merchant_id varchar(64) NULL,
	app varchar(20) NOT NULL,
	device_id varchar(255) NOT NULL,
	fcm_token text NOT NULL,
	last_used timestamptz NOT NULL,
	app_version varchar(20) NULL,
	version_code int4 NULL,
	app_version_at timestamptz NULL,
	CONSTRAINT users_devices_app_not_null NOT NULL app,
	CONSTRAINT users_devices_device_id_not_null NOT NULL device_id,
	CONSTRAINT users_devices_fcm_token_not_null NOT NULL fcm_token,
	CONSTRAINT users_devices_last_used_not_null NOT NULL last_used,
	CONSTRAINT users_devices_pkey PRIMARY KEY (device_id),
	CONSTRAINT users_devices_user_id_not_null NOT NULL user_id
);


-- public.users_nfc_tags definition

-- Drop table

-- DROP TABLE public.users_nfc_tags;

CREATE TABLE public.users_nfc_tags (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NULL,
	tag_id int4 NOT NULL,
	tag_token varchar(50) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	CONSTRAINT users_nfc_tags_enabled_not_null NOT NULL enabled,
	CONSTRAINT users_nfc_tags_id_not_null NOT NULL id,
	CONSTRAINT users_nfc_tags_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT users_nfc_tags_pkey PRIMARY KEY (id),
	CONSTRAINT users_nfc_tags_tag_id_not_null NOT NULL tag_id,
	CONSTRAINT users_nfc_tags_tag_token_not_null NOT NULL tag_token
);
CREATE UNIQUE INDEX uq_users_nfc_tags_tag_token ON public.users_nfc_tags USING btree (tag_token);


-- public.welloresto_stripe_customers definition

-- Drop table

-- DROP TABLE public.welloresto_stripe_customers;

CREATE TABLE public.welloresto_stripe_customers (
	merchant_id varchar(64) NOT NULL,
	creator_user_id varchar(64) NULL,
	stripe_customer_id varchar(255) NOT NULL,
	CONSTRAINT welloresto_stripe_customers_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT welloresto_stripe_customers_pkey PRIMARY KEY (merchant_id),
	CONSTRAINT welloresto_stripe_customers_stripe_customer_id_not_null NOT NULL stripe_customer_id
);


-- public."without" definition

-- Drop table

-- DROP TABLE public."without";

CREATE TABLE public."without" (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	order_id int4 NOT NULL,
	order_item_id int4 DEFAULT 0 NOT NULL,
	component_id int4 NOT NULL,
	product_id int4 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	CONSTRAINT without_component_id_not_null NOT NULL component_id,
	CONSTRAINT without_id_not_null NOT NULL id,
	CONSTRAINT without_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT without_order_id_not_null NOT NULL order_id,
	CONSTRAINT without_order_item_id_not_null NOT NULL order_item_id,
	CONSTRAINT without_pkey PRIMARY KEY (id),
	CONSTRAINT without_product_id_not_null NOT NULL product_id
);


-- public.z_platform_daily_activity_recording definition

-- Drop table

-- DROP TABLE public.z_platform_daily_activity_recording;

CREATE TABLE public.z_platform_daily_activity_recording (
	"date" date NOT NULL,
	email_sent int4 DEFAULT 0 NOT NULL,
	direction_api_calls int4 DEFAULT 0 NOT NULL,
	matrix_api_calls int4 DEFAULT 0 NOT NULL,
	CONSTRAINT z_platform_daily_activity_recordin_direction_api_calls_not_null NOT NULL direction_api_calls,
	CONSTRAINT z_platform_daily_activity_recording_date_not_null NOT NULL date,
	CONSTRAINT z_platform_daily_activity_recording_email_sent_not_null NOT NULL email_sent,
	CONSTRAINT z_platform_daily_activity_recording_matrix_api_calls_not_null NOT NULL matrix_api_calls
);


-- public.assistant_events definition

-- Drop table

-- DROP TABLE public.assistant_events;

CREATE TABLE public.assistant_events (
	id bigserial NOT NULL,
	event_id uuid NOT NULL,
	session_id uuid NOT NULL,
	merchant_id varchar(64) NOT NULL,
	user_id varchar(64) NOT NULL,
	"type" varchar(32) NOT NULL,
	seq int4 NULL,
	turn_id uuid NULL,
	client_ts timestamptz NOT NULL,
	elapsed_ms int4 NULL,
	intent_key varchar(96) NULL,
	score float4 NULL,
	query_norm varchar(255) NULL,
	"data" jsonb DEFAULT '{}'::jsonb NOT NULL,
	anonymized_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT assistant_events_client_ts_not_null NOT NULL client_ts,
	CONSTRAINT assistant_events_created_at_not_null NOT NULL created_at,
	CONSTRAINT assistant_events_data_not_null NOT NULL data,
	CONSTRAINT assistant_events_event_id_not_null NOT NULL event_id,
	CONSTRAINT assistant_events_id_not_null NOT NULL id,
	CONSTRAINT assistant_events_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT assistant_events_pkey PRIMARY KEY (id),
	CONSTRAINT assistant_events_session_id_not_null NOT NULL session_id,
	CONSTRAINT assistant_events_type_not_null NOT NULL type,
	CONSTRAINT assistant_events_user_id_not_null NOT NULL user_id,
	CONSTRAINT assistant_events_session_id_fkey FOREIGN KEY (session_id) REFERENCES public.assistant_sessions(id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX assistant_events_event_id ON public.assistant_events USING btree (event_id);
CREATE INDEX assistant_events_fallback_query ON public.assistant_events USING btree (query_norm, created_at) WHERE ((type)::text = 'fallback'::text);
CREATE INDEX assistant_events_intent_created ON public.assistant_events USING btree (intent_key, created_at) WHERE (intent_key IS NOT NULL);
CREATE INDEX assistant_events_merchant_created ON public.assistant_events USING btree (merchant_id, created_at);
CREATE INDEX assistant_events_session ON public.assistant_events USING btree (session_id, seq);
CREATE INDEX assistant_events_to_anonymize ON public.assistant_events USING btree (created_at) WHERE (anonymized_at IS NULL);
CREATE INDEX assistant_events_type_created ON public.assistant_events USING btree (type, created_at);


-- public.assistant_terms definition

-- Drop table

-- DROP TABLE public.assistant_terms;

CREATE TABLE public.assistant_terms (
	id bigserial NOT NULL,
	intent_key varchar(96) NOT NULL,
	"text" varchar(120) NOT NULL,
	kind varchar(16) DEFAULT 'keyword'::character varying NOT NULL,
	weight float4 DEFAULT 1 NOT NULL,
	"source" varchar(16) NOT NULL,
	status varchar(16) NOT NULL,
	merchant_id varchar(64) DEFAULT ''::character varying NOT NULL,
	occurrences int4 DEFAULT 0 NOT NULL,
	distinct_users int4 DEFAULT 0 NOT NULL,
	distinct_days int4 DEFAULT 0 NOT NULL,
	distinct_merchants int4 DEFAULT 0 NOT NULL,
	matches int4 DEFAULT 0 NOT NULL,
	negatives int4 DEFAULT 0 NOT NULL,
	requires_review bool DEFAULT false NOT NULL,
	review_reason varchar(32) NULL,
	first_seen_at timestamptz NULL,
	last_seen_at timestamptz NULL,
	promoted_at timestamptz NULL,
	reviewed_at timestamptz NULL,
	reviewed_by varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT assistant_terms_created_at_not_null NOT NULL created_at,
	CONSTRAINT assistant_terms_distinct_days_not_null NOT NULL distinct_days,
	CONSTRAINT assistant_terms_distinct_merchants_not_null NOT NULL distinct_merchants,
	CONSTRAINT assistant_terms_distinct_users_not_null NOT NULL distinct_users,
	CONSTRAINT assistant_terms_id_not_null NOT NULL id,
	CONSTRAINT assistant_terms_intent_key_not_null NOT NULL intent_key,
	CONSTRAINT assistant_terms_kind_check CHECK (((kind)::text = ANY ((ARRAY['keyword'::character varying, 'phrase'::character varying])::text[]))),
	CONSTRAINT assistant_terms_kind_not_null NOT NULL kind,
	CONSTRAINT assistant_terms_matches_not_null NOT NULL matches,
	CONSTRAINT assistant_terms_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT assistant_terms_negatives_not_null NOT NULL negatives,
	CONSTRAINT assistant_terms_occurrences_not_null NOT NULL occurrences,
	CONSTRAINT assistant_terms_pkey PRIMARY KEY (id),
	CONSTRAINT assistant_terms_requires_review_not_null NOT NULL requires_review,
	CONSTRAINT assistant_terms_source_check CHECK (((source)::text = ANY ((ARRAY['seed'::character varying, 'manual'::character varying, 'learned'::character varying])::text[]))),
	CONSTRAINT assistant_terms_source_not_null NOT NULL source,
	CONSTRAINT assistant_terms_status_check CHECK (((status)::text = ANY ((ARRAY['candidate'::character varying, 'active'::character varying, 'validated'::character varying, 'rejected'::character varying])::text[]))),
	CONSTRAINT assistant_terms_status_not_null NOT NULL status,
	CONSTRAINT assistant_terms_text_not_null NOT NULL text,
	CONSTRAINT assistant_terms_updated_at_not_null NOT NULL updated_at,
	CONSTRAINT assistant_terms_weight_check CHECK (((weight > (0)::double precision) AND (weight <= (5)::double precision))),
	CONSTRAINT assistant_terms_weight_not_null NOT NULL weight,
	CONSTRAINT assistant_terms_intent_key_fkey FOREIGN KEY (intent_key) REFERENCES public.assistant_intents(intent_key) ON DELETE CASCADE ON UPDATE CASCADE
);
CREATE INDEX assistant_terms_merchant ON public.assistant_terms USING btree (merchant_id) WHERE ((merchant_id)::text <> ''::text);
CREATE INDEX assistant_terms_status ON public.assistant_terms USING btree (status, source);
CREATE UNIQUE INDEX assistant_terms_unique ON public.assistant_terms USING btree (intent_key, text, merchant_id);


-- public.cds_device_tokens definition

-- Drop table

-- DROP TABLE public.cds_device_tokens;

CREATE TABLE public.cds_device_tokens (
	id varchar(64) NOT NULL,
	display_id varchar(64) NOT NULL,
	token_hash varchar(64) NOT NULL,
	expires_at timestamptz NOT NULL,
	revoked_at timestamptz NULL,
	last_used_at timestamptz NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT cds_device_tokens_created_at_not_null NOT NULL created_at,
	CONSTRAINT cds_device_tokens_display_id_not_null NOT NULL display_id,
	CONSTRAINT cds_device_tokens_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT cds_device_tokens_id_not_null NOT NULL id,
	CONSTRAINT cds_device_tokens_pkey PRIMARY KEY (id),
	CONSTRAINT cds_device_tokens_token_hash_not_null NOT NULL token_hash,
	CONSTRAINT cds_device_tokens_display_id_fkey FOREIGN KEY (display_id) REFERENCES public.cds_displays(id)
);
CREATE INDEX idx_cds_device_token_display ON public.cds_device_tokens USING btree (display_id);
CREATE UNIQUE INDEX uq_cds_device_token_hash ON public.cds_device_tokens USING btree (token_hash);


-- public.cds_enrollment_codes definition

-- Drop table

-- DROP TABLE public.cds_enrollment_codes;

CREATE TABLE public.cds_enrollment_codes (
	id varchar(64) NOT NULL,
	merchant_id varchar(64) NOT NULL,
	code_hash varchar(64) NOT NULL,
	display_id varchar(64) NULL,
	expires_at timestamptz NOT NULL,
	used_at timestamptz NULL,
	created_by_user_id varchar(64) NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	display_name varchar(100) NULL,
	CONSTRAINT cds_enrollment_codes_code_hash_not_null NOT NULL code_hash,
	CONSTRAINT cds_enrollment_codes_created_at_not_null NOT NULL created_at,
	CONSTRAINT cds_enrollment_codes_expires_at_not_null NOT NULL expires_at,
	CONSTRAINT cds_enrollment_codes_id_not_null NOT NULL id,
	CONSTRAINT cds_enrollment_codes_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT cds_enrollment_codes_pkey PRIMARY KEY (id),
	CONSTRAINT cds_enrollment_codes_display_id_fkey FOREIGN KEY (display_id) REFERENCES public.cds_displays(id)
);
CREATE INDEX idx_cds_enrollment_merchant ON public.cds_enrollment_codes USING btree (merchant_id);
CREATE UNIQUE INDEX uq_cds_enrollment_code_hash ON public.cds_enrollment_codes USING btree (code_hash);


-- public.cds_media_items definition

-- Drop table

-- DROP TABLE public.cds_media_items;

CREATE TABLE public.cds_media_items (
	id varchar(64) NOT NULL,
	display_id varchar(64) NOT NULL,
	kind varchar(10) NOT NULL,
	url text NULL,
	qr_payload text NULL,
	duration_seconds int4 NULL,
	sort_order int4 DEFAULT 0 NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz NULL,
	CONSTRAINT cds_media_items_created_at_not_null NOT NULL created_at,
	CONSTRAINT cds_media_items_display_id_not_null NOT NULL display_id,
	CONSTRAINT cds_media_items_duration_check CHECK (((duration_seconds >= 3) AND (duration_seconds <= 120))),
	CONSTRAINT cds_media_items_enabled_not_null NOT NULL enabled,
	CONSTRAINT cds_media_items_id_not_null NOT NULL id,
	CONSTRAINT cds_media_items_kind_check CHECK (((kind)::text = ANY ((ARRAY['image'::character varying, 'video'::character varying, 'qr'::character varying])::text[]))),
	CONSTRAINT cds_media_items_kind_not_null NOT NULL kind,
	CONSTRAINT cds_media_items_payload_check CHECK (((((kind)::text = 'qr'::text) AND (qr_payload IS NOT NULL)) OR (((kind)::text = ANY ((ARRAY['image'::character varying, 'video'::character varying])::text[])) AND (url IS NOT NULL)))),
	CONSTRAINT cds_media_items_pkey PRIMARY KEY (id),
	CONSTRAINT cds_media_items_sort_order_not_null NOT NULL sort_order,
	CONSTRAINT cds_media_items_display_id_fkey FOREIGN KEY (display_id) REFERENCES public.cds_displays(id)
);
CREATE INDEX idx_cds_media_items_display ON public.cds_media_items USING btree (display_id, sort_order);


-- public.cds_settings definition

-- Drop table

-- DROP TABLE public.cds_settings;

CREATE TABLE public.cds_settings (
	display_id varchar(64) NOT NULL,
	layout_mode varchar(20) DEFAULT 'no_marketing'::character varying NOT NULL,
	preparing_zone_ratio int4 DEFAULT 35 NOT NULL,
	order_types jsonb DEFAULT '["IN", "TAKE_AWAY", "DELIVERY"]'::jsonb NOT NULL,
	channels jsonb DEFAULT '["WELLO_RESTO", "UBER_EATS", "DELIVEROO"]'::jsonb NOT NULL,
	show_wait_time bool DEFAULT false NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	updated_at timestamptz NULL,
	default_media_duration_seconds int4 DEFAULT 10 NOT NULL,
	CONSTRAINT cds_settings_channels_not_null NOT NULL channels,
	CONSTRAINT cds_settings_created_at_not_null NOT NULL created_at,
	CONSTRAINT cds_settings_default_media_duration_check CHECK (((default_media_duration_seconds >= 3) AND (default_media_duration_seconds <= 120))),
	CONSTRAINT cds_settings_default_media_duration_seconds_not_null NOT NULL default_media_duration_seconds,
	CONSTRAINT cds_settings_display_id_not_null NOT NULL display_id,
	CONSTRAINT cds_settings_layout_mode_check CHECK (((layout_mode)::text = ANY ((ARRAY['marketing_right'::character varying, 'marketing_bottom'::character varying, 'no_marketing'::character varying])::text[]))),
	CONSTRAINT cds_settings_layout_mode_not_null NOT NULL layout_mode,
	CONSTRAINT cds_settings_order_types_not_null NOT NULL order_types,
	CONSTRAINT cds_settings_pkey PRIMARY KEY (display_id),
	CONSTRAINT cds_settings_preparing_zone_ratio_check CHECK (((preparing_zone_ratio >= 20) AND (preparing_zone_ratio <= 60))),
	CONSTRAINT cds_settings_preparing_zone_ratio_not_null NOT NULL preparing_zone_ratio,
	CONSTRAINT cds_settings_show_wait_time_not_null NOT NULL show_wait_time,
	CONSTRAINT cds_settings_display_id_fkey FOREIGN KEY (display_id) REFERENCES public.cds_displays(id)
);


-- public.discount_redemptions definition

-- Drop table

-- DROP TABLE public.discount_redemptions;

CREATE TABLE public.discount_redemptions (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	discount_id int4 NOT NULL,
	order_id int8 NOT NULL,
	merchant_id varchar(64) NOT NULL,
	customer_id int4 NULL,
	amount_applied_cents int4 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	"scope" public."discount_redemptions_scope_enum" NOT NULL,
	order_item_id int4 NULL,
	is_reconstructed bool DEFAULT false NOT NULL,
	CONSTRAINT chk_discount_redemptions_scope_order_item CHECK ((((scope = 'PRODUCT_LINE'::discount_redemptions_scope_enum) AND (order_item_id IS NOT NULL)) OR ((scope = 'CART'::discount_redemptions_scope_enum) AND (order_item_id IS NULL)))),
	CONSTRAINT discount_redemptions_amount_applied_cents_not_null NOT NULL amount_applied_cents,
	CONSTRAINT discount_redemptions_created_at_not_null NOT NULL created_at,
	CONSTRAINT discount_redemptions_discount_id_not_null NOT NULL discount_id,
	CONSTRAINT discount_redemptions_id_check CHECK ((id >= 0)),
	CONSTRAINT discount_redemptions_id_not_null NOT NULL id,
	CONSTRAINT discount_redemptions_is_reconstructed_not_null NOT NULL is_reconstructed,
	CONSTRAINT discount_redemptions_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT discount_redemptions_order_id_check CHECK ((order_id >= 0)),
	CONSTRAINT discount_redemptions_order_id_not_null NOT NULL order_id,
	CONSTRAINT discount_redemptions_pkey PRIMARY KEY (id),
	CONSTRAINT discount_redemptions_scope_not_null NOT NULL scope,
	CONSTRAINT fk_discount_redemptions_customer_id FOREIGN KEY (customer_id) REFERENCES public.customer(customer_id),
	CONSTRAINT fk_discount_redemptions_discount_id FOREIGN KEY (discount_id) REFERENCES public.discounts(discount_id_new),
	CONSTRAINT fk_discount_redemptions_order_id FOREIGN KEY (order_id) REFERENCES public.orders(order_id),
	CONSTRAINT fk_discount_redemptions_order_item_id FOREIGN KEY (order_item_id) REFERENCES public.orderitems(order_item_id)
);
CREATE INDEX idx_discount_redemptions_idx_discount_redemptions_customer ON public.discount_redemptions USING btree (discount_id, customer_id);
CREATE INDEX idx_discount_redemptions_idx_discount_redemptions_discount ON public.discount_redemptions USING btree (discount_id);
CREATE UNIQUE INDEX uq_discount_redemptions_cart ON public.discount_redemptions USING btree (discount_id, order_id) WHERE (scope = 'CART'::discount_redemptions_scope_enum);
CREATE UNIQUE INDEX uq_discount_redemptions_product_line ON public.discount_redemptions USING btree (order_item_id) WHERE (scope = 'PRODUCT_LINE'::discount_redemptions_scope_enum);


-- public.discounts_products definition

-- Drop table

-- DROP TABLE public.discounts_products;

CREATE TABLE public.discounts_products (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	discount_id varchar(50) NOT NULL,
	product_id int4 NOT NULL,
	new_price int4 NULL,
	enabled bool DEFAULT true NOT NULL,
	discount_id_new int4 NOT NULL,
	CONSTRAINT discounts_products_discount_id_new_not_null NOT NULL discount_id_new,
	CONSTRAINT discounts_products_discount_id_not_null NOT NULL discount_id,
	CONSTRAINT discounts_products_enabled_not_null NOT NULL enabled,
	CONSTRAINT discounts_products_id_not_null NOT NULL id,
	CONSTRAINT discounts_products_pkey PRIMARY KEY (id),
	CONSTRAINT discounts_products_product_id_not_null NOT NULL product_id,
	CONSTRAINT fk_discounts_products_discount_id_new FOREIGN KEY (discount_id_new) REFERENCES public.discounts(discount_id_new)
);


-- public.discounts_products_options definition

-- Drop table

-- DROP TABLE public.discounts_products_options;

CREATE TABLE public.discounts_products_options (
	discount_id varchar(20) NOT NULL,
	product_id varchar(20) NOT NULL,
	option_id varchar(20) NOT NULL,
	new_price int4 NULL,
	is_option_mandatory bool DEFAULT true NOT NULL,
	discount_id_new int4 NOT NULL,
	CONSTRAINT discounts_products_options_discount_id_new_not_null NOT NULL discount_id_new,
	CONSTRAINT discounts_products_options_discount_id_not_null NOT NULL discount_id,
	CONSTRAINT discounts_products_options_is_option_mandatory_not_null NOT NULL is_option_mandatory,
	CONSTRAINT discounts_products_options_option_id_not_null NOT NULL option_id,
	CONSTRAINT discounts_products_options_pkey PRIMARY KEY (discount_id, product_id, option_id),
	CONSTRAINT discounts_products_options_product_id_not_null NOT NULL product_id,
	CONSTRAINT fk_discounts_products_options_discount_id_new FOREIGN KEY (discount_id_new) REFERENCES public.discounts(discount_id_new)
);


-- public.discounts_schedules definition

-- Drop table

-- DROP TABLE public.discounts_schedules;

CREATE TABLE public.discounts_schedules (
	schedule_id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	discount_id varchar(50) NOT NULL,
	day_of_week int4 NOT NULL,
	available_from time NOT NULL,
	available_to time NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	discount_id_new int4 NOT NULL,
	CONSTRAINT discounts_schedules_available_from_not_null NOT NULL available_from,
	CONSTRAINT discounts_schedules_available_to_not_null NOT NULL available_to,
	CONSTRAINT discounts_schedules_day_of_week_not_null NOT NULL day_of_week,
	CONSTRAINT discounts_schedules_discount_id_new_not_null NOT NULL discount_id_new,
	CONSTRAINT discounts_schedules_discount_id_not_null NOT NULL discount_id,
	CONSTRAINT discounts_schedules_enabled_not_null NOT NULL enabled,
	CONSTRAINT discounts_schedules_pkey PRIMARY KEY (schedule_id),
	CONSTRAINT discounts_schedules_schedule_id_not_null NOT NULL schedule_id,
	CONSTRAINT fk_discounts_schedules_discount_id_new FOREIGN KEY (discount_id_new) REFERENCES public.discounts(discount_id_new)
);


-- public.haccp_traceability_photos definition

-- Drop table

-- DROP TABLE public.haccp_traceability_photos;

CREATE TABLE public.haccp_traceability_photos (
	id varchar(64) NOT NULL,
	record_id varchar(64) NOT NULL,
	photo_key varchar(512) NOT NULL,
	"position" int2 DEFAULT 0 NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT haccp_traceability_photos_created_at_not_null NOT NULL created_at,
	CONSTRAINT haccp_traceability_photos_id_not_null NOT NULL id,
	CONSTRAINT haccp_traceability_photos_photo_key_not_null NOT NULL photo_key,
	CONSTRAINT haccp_traceability_photos_pkey PRIMARY KEY (id),
	CONSTRAINT haccp_traceability_photos_position_not_null NOT NULL "position",
	CONSTRAINT haccp_traceability_photos_record_id_not_null NOT NULL record_id,
	CONSTRAINT fk_haccp_traceability_photos_record FOREIGN KEY (record_id) REFERENCES public.haccp_traceability_records(id) ON DELETE CASCADE
);
CREATE INDEX idx_haccp_traceability_photos_record_id ON public.haccp_traceability_photos USING btree (record_id);


-- public.merchant definition

-- Drop table

-- DROP TABLE public.merchant;

CREATE TABLE public.merchant (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	franchise_id varchar(64) NULL,
	fullname varchar(50) NOT NULL,
	address text NOT NULL,
	street_number varchar(25) NOT NULL,
	street varchar(255) NOT NULL,
	zip_code varchar(6) NOT NULL,
	city varchar(255) NOT NULL,
	country varchar(255) DEFAULT 'France'::character varying NOT NULL,
	lat float8 DEFAULT 0 NULL,
	lng float8 DEFAULT 0 NULL,
	timezone varchar(50) DEFAULT 'Europe/Paris'::character varying NOT NULL,
	logo text NULL,
	logo_url text NULL,
	handicap_access bool DEFAULT false NOT NULL,
	siret varchar(50) NOT NULL,
	vat_number varchar(50) NULL,
	web_site varchar(100) NOT NULL,
	email varchar(100) NULL,
	merchanttel varchar(15) NOT NULL,
	"token" varchar(20) NOT NULL,
	creation_date timestamptz DEFAULT now() NOT NULL,
	is_active bool DEFAULT true NOT NULL,
	default_role_id varchar(64) NULL,
	preset_code text NULL,
	preset_version int4 NULL,
	place_id text NULL,
	activation_state text DEFAULT 'SETUP'::text NOT NULL,
	went_live_at timestamptz NULL,
	signup_channel text NULL,
	signup_source jsonb NULL,
	franchise_hub_visible bool DEFAULT true NOT NULL,
	CONSTRAINT merchant_activation_state_not_null NOT NULL activation_state,
	CONSTRAINT merchant_address_not_null NOT NULL address,
	CONSTRAINT merchant_city_not_null NOT NULL city,
	CONSTRAINT merchant_country_not_null NOT NULL country,
	CONSTRAINT merchant_creation_date_not_null NOT NULL creation_date,
	CONSTRAINT merchant_franchise_hub_visible_not_null NOT NULL franchise_hub_visible,
	CONSTRAINT merchant_fullname_not_null NOT NULL fullname,
	CONSTRAINT merchant_handicap_access_not_null NOT NULL handicap_access,
	CONSTRAINT merchant_id_not_null NOT NULL id,
	CONSTRAINT merchant_is_active_not_null NOT NULL is_active,
	CONSTRAINT merchant_merchanttel_not_null NOT NULL merchanttel,
	CONSTRAINT merchant_pkey PRIMARY KEY (id),
	CONSTRAINT merchant_siret_not_null NOT NULL siret,
	CONSTRAINT merchant_street_not_null NOT NULL street,
	CONSTRAINT merchant_street_number_not_null NOT NULL street_number,
	CONSTRAINT merchant_timezone_not_null NOT NULL timezone,
	CONSTRAINT merchant_token_not_null NOT NULL token,
	CONSTRAINT merchant_web_site_not_null NOT NULL web_site,
	CONSTRAINT merchant_zip_code_not_null NOT NULL zip_code,
	CONSTRAINT merchant_default_role_id_fkey FOREIGN KEY (default_role_id) REFERENCES public.roles(id)
);
CREATE INDEX merchant_franchise_id_idx ON public.merchant USING btree (franchise_id) WHERE (franchise_id IS NOT NULL);
CREATE UNIQUE INDEX uq_merchant_siret_valid ON public.merchant USING btree (siret) WHERE (((siret)::text ~ '^[0-9]{14}$'::text) AND is_active);


-- public.merchant_translation_languages definition

-- Drop table

-- DROP TABLE public.merchant_translation_languages;

CREATE TABLE public.merchant_translation_languages (
	merchant_id varchar(64) NOT NULL,
	lang_code varchar(5) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	created_at timestamptz DEFAULT now() NOT NULL,
	CONSTRAINT merchant_translation_languages_created_at_not_null NOT NULL created_at,
	CONSTRAINT merchant_translation_languages_enabled_not_null NOT NULL enabled,
	CONSTRAINT merchant_translation_languages_lang_code_not_null NOT NULL lang_code,
	CONSTRAINT merchant_translation_languages_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT merchant_translation_languages_pkey PRIMARY KEY (merchant_id, lang_code),
	CONSTRAINT merchant_translation_languages_ibfk_1 FOREIGN KEY (lang_code) REFERENCES public.available_languages(code)
);
CREATE INDEX idx_merchant_translation_languages_lang_code ON public.merchant_translation_languages USING btree (lang_code);


-- public.product_ratings definition

-- Drop table

-- DROP TABLE public.product_ratings;

CREATE TABLE public.product_ratings (
	id int8 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 9223372036854775807 START 1 CACHE 1 NO CYCLE) NOT NULL,
	order_rating_id int8 NOT NULL,
	product_id varchar(255) NOT NULL,
	rating int2 NOT NULL,
	CONSTRAINT product_ratings_id_check CHECK ((id >= 0)),
	CONSTRAINT product_ratings_id_not_null NOT NULL id,
	CONSTRAINT product_ratings_order_rating_id_check CHECK ((order_rating_id >= 0)),
	CONSTRAINT product_ratings_order_rating_id_not_null NOT NULL order_rating_id,
	CONSTRAINT product_ratings_pkey PRIMARY KEY (id),
	CONSTRAINT product_ratings_product_id_not_null NOT NULL product_id,
	CONSTRAINT product_ratings_rating_check CHECK ((rating >= 0)),
	CONSTRAINT product_ratings_rating_not_null NOT NULL rating,
	CONSTRAINT fk_product_ratings_order_rating FOREIGN KEY (order_rating_id) REFERENCES public.order_ratings(id) ON DELETE CASCADE
);
CREATE INDEX idx_product_ratings_idx_order_rating_id ON public.product_ratings USING btree (order_rating_id);


-- public.role_permissions definition

-- Drop table

-- DROP TABLE public.role_permissions;

CREATE TABLE public.role_permissions (
	role_id varchar(64) NOT NULL,
	permission_key varchar(64) NOT NULL,
	CONSTRAINT role_permissions_permission_key_not_null NOT NULL permission_key,
	CONSTRAINT role_permissions_pkey PRIMARY KEY (role_id, permission_key),
	CONSTRAINT role_permissions_role_id_not_null NOT NULL role_id,
	CONSTRAINT role_permissions_permission_key_fkey FOREIGN KEY (permission_key) REFERENCES public.permissions("key"),
	CONSTRAINT role_permissions_role_id_fkey FOREIGN KEY (role_id) REFERENCES public.roles(id) ON DELETE CASCADE
);


-- public.users_rights definition

-- Drop table

-- DROP TABLE public.users_rights;

CREATE TABLE public.users_rights (
	id int4 GENERATED ALWAYS AS IDENTITY( INCREMENT BY 1 MINVALUE 1 MAXVALUE 2147483647 START 1 CACHE 1 NO CYCLE) NOT NULL,
	user_id varchar(64) NULL,
	merchant_id varchar(64) NOT NULL,
	"token" varchar(255) NOT NULL,
	enabled bool DEFAULT true NOT NULL,
	access_wrreception bool DEFAULT true NOT NULL,
	position_id varchar(64) NULL,
	position_note text NULL,
	contract_type_code varchar(32) NULL,
	contract_start_date date NULL,
	contract_end_date date NULL,
	probation_end_date date NULL,
	last_medical_checkup_date date NULL,
	contract_hours numeric(5, 2) DEFAULT 35.00 NOT NULL,
	max_weekly_hours numeric(5, 2) DEFAULT 35.00 NOT NULL,
	required_rest_days int4 DEFAULT 2 NOT NULL,
	sunday_premium bool DEFAULT false NOT NULL,
	night_premium bool DEFAULT false NOT NULL,
	hourly_rate int8 DEFAULT 0 NOT NULL,
	gross_monthly_salary int8 DEFAULT 0 NOT NULL,
	employer_charges_pct numeric(5, 2) DEFAULT 45.00 NOT NULL,
	transport_cost int8 DEFAULT 0 NOT NULL,
	hr_comment text NULL,
	manage_menu bool DEFAULT false NOT NULL,
	manage_plannings bool DEFAULT false NOT NULL,
	manage_users bool DEFAULT false NOT NULL,
	manage_settings bool DEFAULT false NOT NULL,
	manage_haccp bool DEFAULT false NOT NULL,
	view_reports bool DEFAULT false NOT NULL,
	view_financials bool DEFAULT false NOT NULL,
	manage_customers bool DEFAULT false NOT NULL,
	"admin" bool DEFAULT false NOT NULL,
	print_merchant_cash_report bool DEFAULT false NOT NULL,
	open_cash_drawer bool DEFAULT false NOT NULL,
	last_login_at timestamptz DEFAULT now() NOT NULL,
	login_enabled bool DEFAULT true NOT NULL,
	pin_hash varchar(64) NULL,
	role_id varchar(64) NULL,
	CONSTRAINT users_rights_access_wrreception_not_null NOT NULL access_wrreception,
	CONSTRAINT users_rights_admin_not_null NOT NULL admin,
	CONSTRAINT users_rights_contract_hours_not_null NOT NULL contract_hours,
	CONSTRAINT users_rights_employer_charges_pct_not_null NOT NULL employer_charges_pct,
	CONSTRAINT users_rights_enabled_not_null NOT NULL enabled,
	CONSTRAINT users_rights_gross_monthly_salary_not_null NOT NULL gross_monthly_salary,
	CONSTRAINT users_rights_hourly_rate_not_null NOT NULL hourly_rate,
	CONSTRAINT users_rights_id_not_null NOT NULL id,
	CONSTRAINT users_rights_last_login_at_not_null NOT NULL last_login_at,
	CONSTRAINT users_rights_login_enabled_not_null NOT NULL login_enabled,
	CONSTRAINT users_rights_manage_customers_not_null NOT NULL manage_customers,
	CONSTRAINT users_rights_manage_haccp_not_null NOT NULL manage_haccp,
	CONSTRAINT users_rights_manage_menu_not_null NOT NULL manage_menu,
	CONSTRAINT users_rights_manage_plannings_not_null NOT NULL manage_plannings,
	CONSTRAINT users_rights_manage_settings_not_null NOT NULL manage_settings,
	CONSTRAINT users_rights_manage_users_not_null NOT NULL manage_users,
	CONSTRAINT users_rights_max_weekly_hours_not_null NOT NULL max_weekly_hours,
	CONSTRAINT users_rights_merchant_id_not_null NOT NULL merchant_id,
	CONSTRAINT users_rights_night_premium_not_null NOT NULL night_premium,
	CONSTRAINT users_rights_open_cash_drawer_not_null NOT NULL open_cash_drawer,
	CONSTRAINT users_rights_pkey PRIMARY KEY (id),
	CONSTRAINT users_rights_print_merchant_cash_report_not_null NOT NULL print_merchant_cash_report,
	CONSTRAINT users_rights_required_rest_days_not_null NOT NULL required_rest_days,
	CONSTRAINT users_rights_sunday_premium_not_null NOT NULL sunday_premium,
	CONSTRAINT users_rights_token_not_null NOT NULL token,
	CONSTRAINT users_rights_transport_cost_not_null NOT NULL transport_cost,
	CONSTRAINT users_rights_view_financials_not_null NOT NULL view_financials,
	CONSTRAINT users_rights_view_reports_not_null NOT NULL view_reports,
	CONSTRAINT users_rights_role_id_fkey FOREIGN KEY (role_id) REFERENCES public.roles(id)
);
CREATE INDEX idx_users_rights_role_id ON public.users_rights USING btree (role_id);