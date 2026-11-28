package ledger

import (
	"context"
	"errors"
	"fmt"
	"github.com/az58740/multi-project-manager/backend/internal/dbconfig"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"math/big"
	"strings"
	"time"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(ctx context.Context, url string) (*PostgresStore, error) {
	cfg, e := dbconfig.ParsePoolConfig(url)
	if e != nil {
		return nil, e
	}
	p, e := pgxpool.NewWithConfig(ctx, cfg)
	if e != nil {
		return nil, e
	}
	if e = p.Ping(ctx); e != nil {
		p.Close()
		return nil, e
	}
	return &PostgresStore{p}, nil
}
func (s *PostgresStore) Close() { s.pool.Close() }

const accountCols = `id, scope, COALESCE(shared_scope,''), COALESCE(project_id,''), code, name, COALESCE(account_number,''), COALESCE(bank_name,''), account_type, COALESCE(currency,''), is_active, opening_balance::text, created_at, COALESCE(company_id,'')`

func scanAccount(row interface{ Scan(...any) error }) (Account, error) {
	var a Account
	e := row.Scan(&a.ID, &a.Scope, &a.SharedScope, &a.ProjectID, &a.Code, &a.Name, &a.AccountNumber, &a.BankName, &a.AccountType, &a.Currency, &a.IsActive, &a.OpeningBalance, &a.CreatedAt, &a.CompanyID)
	a.CurrentBalance = a.OpeningBalance
	return a, e
}
func (s *PostgresStore) ListAccounts(ctx context.Context, pid string) ([]Account, error) {
	rows, e := s.pool.Query(ctx, `SELECT `+accountCols+` FROM ledger_accounts a WHERE (a.scope='shared' AND (a.shared_scope='all' OR a.shared_scope=(SELECT type FROM projects WHERE id=$1))) OR a.project_id=$1 OR (a.scope='company' AND a.company_id=(SELECT company_id FROM projects WHERE id=$1)) ORDER BY a.scope,a.code`, pid)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		a, e := scanAccount(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	balances, e := s.pool.Query(ctx, `SELECT l.account_id, COALESCE(SUM(l.debit_amount-l.credit_amount),0)::text FROM ledger_journal_lines l JOIN ledger_journal_entries e ON e.id=l.entry_id WHERE e.project_id=$1 GROUP BY l.account_id`, pid)
	if e != nil {
		return nil, e
	}
	defer balances.Close()
	current := map[string]string{}
	for balances.Next() {
		var id, value string
		if e = balances.Scan(&id, &value); e != nil {
			return nil, e
		}
		current[id] = value
	}
	if e = balances.Err(); e != nil {
		return nil, e
	}
	for i := range out {
		if value, ok := current[out[i].ID]; ok {
			opening, _ := new(big.Rat).SetString(out[i].OpeningBalance)
			movement, _ := new(big.Rat).SetString(value)
			if opening != nil && movement != nil {
				out[i].CurrentBalance = strings.TrimRight(strings.TrimRight(new(big.Rat).Add(opening, movement).FloatString(12), "0"), ".")
			}
		}
	}
	return out, nil
}
func (s *PostgresStore) CreateAccount(ctx context.Context, pid string, in AccountInput) (Account, error) {
	in.Code, in.Name, in.AccountNumber, in.BankName, in.Currency = strings.TrimSpace(in.Code), strings.TrimSpace(in.Name), strings.TrimSpace(in.AccountNumber), strings.TrimSpace(in.BankName), strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.OpeningBalance == "" {
		in.OpeningBalance = "0"
	}
	if !validAccount(in) {
		return Account{}, ErrInvalidInput
	}
	project := any(nil)
	sharedScope := strings.TrimSpace(in.SharedScope)
	if in.Scope == "project" {
		project = pid
		if in.ScopeProjectID != "" {
			project = in.ScopeProjectID
		}
		sharedScope = "project"
	}
	a, e := scanAccount(s.pool.QueryRow(ctx, `INSERT INTO ledger_accounts(id,scope,shared_scope,project_id,code,name,account_number,bank_name,account_type,currency,opening_balance,is_active) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING `+accountCols, newID("acct_"), in.Scope, sharedScope, project, newID("ACC-"), in.Name, in.AccountNumber, in.BankName, in.AccountType, in.Currency, in.OpeningBalance, in.IsActive))
	if e != nil {
		if isUnique(e) {
			return Account{}, ErrConflict
		}
		return Account{}, e
	}
	return a, nil
}

func (s *PostgresStore) UpdateAccount(ctx context.Context, pid, id string, in AccountInput) (Account, error) {
	in.Name, in.AccountNumber, in.BankName, in.Currency = strings.TrimSpace(in.Name), strings.TrimSpace(in.AccountNumber), strings.TrimSpace(in.BankName), strings.ToUpper(strings.TrimSpace(in.Currency))
	if in.OpeningBalance == "" {
		in.OpeningBalance = "0"
	}
	if !validAccount(in) {
		return Account{}, ErrInvalidInput
	}
	projectID := any(pid)
	if in.Scope == "project" && in.ScopeProjectID != "" {
		projectID = in.ScopeProjectID
	}
	if in.Scope == "shared" {
		projectID = nil
		if in.SharedScope == "" {
			in.SharedScope = "all"
		}
	}
	a, err := scanAccount(s.pool.QueryRow(ctx, `UPDATE ledger_accounts SET scope=$1, shared_scope=$2, project_id=$3, name=$4, account_number=$5, bank_name=$6, currency=$7, account_type=$8, opening_balance=$9, is_active=$10 WHERE id=$11 AND (project_id=$12 OR scope='shared') RETURNING `+accountCols, in.Scope, in.SharedScope, projectID, in.Name, in.AccountNumber, in.BankName, in.Currency, in.AccountType, in.OpeningBalance, in.IsActive, id, pid))
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	return a, err
}
func (s *PostgresStore) ListEntries(ctx context.Context, pid string) ([]JournalEntry, error) {
	rows, e := s.pool.Query(ctx, `SELECT id,project_id,COALESCE(company_id,''),COALESCE(fiscal_period_id,''),entry_date::text,description,idempotency_key,COALESCE(created_by,''),created_at FROM ledger_journal_entries WHERE project_id=$1 ORDER BY entry_date DESC,id DESC`, pid)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []JournalEntry{}
	for rows.Next() {
		var x JournalEntry
		if e = rows.Scan(&x.ID, &x.ProjectID, &x.CompanyID, &x.FiscalPeriodID, &x.EntryDate, &x.Description, &x.IdempotencyKey, &x.CreatedBy, &x.CreatedAt); e != nil {
			return nil, e
		}
		x.Lines, e = loadLines(ctx, s.pool, x.ID)
		if e != nil {
			return nil, e
		}
		out = append(out, x)
	}
	return out, rows.Err()
}
func loadLines(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, id string) ([]JournalLine, error) {
	rows, e := q.Query(ctx, `SELECT id,account_id,currency,debit_amount::text,credit_amount::text,functional_debit::text,functional_credit::text,exchange_rate::text,memo FROM ledger_journal_lines WHERE entry_id=$1 ORDER BY id`, id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []JournalLine{}
	for rows.Next() {
		var l JournalLine
		if e = rows.Scan(&l.ID, &l.AccountID, &l.Currency, &l.DebitAmount, &l.CreditAmount, &l.FunctionalDebit, &l.FunctionalCredit, &l.ExchangeRate, &l.Memo); e != nil {
			return nil, e
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
func (s *PostgresStore) CreateEntry(ctx context.Context, pid, actor string, in EntryInput) (JournalEntry, error) {
	in, e := prepareEntry(in)
	if e != nil {
		return JournalEntry{}, e
	}
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return JournalEntry{}, e
	}
	defer tx.Rollback(ctx)
	var existing JournalEntry
	e = tx.QueryRow(ctx, `SELECT id,project_id,COALESCE(company_id,''),COALESCE(fiscal_period_id,''),entry_date::text,description,idempotency_key,COALESCE(created_by,''),created_at FROM ledger_journal_entries WHERE project_id=$1 AND idempotency_key=$2`, pid, in.IdempotencyKey).Scan(&existing.ID, &existing.ProjectID, &existing.CompanyID, &existing.FiscalPeriodID, &existing.EntryDate, &existing.Description, &existing.IdempotencyKey, &existing.CreatedBy, &existing.CreatedAt)
	if e == nil {
		existing.Lines, e = loadLines(ctx, tx, existing.ID)
		if e != nil {
			return JournalEntry{}, e
		}
		return existing, tx.Commit(ctx)
	}
	if !errors.Is(e, pgx.ErrNoRows) {
		return JournalEntry{}, e
	}
	var companyID string
	if e = tx.QueryRow(ctx, `SELECT COALESCE(company_id, '') FROM projects WHERE id=$1`, pid).Scan(&companyID); e != nil {
		return JournalEntry{}, e
	}
	if companyID == "" && in.FiscalPeriodID != "" {
		return JournalEntry{}, ErrInvalidInput
	}
	if companyID != "" {
		if in.FiscalPeriodID == "" {
			return JournalEntry{}, ErrInvalidInput
		}
		var periodIsOpen bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounting_fiscal_periods WHERE id=$1 AND company_id=$2 AND status='open' AND start_date <= $3::date AND end_date >= $3::date)`, in.FiscalPeriodID, companyID, in.EntryDate).Scan(&periodIsOpen); e != nil {
			return JournalEntry{}, e
		}
		if !periodIsOpen {
			return JournalEntry{}, ErrInvalidInput
		}
	}
	for _, l := range in.Lines {
			var ok bool
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ledger_accounts a WHERE a.id=$1 AND a.is_active AND (a.scope='shared' OR (a.scope='project' AND a.project_id=$2) OR (a.scope='company' AND a.company_id=NULLIF($3,''))) AND (a.company_id IS NULL OR a.company_id=NULLIF($3,'')))`, l.AccountID, pid, companyID).Scan(&ok); e != nil {
			return JournalEntry{}, e
		}
		if !ok {
			return JournalEntry{}, ErrAccountNotFound
		}
	}
	entry := JournalEntry{ID: newID("je_"), ProjectID: pid, CompanyID: companyID, FiscalPeriodID: in.FiscalPeriodID, EntryDate: in.EntryDate, Description: in.Description, IdempotencyKey: in.IdempotencyKey, CreatedBy: actor, CreatedAt: time.Now().UTC(), Lines: make([]JournalLine, len(in.Lines))}
	e = tx.QueryRow(ctx, `INSERT INTO ledger_journal_entries(id,project_id,company_id,fiscal_period_id,entry_date,description,idempotency_key,created_by) VALUES($1,$2,NULLIF($3,''),NULLIF($4,''),$5,$6,$7,NULLIF($8,'')) RETURNING created_at`, entry.ID, pid, companyID, in.FiscalPeriodID, in.EntryDate, in.Description, in.IdempotencyKey, actor).Scan(&entry.CreatedAt)
	if e != nil {
		return JournalEntry{}, e
	}
	for i, l := range in.Lines {
		line := JournalLine{ID: newID("line_"), AccountID: l.AccountID, Currency: l.Currency, DebitAmount: l.DebitAmount, CreditAmount: l.CreditAmount, FunctionalDebit: l.FunctionalDebit, FunctionalCredit: l.FunctionalCredit, ExchangeRate: l.ExchangeRate, Memo: l.Memo}
		entry.Lines[i] = line
		if _, e = tx.Exec(ctx, `INSERT INTO ledger_journal_lines(id,entry_id,account_id,currency,debit_amount,credit_amount,functional_debit,functional_credit,exchange_rate,memo) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, line.ID, entry.ID, line.AccountID, line.Currency, line.DebitAmount, line.CreditAmount, line.FunctionalDebit, line.FunctionalCredit, line.ExchangeRate, line.Memo); e != nil {
			return JournalEntry{}, e
		}
	}
	if e = tx.Commit(ctx); e != nil {
		if isUnique(e) {
			// Another request won the unique-key race. Return its committed entry
			// so a network retry remains idempotent instead of leaking a conflict.
			var winner JournalEntry
			winnerErr := s.pool.QueryRow(ctx, `SELECT id,project_id,COALESCE(company_id,''),COALESCE(fiscal_period_id,''),entry_date::text,description,idempotency_key,COALESCE(created_by,''),created_at FROM ledger_journal_entries WHERE project_id=$1 AND idempotency_key=$2`, pid, in.IdempotencyKey).Scan(&winner.ID, &winner.ProjectID, &winner.CompanyID, &winner.FiscalPeriodID, &winner.EntryDate, &winner.Description, &winner.IdempotencyKey, &winner.CreatedBy, &winner.CreatedAt)
			if winnerErr != nil {
				return JournalEntry{}, winnerErr
			}
			winner.Lines, winnerErr = loadLines(ctx, s.pool, winner.ID)
			return winner, winnerErr
		}
		return JournalEntry{}, e
	}
	return entry, nil
}

const productCols = `id, COALESCE(project_id,''), code, name, item_type, unit, currency, is_active, opening_stock::text, current_stock::text, created_at, scope, shared_scope`

func scanProduct(row interface{ Scan(...any) error }) (Product, error) {
	var p Product
	err := row.Scan(&p.ID, &p.ProjectID, &p.Code, &p.Name, &p.ItemType, &p.Unit, &p.Currency, &p.IsActive, &p.OpeningStock, &p.CurrentStock, &p.CreatedAt, &p.Scope, &p.SharedScope)
	return p, err
}

func (s *PostgresStore) ListProducts(ctx context.Context, pid string) ([]Product, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+productCols+` FROM ledger_products WHERE (project_id=$1 OR (scope='shared' AND (shared_scope='all' OR shared_scope=(SELECT type FROM projects WHERE id=$1)))) ORDER BY scope, item_type, name, id`, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Product{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

func (s *PostgresStore) CreateProduct(ctx context.Context, pid string, in ProductInput) (Product, error) {
	in, err := prepareProduct(in)
	if err != nil {
		return Product{}, err
	}
	projectID := any(pid)
	if in.Scope == "project" && in.ScopeProjectID != "" {
		projectID = in.ScopeProjectID
	}
	if in.Scope == "shared" {
		projectID = nil
	}
	p, err := scanProduct(s.pool.QueryRow(ctx, `INSERT INTO ledger_products(id,project_id,code,name,item_type,unit,currency,scope,shared_scope,opening_stock,current_stock,is_active) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING `+productCols, newID("prod_"), projectID, newID("SKU-"), in.Name, in.ItemType, in.Unit, in.Currency, in.Scope, in.SharedScope, in.OpeningStock, in.CurrentStock, in.IsActive))
	if err != nil {
		if isUnique(err) {
			return Product{}, ErrConflict
		}
		return Product{}, err
	}
	return p, nil
}

func (s *PostgresStore) UpdateProduct(ctx context.Context, pid, id string, in ProductInput) (Product, error) {
	in, err := prepareProduct(in)
	if err != nil {
		return Product{}, err
	}
	projectID := any(pid)
	if in.Scope == "project" && in.ScopeProjectID != "" {
		projectID = in.ScopeProjectID
	}
	if in.Scope == "shared" {
		projectID = nil
		if in.SharedScope == "" {
			in.SharedScope = "all"
		}
	}
	p, err := scanProduct(s.pool.QueryRow(ctx, `UPDATE ledger_products SET scope=$1, shared_scope=$2, project_id=$3, name=$4, item_type=$5, unit=$6, currency=$7, opening_stock=$8, current_stock=$9, is_active=$10 WHERE id=$11 AND (project_id=$12 OR scope='shared') RETURNING `+productCols, in.Scope, in.SharedScope, projectID, in.Name, in.ItemType, in.Unit, in.Currency, in.OpeningStock, in.CurrentStock, in.IsActive, id, pid))
	if errors.Is(err, pgx.ErrNoRows) {
		return Product{}, ErrProductNotFound
	}
	return p, err
}

func isUnique(e error) bool {
	var pe interface{ SQLState() string }
	return errors.As(e, &pe) && pe.SQLState() == "23505"
}

var _ = fmt.Sprintf

const exchangeCols = `id, project_id, name, address, primary_phone, secondary_phone, is_active, created_at`

func scanExchange(row interface{ Scan(...any) error }) (Exchange, error) {
	var item Exchange
	err := row.Scan(&item.ID, &item.ProjectID, &item.Name, &item.Address, &item.PrimaryPhone, &item.SecondaryPhone, &item.IsActive, &item.CreatedAt)
	return item, err
}

func (s *PostgresStore) ListExchanges(ctx context.Context, pid string) ([]Exchange, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+exchangeCols+` FROM ledger_exchanges WHERE project_id=$1 AND is_active ORDER BY name, id`, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Exchange{}
	for rows.Next() {
		item, err := scanExchange(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresStore) CreateExchange(ctx context.Context, pid string, in ExchangeInput) (Exchange, error) {
	in, err := prepareExchange(in)
	if err != nil {
		return Exchange{}, err
	}
	item, err := scanExchange(s.pool.QueryRow(ctx, `INSERT INTO ledger_exchanges(id,project_id,name,address,primary_phone,secondary_phone) VALUES($1,$2,$3,$4,$5,$6) RETURNING `+exchangeCols, newID("exch_"), pid, in.Name, in.Address, in.PrimaryPhone, in.SecondaryPhone))
	if err != nil {
		if isUnique(err) {
			return Exchange{}, ErrConflict
		}
		return Exchange{}, err
	}
	return item, nil
}
