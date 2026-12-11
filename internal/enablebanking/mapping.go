package enablebanking

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

// ExternalIDPrefix prefixes the external ids of the bank transactions
const ExternalIDPrefix = "eb:"

// MappedTransaction is a booked bank transaction ready to be stored as a cash movement
type MappedTransaction struct {
	ExternalID string
	Date       time.Time
	Credit     bool            // true: money in (deposit), false: money out (withdrawal)
	Amount     decimal.Decimal // always positive
	Currency   string
	Notes      string
	// Details of the bank (stored apart from the notes, used by the classification)
	CounterpartyName     string
	CounterpartyIBAN     string
	BankTxCode           string // code and sub code joined by "-" (e.g. "PMNT-RCDT-ESCT")
	BankTxDescription    string
	MerchantCategoryCode string
	Remittance           string
}

// parseDay parses the first valid YYYY-MM-DD (or RFC 3339) date
func parseDay(values ...string) (time.Time, bool) {
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if d, err := time.Parse(time.DateOnly, v); err == nil {
			return d.UTC(), true
		}
		if d, err := time.Parse(time.RFC3339, v); err == nil {
			return d.UTC(), true
		}
	}
	return time.Time{}, false
}

// contentHash identifies a transaction without reference (stable across synchronizations)
func contentHash(t Transaction, day time.Time, amount decimal.Decimal) string {
	h := sha256.New()
	h.Write([]byte(day.Format(time.DateOnly)))
	h.Write([]byte{0})
	h.Write([]byte(amount.String()))
	h.Write([]byte{0})
	h.Write([]byte(strings.ToUpper(t.TransactionAmount.Currency)))
	h.Write([]byte{0})
	h.Write([]byte(strings.ToUpper(t.CreditDebitIndicator)))
	h.Write([]byte{0})
	h.Write([]byte(strings.Join(t.RemittanceInformation, "|")))
	return hex.EncodeToString(h.Sum(nil))[:40]
}

// MapTransactions maps the booked transactions of an account; pending and invalid ones are skipped.
// The external id is the entry reference, else the transaction id, else a content hash (with an occurrence
// counter for identical transactions of the same day), never the account uid (it may change after a
// renewal), so that a synchronization never duplicates a transaction.
func MapTransactions(txs []Transaction) []MappedTransaction {
	out := make([]MappedTransaction, 0, len(txs))
	occurrences := map[string]int{}
	for _, t := range txs {
		if s := strings.ToUpper(t.Status); s != "" && s != "BOOK" {
			continue
		}
		day, ok := parseDay(t.BookingDate, t.ValueDate, t.TransactionDate)
		if !ok {
			continue
		}
		amount, err := decimal.NewFromString(strings.TrimSpace(t.TransactionAmount.Amount))
		if err != nil || amount.IsZero() {
			continue
		}
		credit := strings.EqualFold(t.CreditDebitIndicator, "CRDT")
		if t.CreditDebitIndicator == "" {
			credit = amount.IsPositive()
		}
		amount = amount.Abs()
		currency := strings.ToUpper(strings.TrimSpace(t.TransactionAmount.Currency))
		if currency == "" {
			continue
		}

		var id string
		switch {
		case strings.TrimSpace(t.EntryReference) != "":
			id = "ref:" + strings.TrimSpace(t.EntryReference)
		case strings.TrimSpace(t.TransactionID) != "":
			id = "tx:" + strings.TrimSpace(t.TransactionID)
		default:
			hash := contentHash(t, day, amount)
			occurrences[hash]++
			id = "h:" + hash
			if n := occurrences[hash]; n > 1 {
				id += "#" + strconv.Itoa(n)
			}
		}
		externalID := ExternalIDPrefix + id

		out = append(out, MappedTransaction{
			ExternalID: truncate(externalID, 200),
			Date:       day,
			Credit:     credit,
			Amount:     amount,
			Currency:   currency,
			Notes:      truncate(notes(t, credit), 500),

			CounterpartyName:     truncate(counterpartyName(t, credit), 200),
			CounterpartyIBAN:     truncate(counterpartyIBAN(t, credit), 64),
			BankTxCode:           truncate(bankTxCode(t), 64),
			BankTxDescription:    truncate(bankTxDescription(t), 200),
			MerchantCategoryCode: truncate(strings.TrimSpace(t.MerchantCategoryCode), 8),
			Remittance:           truncate(remittance(t), 500),
		})
	}
	return out
}

// notes builds the readable label of a transaction (counterparty and remittance information, without repetition)
func notes(t Transaction, credit bool) string {
	var parts []string
	seen := map[string]bool{}
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" && !seen[strings.ToLower(s)] {
			seen[strings.ToLower(s)] = true
			parts = append(parts, s)
		}
	}
	add(counterpartyName(t, credit))
	for _, r := range t.RemittanceInformation {
		add(r)
	}
	return strings.Join(parts, " - ")
}

// counterpartyName is the debtor of a credit, the creditor of a debit
func counterpartyName(t Transaction, credit bool) string {
	party := t.Creditor
	if credit {
		party = t.Debtor
	}
	if party == nil {
		return ""
	}
	return strings.TrimSpace(party.Name)
}

// counterpartyIBAN is the account of the debtor of a credit, of the creditor of a debit
func counterpartyIBAN(t Transaction, credit bool) string {
	account := t.CreditorAccount
	if credit {
		account = t.DebtorAccount
	}
	if account == nil {
		return ""
	}
	return strings.ToUpper(strings.Join(strings.Fields(account.IBAN), ""))
}

func bankTxCode(t Transaction) string {
	if t.BankTransactionCode == nil {
		return ""
	}
	var parts []string
	for _, p := range []string{t.BankTransactionCode.Code, t.BankTransactionCode.SubCode} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, "-")
}

func bankTxDescription(t Transaction) string {
	if t.BankTransactionCode == nil {
		return ""
	}
	return strings.TrimSpace(t.BankTransactionCode.Description)
}

// remittance is the raw remittance information (lines joined) and the note of the bank
func remittance(t Transaction) string {
	var parts []string
	for _, r := range append(append([]string{}, t.RemittanceInformation...), t.Note) {
		if r = strings.TrimSpace(r); r != "" {
			parts = append(parts, r)
		}
	}
	return strings.Join(parts, " | ")
}

// BookedBalance picks the most relevant balance (closing booked, else interim available, else the first one)
func BookedBalance(balances []Balance) (decimal.Decimal, string, time.Time, bool) {
	preferred := []string{"CLBD", "ITBD", "ITAV", "CLAV", "XPCD"}
	for _, kind := range preferred {
		for _, b := range balances {
			if strings.EqualFold(b.BalanceType, kind) {
				if v, err := decimal.NewFromString(b.BalanceAmount.Amount); err == nil {
					d, _ := parseDay(b.ReferenceDate)
					return v, strings.ToUpper(b.BalanceAmount.Currency), d, true
				}
			}
		}
	}
	for _, b := range balances {
		if v, err := decimal.NewFromString(b.BalanceAmount.Amount); err == nil {
			d, _ := parseDay(b.ReferenceDate)
			return v, strings.ToUpper(b.BalanceAmount.Currency), d, true
		}
	}
	return decimal.Zero, "", time.Time{}, false
}

func truncate(s string, max int) string {
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
