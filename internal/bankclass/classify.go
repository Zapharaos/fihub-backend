// Package bankclass classifies the bank transactions (interest, fees, internal transfers, deposits and withdrawals).
// Every function is pure: the repository loads the transactions, calls the classifier and stores the result.
package bankclass

import (
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// TransferWindow is the maximum distance between the two legs of an internal transfer
const TransferWindow = 3 * 24 * time.Hour

// Input holds what the classifier reads from a bank transaction
type Input struct {
	Credit       bool
	Code         string // bank transaction code (ISO 20022 domain-family-subfamily or proprietary)
	Description  string // description of the bank transaction code
	MCC          string // merchant category code
	Counterparty string
	Remittance   string
}

// ISO 20022 sub-families (and proprietary codes) of the interest and of the charges
var (
	interestCodes = map[string]bool{"INTR": true, "INTE": true}
	feeCodes      = map[string]bool{"CHRG": true, "FEES": true, "COMM": true, "COMI": true, "COME": true}
)

// keywords (lower case, without accents), matched as whole words
var (
	interestWords = []string{"interet", "interets", "interest", "interests", "remuneration"}
	feeWords      = []string{"frais", "commission", "commissions", "cotisation", "cotisations", "fee", "fees", "agios"}
)

// Classify returns the type of a bank transaction: INTEREST (interest received), FEE (fees, charges, debit
// interest), else DEPOSIT (money in) or WITHDRAWAL (money out). The bank transaction code wins over the keywords.
func Classify(in Input) models.TransactionType {
	interest, fee := false, false
	for _, token := range splitCode(in.Code) {
		interest = interest || interestCodes[token]
		fee = fee || feeCodes[token]
	}
	if !interest && !fee {
		words := wordSet(in.Description + " " + in.Remittance + " " + in.Counterparty)
		interest = containsAny(words, interestWords)
		fee = containsAny(words, feeWords)
	}
	switch {
	case interest && in.Credit:
		return models.INTEREST
	case (fee || interest) && !in.Credit:
		// debit interest (agios) is a cost of the account
		return models.FEE
	case in.Credit:
		return models.DEPOSIT
	default:
		return models.WITHDRAWAL
	}
}

// splitCode splits a bank transaction code into its upper case parts ("PMNT-RCDT-ESCT" -> PMNT, RCDT, ESCT)
func splitCode(code string) []string {
	return strings.FieldsFunc(strings.ToUpper(code), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

// wordSet returns the words of a text, lower case and without accents
func wordSet(text string) map[string]bool {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	plain, _, err := transform.String(t, strings.ToLower(text))
	if err != nil {
		plain = strings.ToLower(text)
	}
	words := map[string]bool{}
	for _, w := range strings.FieldsFunc(plain, func(r rune) bool { return !unicode.IsLetter(r) }) {
		words[w] = true
	}
	return words
}

func containsAny(words map[string]bool, list []string) bool {
	for _, w := range list {
		if words[w] {
			return true
		}
	}
	return false
}

// NormalizeIBAN removes the spaces and upper-cases an IBAN
func NormalizeIBAN(iban string) string {
	return strings.ToUpper(strings.Join(strings.Fields(iban), ""))
}

// Item is a bank transaction considered by the transfer matching
type Item struct {
	ID               uuid.UUID
	AccountID        uuid.UUID
	Date             time.Time
	Credit           bool
	Amount           decimal.Decimal // positive
	Currency         string
	CounterpartyIBAN string
	// Type is the type given by Classify (only DEPOSIT and WITHDRAWAL can be transfers)
	Type models.TransactionType
}

// Result is the final classification of a transaction
type Result struct {
	Type     models.TransactionType
	PairedID uuid.NullUUID
}

// MatchTransfers detects the internal transfers between the accounts of a user and returns the classification of
// every item. Two legs match when one is a withdrawal and the other a deposit of the same amount and currency, on
// two different accounts, at most TransferWindow apart (the closest dates win, then a counterparty IBAN pointing at
// the other account). A leg without its counterpart whose counterparty IBAN is one of the user's accounts
// (accountIBANs: normalized IBAN -> account) is an unpaired transfer. The result is deterministic.
func MatchTransfers(items []Item, accountIBANs map[string]uuid.UUID) map[uuid.UUID]Result {
	results := make(map[uuid.UUID]Result, len(items))
	var outs, ins []Item
	for _, it := range items {
		results[it.ID] = Result{Type: it.Type}
		switch it.Type {
		case models.WITHDRAWAL:
			outs = append(outs, it)
		case models.DEPOSIT:
			ins = append(ins, it)
		}
	}
	byDate := func(list []Item) {
		sort.Slice(list, func(i, j int) bool {
			if !list[i].Date.Equal(list[j].Date) {
				return list[i].Date.Before(list[j].Date)
			}
			return list[i].ID.String() < list[j].ID.String()
		})
	}
	byDate(outs)
	byDate(ins)

	accountIBAN := map[uuid.UUID]string{}
	for iban, account := range accountIBANs {
		accountIBAN[account] = iban
	}
	pointsTo := func(it Item, account uuid.UUID) bool {
		iban := NormalizeIBAN(it.CounterpartyIBAN)
		return iban != "" && accountIBAN[account] == iban
	}

	used := map[uuid.UUID]bool{}
	for _, out := range outs {
		best := -1
		var bestGap time.Duration
		bestHint := false
		for i, in := range ins {
			if used[in.ID] || in.AccountID == out.AccountID || in.Currency != out.Currency || !in.Amount.Equal(out.Amount) {
				continue
			}
			gap := in.Date.Sub(out.Date)
			if gap < 0 {
				gap = -gap
			}
			if gap > TransferWindow {
				continue
			}
			hint := pointsTo(out, in.AccountID) || pointsTo(in, out.AccountID)
			if best < 0 || (hint && !bestHint) || (hint == bestHint && gap < bestGap) {
				best, bestGap, bestHint = i, gap, hint
			}
		}
		if best < 0 {
			continue
		}
		in := ins[best]
		used[in.ID], used[out.ID] = true, true
		results[out.ID] = Result{Type: models.TransferOut, PairedID: uuid.NullUUID{UUID: in.ID, Valid: true}}
		results[in.ID] = Result{Type: models.TransferIn, PairedID: uuid.NullUUID{UUID: out.ID, Valid: true}}
	}

	// unpaired legs towards / from another account of the user
	for _, list := range [][]Item{outs, ins} {
		for _, it := range list {
			if used[it.ID] {
				continue
			}
			if account, ok := accountIBANs[NormalizeIBAN(it.CounterpartyIBAN)]; ok && it.CounterpartyIBAN != "" && account != it.AccountID {
				typ := models.TransferIn
				if it.Type == models.WITHDRAWAL {
					typ = models.TransferOut
				}
				results[it.ID] = Result{Type: typ}
			}
		}
	}
	return results
}
