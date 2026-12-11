package bankclass

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
)

func TestClassify(t *testing.T) {
	tests := []struct {
		name string
		in   Input
		want models.TransactionType
	}{
		{"interest code", Input{Credit: true, Code: "ACMT-MCOP-INTR"}, models.INTEREST},
		{"interest code sub_code", Input{Credit: true, Code: "PMNT/INTR"}, models.INTEREST},
		{"fee code", Input{Credit: false, Code: "ACMT-MDOP-CHRG"}, models.FEE},
		{"fees code", Input{Credit: false, Code: "PMNT-CCRD-FEES"}, models.FEE},
		{"accented french interest", Input{Credit: true, Remittance: "Intérêts créditeurs 2025"}, models.INTEREST},
		{"plain french interest", Input{Credit: true, Remittance: "INTERETS LIVRET A"}, models.INTEREST},
		{"english interest", Input{Credit: true, Remittance: "Monthly interest"}, models.INTEREST},
		{"remuneration", Input{Credit: true, Remittance: "Rémunération du compte"}, models.INTEREST},
		{"debit interest is a fee", Input{Credit: false, Remittance: "Intérêts débiteurs"}, models.FEE},
		{"frais", Input{Credit: false, Remittance: "FRAIS TENUE DE COMPTE"}, models.FEE},
		{"commission", Input{Credit: false, Remittance: "Commission d'intervention"}, models.FEE},
		{"cotisation", Input{Credit: false, Description: "Cotisation carte"}, models.FEE},
		{"fee", Input{Credit: false, Remittance: "Card fee"}, models.FEE},
		{"word boundary", Input{Credit: false, Remittance: "Coffee shop"}, models.WITHDRAWAL},
		{"fee refund stays a deposit", Input{Credit: true, Remittance: "Remboursement frais"}, models.DEPOSIT},
		{"plain deposit", Input{Credit: true, Counterparty: "Employer", Remittance: "Salary"}, models.DEPOSIT},
		{"plain withdrawal", Input{Credit: false, Counterparty: "Supermarket", MCC: "5411"}, models.WITHDRAWAL},
		{"keywords when the code is neutral", Input{Credit: true, Code: "PMNT-RCDT-ESCT", Remittance: "interest"}, models.INTEREST},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Classify(tt.in))
		})
	}
}

func day(d int) time.Time { return time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC) }

func id(n byte) uuid.UUID { return uuid.UUID{n} }

func TestMatchTransfers(t *testing.T) {
	a, b, c := id(100), id(101), id(102)
	amt := decimal.RequireFromString("250")
	items := []Item{
		{ID: id(1), AccountID: a, Date: day(1), Amount: amt, Currency: "EUR", Type: models.WITHDRAWAL},
		{ID: id(2), AccountID: b, Date: day(3), Amount: amt, Currency: "EUR", Type: models.DEPOSIT, Credit: true},
		// too far
		{ID: id(3), AccountID: a, Date: day(10), Amount: amt, Currency: "EUR", Type: models.WITHDRAWAL},
		{ID: id(4), AccountID: b, Date: day(14), Amount: amt, Currency: "EUR", Type: models.DEPOSIT, Credit: true},
		// same account: not a transfer
		{ID: id(5), AccountID: c, Date: day(20), Amount: amt, Currency: "EUR", Type: models.WITHDRAWAL},
		{ID: id(6), AccountID: c, Date: day(20), Amount: amt, Currency: "EUR", Type: models.DEPOSIT, Credit: true},
		// other currency
		{ID: id(7), AccountID: a, Date: day(25), Amount: amt, Currency: "USD", Type: models.WITHDRAWAL},
		{ID: id(8), AccountID: b, Date: day(25), Amount: amt, Currency: "EUR", Type: models.DEPOSIT, Credit: true},
		// interest is never a transfer
		{ID: id(9), AccountID: b, Date: day(1), Amount: amt, Currency: "EUR", Type: models.INTEREST, Credit: true},
	}
	got := MatchTransfers(items, nil)
	assert.Equal(t, Result{Type: models.TransferOut, PairedID: uuid.NullUUID{UUID: id(2), Valid: true}}, got[id(1)])
	assert.Equal(t, Result{Type: models.TransferIn, PairedID: uuid.NullUUID{UUID: id(1), Valid: true}}, got[id(2)])
	for _, n := range []byte{3, 5, 7} {
		assert.Equal(t, models.WITHDRAWAL, got[id(n)].Type, n)
	}
	for _, n := range []byte{4, 6, 8} {
		assert.Equal(t, models.DEPOSIT, got[id(n)].Type, n)
	}
	assert.Equal(t, models.INTEREST, got[id(9)].Type)

	// idempotent
	assert.Equal(t, got, MatchTransfers(items, nil))
}

func TestMatchTransfers_PrefersClosestAndIBAN(t *testing.T) {
	a, b, c := id(100), id(101), id(102)
	amt := decimal.RequireFromString("40")
	items := []Item{
		{ID: id(1), AccountID: a, Date: day(5), Amount: amt, Currency: "EUR", Type: models.WITHDRAWAL, CounterpartyIBAN: "fr76 0000 c"},
		{ID: id(2), AccountID: b, Date: day(5), Amount: amt, Currency: "EUR", Type: models.DEPOSIT, Credit: true},
		{ID: id(3), AccountID: c, Date: day(7), Amount: amt, Currency: "EUR", Type: models.DEPOSIT, Credit: true},
	}
	got := MatchTransfers(items, map[string]uuid.UUID{"FR760000C": c})
	assert.Equal(t, id(3), got[id(1)].PairedID.UUID, "the IBAN of the other account wins")
	assert.Equal(t, models.DEPOSIT, got[id(2)].Type)

	// closest date without IBAN
	got = MatchTransfers([]Item{items[0], items[1], items[2]}, nil)
	assert.Equal(t, id(2), got[id(1)].PairedID.UUID)
}

func TestMatchTransfers_UnpairedByIBAN(t *testing.T) {
	a, savings := id(100), id(101)
	items := []Item{
		{ID: id(1), AccountID: a, Date: day(5), Amount: decimal.NewFromInt(10), Currency: "EUR", Type: models.WITHDRAWAL, CounterpartyIBAN: "FR11"},
		{ID: id(2), AccountID: a, Date: day(6), Amount: decimal.NewFromInt(10), Currency: "EUR", Type: models.WITHDRAWAL, CounterpartyIBAN: "DE99"},
	}
	got := MatchTransfers(items, map[string]uuid.UUID{"FR11": savings})
	assert.Equal(t, Result{Type: models.TransferOut}, got[id(1)])
	assert.Equal(t, Result{Type: models.WITHDRAWAL}, got[id(2)])
}
