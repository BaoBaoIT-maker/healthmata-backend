-- Phase 5.1: Flow 13 (Family Plus Billing, Subscriptions, Restore, Webhooks, OPS06 Finance Reconcile)
-- and reusable RBAC column users.system_role (for OPS06 and Flows 16-18).
-- Strict 3NF:
--   - 3 tables only: billing_offers, billing_subscriptions, billing_transactions (no redundant webhook/entitlement tables).
--   - billing_offers holds canonical cross-store SKUs (no channel/environment/plan_code).
--   - billing_subscriptions holds is_sandbox (1 byte) for App Store Review 2.1 separation.
--   - billing_transactions is an immutable append-only ledger deriving payer/channel/is_sandbox via subscription_id.

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS system_role VARCHAR(24) NOT NULL DEFAULT 'USER'
    CHECK (system_role IN ('USER', 'DOCTOR', 'SUPPORT', 'FINANCE', 'FINANCE_REVIEWER', 'FINANCE_EXECUTOR'));

CREATE TABLE IF NOT EXISTS billing_offers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code VARCHAR(64) NOT NULL,
    billing_period VARCHAR(16) NOT NULL CHECK (billing_period IN ('MONTHLY', 'YEARLY')),
    price_minor BIGINT NOT NULL CHECK (price_minor > 0),
    currency VARCHAR(3) NOT NULL,
    feature_codes JSONB NOT NULL DEFAULT '[]'::jsonb,
    title_i18n JSONB NOT NULL,
    features_i18n JSONB NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT FALSE,
    version INT NOT NULL DEFAULT 1,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT uq_billing_offers_code UNIQUE (code)
);

CREATE TABLE IF NOT EXISTS billing_subscriptions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payer_account_id UUID NULL,
    beneficiary_profile_id UUID NULL,
    offer_id UUID NOT NULL,
    channel VARCHAR(24) NOT NULL CHECK (channel IN ('APPLE_APP_STORE', 'GOOGLE_PLAY', 'SANDBOX_SIMULATOR')),
    external_subscription_id VARCHAR(128) NOT NULL,
    is_sandbox BOOLEAN NOT NULL DEFAULT FALSE,
    status VARCHAR(24) NOT NULL CHECK (status IN (
        'PENDING_VERIFICATION',
        'ACTIVE',
        'CANCEL_SCHEDULED',
        'GRACE_PERIOD',
        'EXPIRED',
        'REFUNDED',
        'REVOKED'
    )),
    auto_renew BOOLEAN NOT NULL DEFAULT TRUE,
    current_period_start TIMESTAMPTZ NULL,
    current_period_end TIMESTAMPTZ NULL,
    last_source_event_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    version INT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_billing_subscriptions_payer FOREIGN KEY (payer_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT fk_billing_subscriptions_profile FOREIGN KEY (beneficiary_profile_id) REFERENCES profiles (id) ON DELETE SET NULL,
    CONSTRAINT fk_billing_subscriptions_offer FOREIGN KEY (offer_id) REFERENCES billing_offers (id) ON DELETE RESTRICT,
    CONSTRAINT uq_billing_subscriptions_channel_ext UNIQUE (channel, external_subscription_id),
    CONSTRAINT chk_billing_subscriptions_period CHECK (
        current_period_start IS NULL OR current_period_end IS NULL OR current_period_end > current_period_start
    )
);

-- Partial covering index: enforces max 1 active subscription per payer and enables Index-Only Scan entitlement checks.
CREATE UNIQUE INDEX IF NOT EXISTS uq_billing_subscriptions_active_payer
    ON billing_subscriptions (payer_account_id)
    INCLUDE (offer_id, beneficiary_profile_id, status, auto_renew, current_period_end, version)
    WHERE payer_account_id IS NOT NULL AND status IN ('ACTIVE', 'CANCEL_SCHEDULED', 'GRACE_PERIOD');

CREATE INDEX IF NOT EXISTS idx_billing_subscriptions_payer_updated
    ON billing_subscriptions (payer_account_id, updated_at DESC)
    WHERE payer_account_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS billing_transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    subscription_id UUID NOT NULL,
    offer_id UUID NOT NULL,
    actor_account_id UUID NULL,
    external_tx_id VARCHAR(128) NOT NULL,
    tx_type VARCHAR(24) NOT NULL CHECK (tx_type IN ('PURCHASE', 'RENEWAL', 'CANCEL_RENEWAL', 'REFUND', 'REVOKE', 'RECONCILE')),
    status VARCHAR(24) NOT NULL CHECK (status IN ('PENDING_VERIFICATION', 'VERIFIED', 'FAILED', 'REFUNDED', 'REVOKED')),
    amount_minor BIGINT NOT NULL CHECK (amount_minor >= 0),
    currency VARCHAR(3) NOT NULL,
    receipt_hash VARCHAR(64) NOT NULL DEFAULT '',
    note VARCHAR(255) NOT NULL DEFAULT '',
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT fk_billing_transactions_subscription FOREIGN KEY (subscription_id) REFERENCES billing_subscriptions (id) ON DELETE RESTRICT,
    CONSTRAINT fk_billing_transactions_offer FOREIGN KEY (offer_id) REFERENCES billing_offers (id) ON DELETE RESTRICT,
    CONSTRAINT fk_billing_transactions_actor FOREIGN KEY (actor_account_id) REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT uq_billing_transactions_sub_ext_type UNIQUE (subscription_id, external_tx_id, tx_type)
);

CREATE INDEX IF NOT EXISTS idx_billing_transactions_sub_occurred
    ON billing_transactions (subscription_id, occurred_at DESC, id DESC);

-- Seed canonical bilingual Family Plus offers matching prototype s35.
INSERT INTO billing_offers (
    code, billing_period, price_minor, currency, feature_codes, title_i18n, features_i18n, is_active, version
) VALUES
(
    'family_plus_monthly',
    'MONTHLY',
    59000,
    'VND',
    '["REPORT_TEMPLATE_FAMILY_PLUS"]'::jsonb,
    '{"vi":"Family Plus · Hàng tháng","en":"Family Plus · Monthly"}'::jsonb,
    '{"vi":["Báo cáo nâng cao Family Plus","Mẫu tổng hợp mở rộng cho gia đình","Giữ nguyên toàn bộ tính năng cơ bản và xuất dữ liệu gốc"],"en":["Family Plus extended report template","Expanded family summary formats","All core tracking and raw data export remain free"]}'::jsonb,
    TRUE,
    1
),
(
    'family_plus_yearly',
    'YEARLY',
    590000,
    'VND',
    '["REPORT_TEMPLATE_FAMILY_PLUS"]'::jsonb,
    '{"vi":"Family Plus · Hàng năm","en":"Family Plus · Yearly"}'::jsonb,
    '{"vi":["Báo cáo nâng cao Family Plus","Mẫu tổng hợp mở rộng cho gia đình","Tiết kiệm 2 tháng so với gói hàng tháng"],"en":["Family Plus extended report template","Expanded family summary formats","Save 2 months compared to monthly billing"]}'::jsonb,
    TRUE,
    1
)
ON CONFLICT (code) DO NOTHING;
