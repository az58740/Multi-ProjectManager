package holding

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidAccountingInput = errors.New("invalid company accounting input")
	ErrAccountingConflict     = errors.New("company accounting record conflicts")
)

type CompanyAccount struct {
	ID               string    `json:"id"`
	CompanyID        string    `json:"companyId"`
	ParentAccountID  string    `json:"parentAccountId,omitempty"`
	Code             string    `json:"code"`
	Name             string    `json:"name"`
	AccountType      string    `json:"accountType"`
	Currency         string    `json:"currency"`
	NormalBalance    string    `json:"normalBalance"`
	IsControlAccount bool      `json:"isControlAccount"`
	IsActive         bool      `json:"isActive"`
	CreatedAt        time.Time `json:"createdAt"`
}

type CompanyAccountInput struct {
	ParentAccountID  string `json:"parentAccountId"`
	Code             string `json:"code"`
	Name             string `json:"name"`
	AccountType      string `json:"accountType"`
	Currency         string `json:"currency"`
	NormalBalance    string `json:"normalBalance"`
	IsControlAccount bool   `json:"isControlAccount"`
	IsActive         bool   `json:"isActive"`
}

type FiscalPeriod struct {
	ID        string     `json:"id"`
	CompanyID string     `json:"companyId"`
	Code      string     `json:"code"`
	Name      string     `json:"name"`
	StartDate string     `json:"startDate"`
	EndDate   string     `json:"endDate"`
	Status    string     `json:"status"`
	ClosedAt  *time.Time `json:"closedAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

type FiscalPeriodInput struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	StartDate string `json:"startDate"`
	EndDate   string `json:"endDate"`
}

func prepareCompanyAccount(in CompanyAccountInput) (CompanyAccountInput, error) {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	in.ParentAccountID = strings.TrimSpace(in.ParentAccountID)
	in.AccountType = strings.TrimSpace(in.AccountType)
	in.Currency = strings.ToUpper(strings.TrimSpace(in.Currency))
	in.NormalBalance = strings.ToLower(strings.TrimSpace(in.NormalBalance))
	if in.NormalBalance == "" {
		if in.AccountType == "liability" || in.AccountType == "equity" || in.AccountType == "revenue" {
			in.NormalBalance = "credit"
		} else {
			in.NormalBalance = "debit"
		}
	}
	if !in.IsActive {
		in.IsActive = true
	}
	if in.Code == "" || len(in.Code) > 32 || in.Name == "" || utf8.RuneCountInString(in.Name) > 160 || (in.Currency != "" && !validCompanyCurrency(in.Currency)) || !map[string]bool{"asset": true, "liability": true, "equity": true, "revenue": true, "expense": true}[in.AccountType] || !map[string]bool{"debit": true, "credit": true}[in.NormalBalance] {
		return CompanyAccountInput{}, ErrInvalidAccountingInput
	}
	for _, r := range in.Code {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '-' && r != '_' {
			return CompanyAccountInput{}, ErrInvalidAccountingInput
		}
	}
	return in, nil
}

func prepareFiscalPeriod(in FiscalPeriodInput) (FiscalPeriodInput, error) {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	in.StartDate = strings.TrimSpace(in.StartDate)
	in.EndDate = strings.TrimSpace(in.EndDate)
	start, startErr := time.Parse("2006-01-02", in.StartDate)
	end, endErr := time.Parse("2006-01-02", in.EndDate)
	if in.Code == "" || len(in.Code) > 32 || in.Name == "" || utf8.RuneCountInString(in.Name) > 160 || startErr != nil || endErr != nil || end.Before(start) {
		return FiscalPeriodInput{}, ErrInvalidAccountingInput
	}
	for _, r := range in.Code {
		if !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '-' && r != '_' {
			return FiscalPeriodInput{}, ErrInvalidAccountingInput
		}
	}
	return in, nil
}

func validCompanyCurrency(value string) bool {
	if len(value) != 3 {
		return false
	}
	for _, r := range value {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

const companyAccountColumns = `id, company_id, COALESCE(parent_account_id, ''), code, name, account_type, COALESCE(BTRIM(currency), ''), normal_balance, is_control_account, is_active, created_at`

func (s *PostgresStore) ensureCompany(ctx context.Context, companyID string) error {
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM holding_companies WHERE id=$1)`, companyID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) ListCompanyAccounts(ctx context.Context, companyID string) ([]CompanyAccount, error) {
	if err := s.ensureCompany(ctx, companyID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+companyAccountColumns+` FROM ledger_accounts WHERE company_id=$1 ORDER BY code, id`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]CompanyAccount, 0)
	for rows.Next() {
		var item CompanyAccount
		if err := rows.Scan(&item.ID, &item.CompanyID, &item.ParentAccountID, &item.Code, &item.Name, &item.AccountType, &item.Currency, &item.NormalBalance, &item.IsControlAccount, &item.IsActive, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresStore) CreateCompanyAccount(ctx context.Context, companyID string, raw CompanyAccountInput) (CompanyAccount, error) {
	in, err := prepareCompanyAccount(raw)
	if err != nil {
		return CompanyAccount{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return CompanyAccount{}, err
	}
	defer tx.Rollback(ctx)
	parentID := any(nil)
	if in.ParentAccountID != "" {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ledger_accounts WHERE id=$1 AND company_id=$2)`, in.ParentAccountID, companyID).Scan(&exists); err != nil {
			return CompanyAccount{}, err
		}
		if !exists {
			return CompanyAccount{}, ErrNotFound
		}
		parentID = in.ParentAccountID
	}
	var item CompanyAccount
	err = tx.QueryRow(ctx, `INSERT INTO ledger_accounts(id,scope,shared_scope,project_id,company_id,parent_account_id,code,name,account_type,currency,normal_balance,is_control_account,is_active) VALUES($1,'company','project',NULL,$2,$3,$4,$5,$6,NULLIF($7,''),$8,$9,$10) RETURNING `+companyAccountColumns,
		newAccountingID("acct_"), companyID, parentID, in.Code, in.Name, in.AccountType, in.Currency, in.NormalBalance, in.IsControlAccount, in.IsActive,
	).Scan(&item.ID, &item.CompanyID, &item.ParentAccountID, &item.Code, &item.Name, &item.AccountType, &item.Currency, &item.NormalBalance, &item.IsControlAccount, &item.IsActive, &item.CreatedAt)
	if err != nil {
		if isAccountingUnique(err) {
			return CompanyAccount{}, ErrAccountingConflict
		}
		if isAccountingForeignKey(err) {
			return CompanyAccount{}, ErrNotFound
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return CompanyAccount{}, ErrNotFound
		}
		return CompanyAccount{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CompanyAccount{}, err
	}
	return item, nil
}

func (s *PostgresStore) ListFiscalPeriods(ctx context.Context, companyID string) ([]FiscalPeriod, error) {
	if err := s.ensureCompany(ctx, companyID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, company_id, code, name, start_date::text, end_date::text, status, closed_at, created_at FROM accounting_fiscal_periods WHERE company_id=$1 ORDER BY start_date, code`, companyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]FiscalPeriod, 0)
	for rows.Next() {
		var item FiscalPeriod
		if err := rows.Scan(&item.ID, &item.CompanyID, &item.Code, &item.Name, &item.StartDate, &item.EndDate, &item.Status, &item.ClosedAt, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresStore) CreateFiscalPeriod(ctx context.Context, companyID string, raw FiscalPeriodInput) (FiscalPeriod, error) {
	in, err := prepareFiscalPeriod(raw)
	if err != nil {
		return FiscalPeriod{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return FiscalPeriod{}, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1)::bigint)`, "accounting-periods:"+companyID); err != nil {
		return FiscalPeriod{}, err
	}
	var overlaps bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM accounting_fiscal_periods WHERE company_id=$1 AND start_date <= $3::date AND end_date >= $2::date)`, companyID, in.StartDate, in.EndDate).Scan(&overlaps); err != nil {
		return FiscalPeriod{}, err
	}
	if overlaps {
		return FiscalPeriod{}, ErrAccountingConflict
	}
	var item FiscalPeriod
	err = tx.QueryRow(ctx, `INSERT INTO accounting_fiscal_periods(id,company_id,code,name,start_date,end_date) VALUES($1,$2,$3,$4,$5,$6) RETURNING id, company_id, code, name, start_date::text, end_date::text, status, closed_at, created_at`,
		newAccountingID("period_"), companyID, in.Code, in.Name, in.StartDate, in.EndDate,
	).Scan(&item.ID, &item.CompanyID, &item.Code, &item.Name, &item.StartDate, &item.EndDate, &item.Status, &item.ClosedAt, &item.CreatedAt)
	if err != nil {
		if isAccountingUnique(err) {
			return FiscalPeriod{}, ErrAccountingConflict
		}
		if isAccountingForeignKey(err) {
			return FiscalPeriod{}, ErrNotFound
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return FiscalPeriod{}, ErrNotFound
		}
		return FiscalPeriod{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return FiscalPeriod{}, err
	}
	return item, nil
}

func (s *MemoryStore) ListCompanyAccounts(_ context.Context, companyID string) ([]CompanyAccount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.hasCompany(companyID) {
		return nil, ErrNotFound
	}
	items := make([]CompanyAccount, 0)
	for _, item := range s.accounts {
		if item.CompanyID == companyID {
			items = append(items, item)
		}
	}
	return items, nil
}

func (s *MemoryStore) CreateCompanyAccount(_ context.Context, companyID string, raw CompanyAccountInput) (CompanyAccount, error) {
	in, err := prepareCompanyAccount(raw)
	if err != nil {
		return CompanyAccount{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasCompany(companyID) {
		return CompanyAccount{}, ErrNotFound
	}
	if in.ParentAccountID != "" {
		parentFound := false
		for _, item := range s.accounts {
			if item.ID == in.ParentAccountID && item.CompanyID == companyID {
				parentFound = true
				break
			}
		}
		if !parentFound {
			return CompanyAccount{}, ErrNotFound
		}
	}
	for _, item := range s.accounts {
		if item.CompanyID == companyID && item.Code == in.Code {
			return CompanyAccount{}, ErrAccountingConflict
		}
	}
	item := CompanyAccount{ID: newAccountingID("acct_"), CompanyID: companyID, ParentAccountID: in.ParentAccountID, Code: in.Code, Name: in.Name, AccountType: in.AccountType, Currency: in.Currency, NormalBalance: in.NormalBalance, IsControlAccount: in.IsControlAccount, IsActive: in.IsActive, CreatedAt: time.Now().UTC()}
	s.accounts = append(s.accounts, item)
	return item, nil
}

func (s *MemoryStore) ListFiscalPeriods(_ context.Context, companyID string) ([]FiscalPeriod, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.hasCompany(companyID) {
		return nil, ErrNotFound
	}
	items := make([]FiscalPeriod, 0)
	for _, item := range s.periods {
		if item.CompanyID == companyID {
			items = append(items, item)
		}
	}
	return items, nil
}

func (s *MemoryStore) CreateFiscalPeriod(_ context.Context, companyID string, raw FiscalPeriodInput) (FiscalPeriod, error) {
	in, err := prepareFiscalPeriod(raw)
	if err != nil {
		return FiscalPeriod{}, err
	}
	start, _ := time.Parse("2006-01-02", in.StartDate)
	end, _ := time.Parse("2006-01-02", in.EndDate)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasCompany(companyID) {
		return FiscalPeriod{}, ErrNotFound
	}
	for _, item := range s.periods {
		if item.CompanyID != companyID {
			continue
		}
		if item.Code == in.Code {
			return FiscalPeriod{}, ErrAccountingConflict
		}
		periodStart, _ := time.Parse("2006-01-02", item.StartDate)
		periodEnd, _ := time.Parse("2006-01-02", item.EndDate)
		if !start.After(periodEnd) && !end.Before(periodStart) {
			return FiscalPeriod{}, ErrAccountingConflict
		}
	}
	item := FiscalPeriod{ID: newAccountingID("period_"), CompanyID: companyID, Code: in.Code, Name: in.Name, StartDate: in.StartDate, EndDate: in.EndDate, Status: "open", CreatedAt: time.Now().UTC()}
	s.periods = append(s.periods, item)
	return item, nil
}

func (s *MemoryStore) hasCompany(id string) bool {
	for _, item := range s.companies {
		if item.ID == id {
			return true
		}
	}
	return false
}

func newAccountingID(prefix string) string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return prefix + time.Now().UTC().Format("20060102150405.000000000")
	}
	return prefix + hex.EncodeToString(raw[:])
}

func isAccountingUnique(err error) bool {
	var state interface{ SQLState() string }
	return errors.As(err, &state) && state.SQLState() == "23505"
}

func isAccountingForeignKey(err error) bool {
	var state interface{ SQLState() string }
	return errors.As(err, &state) && state.SQLState() == "23503"
}
