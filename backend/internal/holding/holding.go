package holding

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/az58740/multi-project-manager/backend/internal/dbconfig"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrInvalidInput = errors.New("invalid company input")
	ErrConflict     = errors.New("company code already exists")
	ErrNotFound     = errors.New("company not found")
)

type Company struct {
	ID                   string    `json:"id"`
	Code                 string    `json:"code"`
	Name                 string    `json:"name"`
	ParentCompanyID      string    `json:"parentCompanyId,omitempty"`
	CountryCode          string    `json:"countryCode"`
	BaseCurrency         string    `json:"baseCurrency"`
	FiscalYearStartMonth int      `json:"fiscalYearStartMonth"`
	IsParent             bool      `json:"isParent"`
	IsActive             bool      `json:"isActive"`
	CreatedAt            time.Time `json:"createdAt"`
}

type CompanyInput struct {
	Code                 string `json:"code"`
	Name                 string `json:"name"`
	ParentCompanyID      string `json:"parentCompanyId"`
	CountryCode          string `json:"countryCode"`
	BaseCurrency         string `json:"baseCurrency"`
	FiscalYearStartMonth int    `json:"fiscalYearStartMonth"`
	IsParent             bool   `json:"isParent"`
	IsActive             bool   `json:"isActive"`
}

type Store interface {
	ListCompanies(context.Context) ([]Company, error)
	CreateCompany(context.Context, CompanyInput) (Company, error)
	ListCompanyAccounts(context.Context, string) ([]CompanyAccount, error)
	CreateCompanyAccount(context.Context, string, CompanyAccountInput) (CompanyAccount, error)
	ListFiscalPeriods(context.Context, string) ([]FiscalPeriod, error)
	CreateFiscalPeriod(context.Context, string, FiscalPeriodInput) (FiscalPeriod, error)
}

func prepareInput(in CompanyInput) (CompanyInput, error) {
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	in.ParentCompanyID = strings.TrimSpace(in.ParentCompanyID)
	if !in.IsActive {
		in.IsActive = true
	}
	in.CountryCode = strings.ToUpper(strings.TrimSpace(in.CountryCode))
	in.BaseCurrency = strings.ToUpper(strings.TrimSpace(in.BaseCurrency))
	if in.FiscalYearStartMonth == 0 {
		in.FiscalYearStartMonth = 1
	}
	if len(in.Code) < 2 || len(in.Code) > 32 || in.Name == "" || utf8.RuneCountInString(in.Name) > 160 || len(in.BaseCurrency) != 3 || in.FiscalYearStartMonth < 1 || in.FiscalYearStartMonth > 12 {
		return CompanyInput{}, ErrInvalidInput
	}
	for _, char := range in.Code {
		if !(char >= 'A' && char <= 'Z') && !(char >= '0' && char <= '9') && char != '-' && char != '_' {
			return CompanyInput{}, ErrInvalidInput
		}
	}
	if in.CountryCode != "" && len(in.CountryCode) != 2 {
		return CompanyInput{}, ErrInvalidInput
	}
	for _, char := range in.BaseCurrency {
		if char < 'A' || char > 'Z' {
			return CompanyInput{}, ErrInvalidInput
		}
	}
	return in, nil
}

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(ctx context.Context, databaseURL string) (*PostgresStore, error) {
	cfg, err := dbconfig.ParsePoolConfig(databaseURL)
	if err != nil { return nil, err }
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil { return nil, err }
	if err = pool.Ping(ctx); err != nil { pool.Close(); return nil, err }
	return &PostgresStore{pool: pool}, nil
}

func (s *PostgresStore) Close() { s.pool.Close() }

const companyColumns = `id, code, name, COALESCE(parent_company_id, ''), BTRIM(country_code), base_currency, fiscal_year_start_month, is_parent, is_active, created_at`

func (s *PostgresStore) ListCompanies(ctx context.Context) ([]Company, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+companyColumns+` FROM holding_companies ORDER BY is_parent DESC, code`)
	if err != nil { return nil, err }
	defer rows.Close()
	items := make([]Company, 0)
	for rows.Next() {
		var item Company
		if err := rows.Scan(&item.ID, &item.Code, &item.Name, &item.ParentCompanyID, &item.CountryCode, &item.BaseCurrency, &item.FiscalYearStartMonth, &item.IsParent, &item.IsActive, &item.CreatedAt); err != nil { return nil, err }
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresStore) CreateCompany(ctx context.Context, raw CompanyInput) (Company, error) {
	in, err := prepareInput(raw)
	if err != nil { return Company{}, err }
	parentID := any(nil)
	if in.ParentCompanyID != "" { parentID = in.ParentCompanyID }
	var item Company
	err = s.pool.QueryRow(ctx, `INSERT INTO holding_companies(id,code,name,parent_company_id,country_code,base_currency,fiscal_year_start_month,is_parent,is_active) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) RETURNING `+companyColumns,
		newCompanyID(), in.Code, in.Name, parentID, in.CountryCode, in.BaseCurrency, in.FiscalYearStartMonth, in.IsParent, in.IsActive,
	).Scan(&item.ID, &item.Code, &item.Name, &item.ParentCompanyID, &item.CountryCode, &item.BaseCurrency, &item.FiscalYearStartMonth, &item.IsParent, &item.IsActive, &item.CreatedAt)
	if err != nil {
		var state interface{ SQLState() string }
			if errors.As(err, &state) && state.SQLState() == "23505" { return Company{}, ErrConflict }
			if isAccountingForeignKey(err) { return Company{}, ErrNotFound }
			if errors.Is(err, pgx.ErrNoRows) { return Company{}, ErrNotFound }

		return Company{}, err
	}
	return item, nil
}

func newCompanyID() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "co_" + time.Now().UTC().Format("20060102150405.000000000")
	}
	return "co_" + hex.EncodeToString(raw[:])
}

type MemoryStore struct {
	mu sync.RWMutex
	companies []Company
	accounts []CompanyAccount
	periods []FiscalPeriod
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

func (s *MemoryStore) ListCompanies(context.Context) ([]Company, error) {
	s.mu.RLock(); defer s.mu.RUnlock()
	return append([]Company(nil), s.companies...), nil
}

func (s *MemoryStore) CreateCompany(_ context.Context, raw CompanyInput) (Company, error) {
	in, err := prepareInput(raw)
	if err != nil { return Company{}, err }
	s.mu.Lock(); defer s.mu.Unlock()
	for _, existing := range s.companies { if existing.Code == in.Code { return Company{}, ErrConflict } }
	if in.ParentCompanyID != "" {
		found := false
		for _, existing := range s.companies { if existing.ID == in.ParentCompanyID { found = true; break } }
		if !found { return Company{}, ErrNotFound }
	}
	item := Company{ID: newCompanyID(), Code: in.Code, Name: in.Name, ParentCompanyID: in.ParentCompanyID, CountryCode: in.CountryCode, BaseCurrency: in.BaseCurrency, FiscalYearStartMonth: in.FiscalYearStartMonth, IsParent: in.IsParent, IsActive: in.IsActive, CreatedAt: time.Now().UTC()}
	s.companies = append(s.companies, item)
	return item, nil
}
