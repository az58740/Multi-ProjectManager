package holding

import (
	"context"
	"errors"
	"testing"
)

func TestCompanyAccountingRecordsStayCompanyScoped(t *testing.T) {
	store := NewMemoryStore()
	ctx := context.Background()
	parent, err := store.CreateCompany(ctx, CompanyInput{Code: "HOLD", Name: "Holding", BaseCurrency: "USD", IsParent: true})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateCompany(ctx, CompanyInput{Code: "EXPORT", Name: "Export", ParentCompanyID: parent.ID, BaseCurrency: "USD"})
	if err != nil {
		t.Fatal(err)
	}

	parentAccount, err := store.CreateCompanyAccount(ctx, parent.ID, CompanyAccountInput{Code: "1000", Name: "Cash", AccountType: "asset", Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	if parentAccount.NormalBalance != "debit" || !parentAccount.IsActive {
		t.Fatalf("account defaults not applied: %+v", parentAccount)
	}
	if _, err := store.CreateCompanyAccount(ctx, child.ID, CompanyAccountInput{Code: "1100", Name: "Invalid child", AccountType: "asset", Currency: "USD", ParentAccountID: parentAccount.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-company parent account accepted: %v", err)
	}
	if _, err := store.CreateCompanyAccount(ctx, parent.ID, CompanyAccountInput{Code: "1000", Name: "Duplicate", AccountType: "asset", Currency: "USD"}); !errors.Is(err, ErrAccountingConflict) {
		t.Fatalf("duplicate company account code accepted: %v", err)
	}
	childAccounts, err := store.ListCompanyAccounts(ctx, child.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(childAccounts) != 0 {
		t.Fatalf("account leaked across companies: %+v", childAccounts)
	}
}

func TestFiscalPeriodsRejectInvalidAndOverlappingRanges(t *testing.T) {
	store := NewMemoryStore()
	ctx := context.Background()
	company, err := store.CreateCompany(ctx, CompanyInput{Code: "CO1", Name: "Company", BaseCurrency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := store.CreateFiscalPeriod(ctx, company.ID, FiscalPeriodInput{Code: "FY26", Name: "Fiscal 2026", StartDate: "2026-01-01", EndDate: "2026-12-31"})
	if err != nil {
		t.Fatal(err)
	}
	if first.Status != "open" {
		t.Fatalf("new fiscal period is not open: %+v", first)
	}
	if _, err := store.CreateFiscalPeriod(ctx, company.ID, FiscalPeriodInput{Code: "FY26-2", Name: "Overlap", StartDate: "2026-12-31", EndDate: "2027-12-30"}); !errors.Is(err, ErrAccountingConflict) {
		t.Fatalf("overlapping date range accepted: %v", err)
	}
	if _, err := store.CreateFiscalPeriod(ctx, company.ID, FiscalPeriodInput{Code: "BAD", Name: "Invalid", StartDate: "2026-02-30", EndDate: "2026-12-31"}); !errors.Is(err, ErrInvalidAccountingInput) {
		t.Fatalf("invalid calendar date accepted: %v", err)
	}
	periods, err := store.ListFiscalPeriods(ctx, company.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(periods) != 1 || periods[0].ID != first.ID {
		t.Fatalf("unexpected fiscal period list: %+v", periods)
	}
}
