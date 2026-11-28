ALTER TABLE ledger_accounts DROP CONSTRAINT ledger_accounts_scope_check;
ALTER TABLE ledger_accounts ADD CONSTRAINT ledger_accounts_scope_check CHECK (scope IN ('project', 'shared', 'company'));
ALTER TABLE ledger_accounts DROP CONSTRAINT ledger_accounts_check;
ALTER TABLE ledger_accounts DROP CONSTRAINT ledger_accounts_shared_scope_shape_ck;
ALTER TABLE ledger_accounts ADD CONSTRAINT ledger_accounts_shared_scope_shape_ck CHECK (
  (scope = 'shared' AND shared_scope <> 'project') OR
  (scope = 'project' AND shared_scope = 'project') OR
  (scope = 'company' AND shared_scope = 'project')
);
ALTER TABLE ledger_accounts ADD CONSTRAINT ledger_accounts_check CHECK (
  (scope = 'shared' AND project_id IS NULL AND company_id IS NULL) OR
  (scope = 'project' AND project_id IS NOT NULL AND company_id IS NULL) OR
  (scope = 'company' AND project_id IS NULL AND company_id IS NOT NULL)
);
