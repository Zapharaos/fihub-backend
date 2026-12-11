// Package enablebanking is a client of the Enable Banking API (PSD2 aggregator).
//
// fihub works in "bring your own key" mode: every user registers their own Enable Banking application
// (application id + RSA private key). Requests are authenticated with a short lived RS256 JWT signed with
// that key. The private key must never be logged, returned or put in errors.
package enablebanking

import (
	"errors"
	"strconv"
	"time"
)

// DefaultBaseURL is the base URL of the Enable Banking API (sandbox and production applications share it)
const DefaultBaseURL = "https://api.enablebanking.com"

var (
	// ErrSessionExpired is returned when the session (consent) is expired, revoked or unknown
	ErrSessionExpired = errors.New("bank-session-expired")
	// ErrInvalidCredentials is returned when the application id or private key is refused
	ErrInvalidCredentials = errors.New("bank-credentials-invalid")
	// ErrInvalidPrivateKey is returned when the private key cannot be parsed (PEM, PKCS#1 or PKCS#8 RSA)
	ErrInvalidPrivateKey = errors.New("bank-private-key-invalid")
)

// APIError is an unexpected error response of the API
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return "enablebanking: " + e.Code + ": " + e.Message
	}
	return "enablebanking: unexpected status " + strconv.Itoa(e.Status)
}

// Application describes the application of the credentials (GET /application)
type Application struct {
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	KID          string   `json:"kid"`
	Environment  string   `json:"environment"`
	RedirectURLs []string `json:"redirect_urls"`
	Active       bool     `json:"active"`
}

// ASPSP is a bank (Account Servicing Payment Service Provider)
type ASPSP struct {
	Name    string `json:"name"`
	Country string `json:"country"`
	Logo    string `json:"logo"`
	BIC     string `json:"bic"`
	Beta    bool   `json:"beta"`
	// MaximumConsentValidity is the longest consent accepted by the bank, in seconds
	MaximumConsentValidity int64    `json:"maximum_consent_validity"`
	PSUTypes               []string `json:"psu_types"`
}

// ASPSPRef identifies a bank in the requests
type ASPSPRef struct {
	Name    string `json:"name"`
	Country string `json:"country"`
}

// Access describes the validity of a consent
type Access struct {
	ValidUntil time.Time `json:"valid_until"`
}

// AuthRequest starts an authorization (POST /auth)
type AuthRequest struct {
	Access      Access   `json:"access"`
	ASPSP       ASPSPRef `json:"aspsp"`
	State       string   `json:"state"`
	RedirectURL string   `json:"redirect_url"`
	PSUType     string   `json:"psu_type,omitempty"`
}

// AuthResponse holds the URL of the bank where the user authorizes the access
type AuthResponse struct {
	URL             string `json:"url"`
	AuthorizationID string `json:"authorization_id"`
}

// AccountIdentification holds the identifiers of an account
type AccountIdentification struct {
	IBAN string `json:"iban"`
}

// Account is an account authorized in a session
type Account struct {
	UID             string                `json:"uid"`
	AccountID       AccountIdentification `json:"account_id"`
	Name            string                `json:"name"`
	Details         string                `json:"details"`
	Product         string                `json:"product"`
	Currency        string                `json:"currency"`
	CashAccountType string                `json:"cash_account_type"`
}

// Session is the result of the authorization (POST /sessions)
type Session struct {
	SessionID string    `json:"session_id"`
	Accounts  []Account `json:"accounts"`
	ASPSP     ASPSPRef  `json:"aspsp"`
	Access    Access    `json:"access"`
}

// SessionStatus is the state of a session (GET /sessions/{id})
type SessionStatus struct {
	Status   string   `json:"status"`
	Accounts []string `json:"accounts"`
	Access   Access   `json:"access"`
}

// AmountType is an amount with its currency (the amount is a decimal string)
type AmountType struct {
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

// Party is a creditor or a debtor
type Party struct {
	Name string `json:"name"`
}

// Transaction is a transaction of an account
type Transaction struct {
	EntryReference        string                 `json:"entry_reference"`
	TransactionID         string                 `json:"transaction_id"`
	TransactionAmount     AmountType             `json:"transaction_amount"`
	CreditDebitIndicator  string                 `json:"credit_debit_indicator"` // CRDT | DBIT
	Status                string                 `json:"status"`                 // BOOK | PDNG | ...
	BookingDate           string                 `json:"booking_date"`
	ValueDate             string                 `json:"value_date"`
	TransactionDate       string                 `json:"transaction_date"`
	RemittanceInformation []string               `json:"remittance_information"`
	Creditor              *Party                 `json:"creditor"`
	CreditorAccount       *AccountIdentification `json:"creditor_account"`
	Debtor                *Party                 `json:"debtor"`
	DebtorAccount         *AccountIdentification `json:"debtor_account"`
	// BankTransactionCode is the ISO 20022 bank transaction code (domain / family / sub-family) or a proprietary code
	BankTransactionCode  *BankTransactionCode `json:"bank_transaction_code"`
	MerchantCategoryCode string               `json:"merchant_category_code"`
	Note                 string               `json:"note"`
}

// BankTransactionCode is the bank transaction code of a transaction (e.g. code "PMNT", sub_code "RCDT-ESCT")
type BankTransactionCode struct {
	Description string `json:"description"`
	Code        string `json:"code"`
	SubCode     string `json:"sub_code"`
}

// Balance is a balance of an account
type Balance struct {
	Name          string     `json:"name"`
	BalanceAmount AmountType `json:"balance_amount"`
	BalanceType   string     `json:"balance_type"` // CLBD, ITAV, XPCD, ...
	ReferenceDate string     `json:"reference_date"`
}
