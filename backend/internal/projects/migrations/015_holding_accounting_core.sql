CREATE TABLE holding_companies (
    id TEXT PRIMARY KEY,
    code TEXT NOT NULL UNIQUE CHECK (length(btrim(code)) > 0),
    name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
    parent_company_id TEXT REFERENCES holding_companies(id) ON DELETE RESTRICT,
    country_code CHAR(2) NOT NULL DEFAULT '',
    base_currency CHAR(3) NOT NULL,
    fiscal_year_start_month SMALLINT NOT NULL DEFAULT 1 CHECK (fiscal_year_start_month BETWEEN 1 AND 12),
    is_parent BOOLEAN NOT NULL DEFAULT FALSE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (parent_company_id IS NULL OR parent_company_id <> id)
);

CREATE INDEX holding_companies_parent_idx ON holding_companies(parent_company_id, is_active, code);

ALTER TABLE projects ADD COLUMN company_id TEXT REFERENCES holding_companies(id) ON DELETE RESTRICT;
CREATE INDEX projects_company_idx ON projects(company_id, status, code);

ALTER TABLE ledger_accounts ADD COLUMN company_id TEXT REFERENCES holding_companies(id) ON DELETE RESTRICT;
ALTER TABLE ledger_accounts ADD COLUMN parent_account_id TEXT REFERENCES ledger_accounts(id) ON DELETE RESTRICT;
ALTER TABLE ledger_accounts ADD COLUMN normal_balance TEXT NOT NULL DEFAULT 'debit' CHECK (normal_balance IN ('debit', 'credit'));
ALTER TABLE ledger_accounts ADD COLUMN is_control_account BOOLEAN NOT NULL DEFAULT FALSE;
CREATE INDEX ledger_accounts_company_parent_idx ON ledger_accounts(company_id, parent_account_id, code);
CREATE UNIQUE INDEX ledger_accounts_company_code_uq ON ledger_accounts(company_id, code) WHERE company_id IS NOT NULL;

ALTER TABLE ledger_journal_entries ADD COLUMN company_id TEXT REFERENCES holding_companies(id) ON DELETE RESTRICT;
ALTER TABLE ledger_journal_entries ADD COLUMN status TEXT NOT NULL DEFAULT 'posted' CHECK (status IN ('draft', 'posted', 'reversed'));
ALTER TABLE ledger_journal_entries ADD COLUMN source_module TEXT NOT NULL DEFAULT 'manual';
ALTER TABLE ledger_journal_entries ADD COLUMN source_reference TEXT NOT NULL DEFAULT '';
ALTER TABLE ledger_journal_entries ADD COLUMN reversal_of_entry_id TEXT REFERENCES ledger_journal_entries(id) ON DELETE RESTRICT;
CREATE INDEX ledger_entries_company_date_idx ON ledger_journal_entries(company_id, entry_date DESC, id DESC);
CREATE INDEX ledger_entries_source_idx ON ledger_journal_entries(project_id, source_module, source_reference) WHERE source_reference <> '';

CREATE TABLE accounting_fiscal_periods (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL REFERENCES holding_companies(id) ON DELETE RESTRICT,
    code TEXT NOT NULL,
    name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
    start_date DATE NOT NULL,
    end_date DATE NOT NULL,
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closing', 'closed')),
    closed_at TIMESTAMPTZ,
    closed_by TEXT REFERENCES auth_users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (start_date <= end_date),
    UNIQUE (company_id, code),
    UNIQUE (id, company_id)
);

CREATE INDEX accounting_periods_company_dates_idx ON accounting_fiscal_periods(company_id, start_date, end_date);

ALTER TABLE ledger_journal_entries ADD COLUMN fiscal_period_id TEXT;
ALTER TABLE ledger_journal_entries ADD CONSTRAINT ledger_entry_period_company_fk
    FOREIGN KEY (fiscal_period_id, company_id) REFERENCES accounting_fiscal_periods(id, company_id) ON DELETE RESTRICT;

CREATE TABLE accounting_dimensions (
    id TEXT PRIMARY KEY,
    company_id TEXT NOT NULL REFERENCES holding_companies(id) ON DELETE RESTRICT,
    code TEXT NOT NULL CHECK (length(btrim(code)) > 0),
    name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
    dimension_type TEXT NOT NULL CHECK (dimension_type IN ('cost_center', 'business_unit', 'warehouse', 'shipment', 'construction_project', 'property', 'contract', 'custom')),
    is_required BOOLEAN NOT NULL DEFAULT FALSE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (company_id, code),
    UNIQUE (id, company_id)
);

CREATE TABLE accounting_dimension_values (
    id TEXT PRIMARY KEY,
    dimension_id TEXT NOT NULL REFERENCES accounting_dimensions(id) ON DELETE RESTRICT,
    code TEXT NOT NULL CHECK (length(btrim(code)) > 0),
    name TEXT NOT NULL CHECK (length(btrim(name)) > 0),
    parent_value_id TEXT REFERENCES accounting_dimension_values(id) ON DELETE RESTRICT,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (dimension_id, code),
    UNIQUE (id, dimension_id)
);

CREATE INDEX accounting_dimension_values_tree_idx ON accounting_dimension_values(dimension_id, parent_value_id, code);

CREATE TABLE ledger_line_dimensions (
    journal_line_id TEXT NOT NULL REFERENCES ledger_journal_lines(id) ON DELETE CASCADE,
    dimension_id TEXT NOT NULL REFERENCES accounting_dimensions(id) ON DELETE RESTRICT,
    dimension_value_id TEXT NOT NULL,
    PRIMARY KEY (journal_line_id, dimension_id),
    FOREIGN KEY (dimension_value_id, dimension_id) REFERENCES accounting_dimension_values(id, dimension_id) ON DELETE RESTRICT
);

CREATE INDEX ledger_line_dimensions_value_idx ON ledger_line_dimensions(dimension_id, dimension_value_id, journal_line_id);

CREATE TABLE intercompany_transactions (
    id TEXT PRIMARY KEY,
    group_reference TEXT NOT NULL,
    from_company_id TEXT NOT NULL REFERENCES holding_companies(id) ON DELETE RESTRICT,
    to_company_id TEXT NOT NULL REFERENCES holding_companies(id) ON DELETE RESTRICT,
    from_entry_id TEXT REFERENCES ledger_journal_entries(id) ON DELETE RESTRICT,
    to_entry_id TEXT REFERENCES ledger_journal_entries(id) ON DELETE RESTRICT,
    currency CHAR(3) NOT NULL,
    amount NUMERIC(38, 12) NOT NULL CHECK (amount > 0),
    status TEXT NOT NULL DEFAULT 'unmatched' CHECK (status IN ('unmatched', 'matched', 'eliminated')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (from_company_id <> to_company_id),
    UNIQUE (group_reference, from_company_id, to_company_id)
);

CREATE INDEX intercompany_status_idx ON intercompany_transactions(status, from_company_id, to_company_id);
