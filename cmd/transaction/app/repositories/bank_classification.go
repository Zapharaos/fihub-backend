package repositories

import (
	"time"

	"github.com/Zapharaos/fihub-backend/internal/bankclass"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// bankClassRow is a bank transaction loaded for its classification
type bankClassRow struct {
	ID               uuid.UUID              `db:"id"`
	AccountID        uuid.UUID              `db:"account_id"`
	Date             time.Time              `db:"date"`
	Type             models.TransactionType `db:"transaction_type"`
	Price            decimal.Decimal        `db:"price"`
	Currency         string                 `db:"currency"`
	CreditDebit      *string                `db:"credit_debit"`
	CounterpartyName *string                `db:"counterparty_name"`
	CounterpartyIBAN *string                `db:"counterparty_iban"`
	Code             *string                `db:"bank_tx_code"`
	Description      *string                `db:"bank_tx_description"`
	MCC              *string                `db:"merchant_category_code"`
	Remittance       *string                `db:"remittance_info"`
	Notes            *string                `db:"notes"`
	PairedID         uuid.NullUUID          `db:"paired_transaction_id"`
}

func str(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// bankTransactionsWhere selects the bank transactions (Enable Banking) of a user, classified automatically
const bankTransactionsWhere = `FROM transactions t JOIN accounts ac ON ac.id = t.account_id
	WHERE t.user_id = $1 AND ac.type = 'bank' AND t.source = 'api' AND t.type_source = 'auto'`

// ReclassifyBankTransactions implements BankRepository: the whole history of the user is recomputed (idempotent),
// only the changed rows are written, in a single SQL transaction
func (r *PostgresBankRepository) ReclassifyBankTransactions(userID uuid.UUID) (int, error) {
	tx, err := r.conn.Beginx()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var rows []bankClassRow
	if err = tx.Select(&rows, `SELECT t.id, t.account_id, t.date, t.transaction_type, t.price, t.currency, t.credit_debit,
			t.counterparty_name, t.counterparty_iban, t.bank_tx_code, t.bank_tx_description, t.merchant_category_code,
			t.remittance_info, t.notes, t.paired_transaction_id `+bankTransactionsWhere+` ORDER BY t.date, t.id
		FOR UPDATE OF t`, userID); err != nil {
		return 0, err
	}
	var ibans []struct {
		ID   uuid.UUID `db:"id"`
		IBAN string    `db:"iban"`
	}
	if err = tx.Select(&ibans, `SELECT id, iban FROM accounts WHERE user_id = $1 AND iban IS NOT NULL AND iban <> ''`,
		userID); err != nil {
		return 0, err
	}
	accountIBANs := map[string]uuid.UUID{}
	for _, a := range ibans {
		accountIBANs[bankclass.NormalizeIBAN(a.IBAN)] = a.ID
	}

	items := make([]bankclass.Item, 0, len(rows))
	for _, row := range rows {
		credit := str(row.CreditDebit) == "CRDT"
		if row.CreditDebit == nil {
			credit = row.Type == models.DEPOSIT || row.Type == models.INTEREST || row.Type == models.TransferIn
		}
		remittance := str(row.Remittance)
		if remittance == "" {
			remittance = str(row.Notes)
		}
		typ := bankclass.Classify(bankclass.Input{Credit: credit, Code: str(row.Code), Description: str(row.Description),
			MCC: str(row.MCC), Counterparty: str(row.CounterpartyName), Remittance: remittance})
		items = append(items, bankclass.Item{ID: row.ID, AccountID: row.AccountID, Date: row.Date, Credit: credit,
			Amount: row.Price.Abs(), Currency: row.Currency, CounterpartyIBAN: str(row.CounterpartyIBAN), Type: typ})
	}
	results := bankclass.MatchTransfers(items, accountIBANs)

	updated := 0
	for _, row := range rows {
		res := results[row.ID]
		if res.Type == row.Type && res.PairedID == row.PairedID {
			continue
		}
		if _, err = tx.Exec(`UPDATE transactions SET transaction_type = $2, paired_transaction_id = $3, updated_at = NOW()
			WHERE id = $1 AND type_source = 'auto'`, row.ID, res.Type, res.PairedID); err != nil {
			return 0, err
		}
		updated++
	}
	return updated, tx.Commit()
}

// BankUsers implements BankRepository
func (r *PostgresBankRepository) BankUsers() ([]uuid.UUID, error) {
	users := []uuid.UUID{}
	err := r.conn.Select(&users, `SELECT DISTINCT t.user_id FROM transactions t JOIN accounts ac ON ac.id = t.account_id
		WHERE ac.type = 'bank' AND t.source = 'api'`)
	return users, err
}
