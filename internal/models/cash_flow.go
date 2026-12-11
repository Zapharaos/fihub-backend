package models

import (
	"time"

	"github.com/google/uuid"
)

// CashFlowFilter holds the parameters of the cash flow of the bank accounts
type CashFlowFilter struct {
	UserID    uuid.UUID
	AccountID uuid.UUID // uuid.Nil: every bank account
	From      time.Time
	To        time.Time
}

// CashFlowMonth is the cash flow of a month (or the totals); expenses are positive
type CashFlowMonth struct {
	Month    string `json:"month"`
	Income   string `json:"income"`
	Expenses string `json:"expenses"`
	Net      string `json:"net"`
	Interest string `json:"interest"`
	Fees     string `json:"fees"`
}

// CashFlowCounterparty is the total of a counterparty over the period
type CashFlowCounterparty struct {
	Name     string `json:"name"`
	Income   string `json:"income"`
	Expenses string `json:"expenses"`
	Count    int64  `json:"count"`
}

// CashFlow is the monthly cash flow of the bank accounts of a user (internal transfers excluded)
type CashFlow struct {
	Currency            string                 `json:"currency" example:"EUR"`
	AvailableCurrencies []string               `json:"available_currencies"`
	From                time.Time              `json:"from"`
	To                  time.Time              `json:"to"`
	Months              []CashFlowMonth        `json:"months"`
	Totals              CashFlowMonth          `json:"totals"`
	TopCounterparties   []CashFlowCounterparty `json:"top_counterparties"`
	// AccountCount is the number of bank accounts of the user (0: no bank account linked)
	AccountCount     int64 `json:"account_count"`
	Converted        bool  `json:"converted"`
	MissingRateCount int64 `json:"missing_rate_count"`
	TransferCount    int64 `json:"transfer_count"`
}
