package enablebanking

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMapTransactions(t *testing.T) {
	txs := []Transaction{
		{EntryReference: "E1", TransactionAmount: AmountType{"EUR", "12.30"}, CreditDebitIndicator: "DBIT", Status: "BOOK",
			BookingDate: "2024-03-01", Creditor: &Party{Name: "Bakery"}, RemittanceInformation: []string{"CB 01/03"}},
		{TransactionID: "T2", TransactionAmount: AmountType{"eur", "1000"}, CreditDebitIndicator: "CRDT", Status: "BOOK",
			ValueDate: "2024-03-02", Debtor: &Party{Name: "Employer"}},
		{TransactionAmount: AmountType{"EUR", "3.50"}, CreditDebitIndicator: "DBIT", BookingDate: "2024-03-03",
			RemittanceInformation: []string{"Coffee"}},
		{TransactionAmount: AmountType{"EUR", "3.50"}, CreditDebitIndicator: "DBIT", BookingDate: "2024-03-03",
			RemittanceInformation: []string{"Coffee"}},
		{EntryReference: "P", TransactionAmount: AmountType{"EUR", "5"}, CreditDebitIndicator: "DBIT", Status: "PDNG", BookingDate: "2024-03-04"},
		{EntryReference: "Z", TransactionAmount: AmountType{"EUR", "0"}, CreditDebitIndicator: "DBIT", BookingDate: "2024-03-04"},
		{EntryReference: "NoDate", TransactionAmount: AmountType{"EUR", "1"}},
	}
	mapped := MapTransactions(txs)
	require.Len(t, mapped, 4, "pending, zero and undated transactions are skipped")

	assert.Equal(t, "eb:ref:E1", mapped[0].ExternalID)
	assert.False(t, mapped[0].Credit)
	assert.True(t, mapped[0].Amount.Equal(decimal.RequireFromString("12.30")))
	assert.Equal(t, time.Date(2024, 3, 1, 0, 0, 0, 0, time.UTC), mapped[0].Date)
	assert.Equal(t, "Bakery - CB 01/03", mapped[0].Notes)

	assert.Equal(t, "eb:tx:T2", mapped[1].ExternalID)
	assert.True(t, mapped[1].Credit)
	assert.Equal(t, "EUR", mapped[1].Currency)
	assert.Equal(t, "Employer", mapped[1].Notes)

	// identical transactions without reference get distinct, stable ids
	assert.NotEqual(t, mapped[2].ExternalID, mapped[3].ExternalID)
	assert.Equal(t, mapped[2].ExternalID+"#2", mapped[3].ExternalID)

	// a second synchronization (overlap) produces the same ids: the storage deduplicates them
	again := MapTransactions(txs)
	for i := range mapped {
		assert.Equal(t, mapped[i].ExternalID, again[i].ExternalID)
	}
}

func TestMapTransactions_SignedAmountWithoutIndicator(t *testing.T) {
	mapped := MapTransactions([]Transaction{{EntryReference: "x", TransactionAmount: AmountType{"EUR", "-4.20"}, BookingDate: "2024-01-01"}})
	require.Len(t, mapped, 1)
	assert.False(t, mapped[0].Credit)
	assert.True(t, mapped[0].Amount.Equal(decimal.RequireFromString("4.20")))
}

func TestBookedBalance(t *testing.T) {
	amount, currency, day, ok := BookedBalance([]Balance{
		{BalanceType: "ITAV", BalanceAmount: AmountType{"EUR", "90"}},
		{BalanceType: "CLBD", BalanceAmount: AmountType{"eur", "100.5"}, ReferenceDate: "2024-03-05"},
	})
	require.True(t, ok)
	assert.True(t, amount.Equal(decimal.RequireFromString("100.5")))
	assert.Equal(t, "EUR", currency)
	assert.Equal(t, 5, day.Day())

	_, _, _, ok = BookedBalance(nil)
	assert.False(t, ok)
}

func TestMapTransactions_BankDetails(t *testing.T) {
	mapped := MapTransactions([]Transaction{{
		EntryReference: "r1", TransactionAmount: AmountType{"EUR", "12.50"}, CreditDebitIndicator: "DBIT",
		BookingDate: "2024-02-01", RemittanceInformation: []string{"Shop", "Card 1234"}, Note: "note",
		Creditor: &Party{Name: "Shop"}, CreditorAccount: &AccountIdentification{IBAN: "fr76 1234"},
		Debtor: &Party{Name: "Me"}, DebtorAccount: &AccountIdentification{IBAN: "FR00"},
		BankTransactionCode:  &BankTransactionCode{Code: "PMNT", SubCode: "CCRD-POSD", Description: "Card payment"},
		MerchantCategoryCode: "5411",
	}})
	if assert.Len(t, mapped, 1) {
		m := mapped[0]
		assert.Equal(t, "Shop", m.CounterpartyName)
		assert.Equal(t, "FR761234", m.CounterpartyIBAN)
		assert.Equal(t, "PMNT-CCRD-POSD", m.BankTxCode)
		assert.Equal(t, "Card payment", m.BankTxDescription)
		assert.Equal(t, "5411", m.MerchantCategoryCode)
		assert.Equal(t, "Shop | Card 1234 | note", m.Remittance)
		assert.Equal(t, "Shop - Card 1234", m.Notes, "the counterparty is not repeated")
	}
}
