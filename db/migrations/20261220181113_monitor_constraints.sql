-- +goose Up
ALTER TABLE monitors
    ADD COLUMN suspended_at     TIMESTAMPTZ,
    ADD COLUMN suspended_reason TEXT;

ALTER TABLE monitors
    ADD CONSTRAINT monitors_name_len_chk
        CHECK (char_length(name) BETWEEN 1 AND 100),

    -- http(s) only, bounded length, no user:pass@host
    ADD CONSTRAINT monitors_url_len_chk
        CHECK (char_length(url) <= 2048),
    ADD CONSTRAINT monitors_url_scheme_chk
        CHECK (url ~* '^https?://'),
    ADD CONSTRAINT monitors_url_no_userinfo_chk
        CHECK (url !~ '^[a-zA-Z]+://[^/?#]*@'),

    -- timeout capped at 30s and always below the interval
    ADD CONSTRAINT monitors_timeout_max_chk
        CHECK (timeout_ms <= 30000),
    ADD CONSTRAINT monitors_timeout_lt_interval_chk
        CHECK (timeout_ms < interval_seconds * 1000),

    ADD CONSTRAINT monitors_expected_status_chk
        CHECK (expected_status BETWEEN 100 AND 599),

    -- headers / query params must be JSON objects with a size cap
    ADD CONSTRAINT monitors_headers_shape_chk
        CHECK (jsonb_typeof(headers) = 'object' AND octet_length(headers::text) <= 8192),
    ADD CONSTRAINT monitors_query_params_shape_chk
        CHECK (jsonb_typeof(query_params) = 'object' AND octet_length(query_params::text) <= 4096),

    -- body: size cap, no body on GET/HEAD, content type from an allowlist
    ADD CONSTRAINT monitors_body_size_chk
        CHECK (body IS NULL OR octet_length(body::text) <= 65536),
    ADD CONSTRAINT monitors_body_method_chk
        CHECK (body IS NULL OR method NOT IN ('GET', 'HEAD')),
    ADD CONSTRAINT monitors_body_content_type_chk
        CHECK (body_content_type IS NULL OR body_content_type IN (
            'application/json',
            'application/x-www-form-urlencoded',
            'text/plain'
        )),
    ADD CONSTRAINT monitors_body_content_type_pair_chk
        CHECK ((body IS NULL) = (body_content_type IS NULL)),

    -- a suspension needs a reason
    ADD CONSTRAINT monitors_suspended_reason_chk
        CHECK (suspended_at IS NULL OR suspended_reason IS NOT NULL);

-- +goose Down
ALTER TABLE monitors
    DROP CONSTRAINT monitors_suspended_reason_chk,
    DROP CONSTRAINT monitors_body_content_type_pair_chk,
    DROP CONSTRAINT monitors_body_content_type_chk,
    DROP CONSTRAINT monitors_body_method_chk,
    DROP CONSTRAINT monitors_body_size_chk,
    DROP CONSTRAINT monitors_query_params_shape_chk,
    DROP CONSTRAINT monitors_headers_shape_chk,
    DROP CONSTRAINT monitors_expected_status_chk,
    DROP CONSTRAINT monitors_timeout_lt_interval_chk,
    DROP CONSTRAINT monitors_timeout_max_chk,
    DROP CONSTRAINT monitors_url_no_userinfo_chk,
    DROP CONSTRAINT monitors_url_scheme_chk,
    DROP CONSTRAINT monitors_url_len_chk,
    DROP CONSTRAINT monitors_name_len_chk;

ALTER TABLE monitors
    DROP COLUMN suspended_reason,
    DROP COLUMN suspended_at;