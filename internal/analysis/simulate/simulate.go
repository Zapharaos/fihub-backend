// Package simulate estimates the outcome of a sale (POST /analysis/simulate-sale): proceeds, fee estimate, cost
// basis, realized pnl, French tax by account regime and the weight of the position after the sale.
//
// The cost basis follows internal/portfolio: the weighted average cost (PRU) of the position, so selling q out of
// Q units relieves CostBasis × q / Q (French "prix moyen pondéré d'acquisition" rule). All amounts are in the base
// currency; rates are fractions.
package simulate

import (
	"errors"
	"math"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
)

// Tax regimes (contract values of tax.regime)
const (
	RegimePFU            = "pfu"
	RegimePEA            = "pea"           // PEA / PEA-PME withdrawal before 5 years
	RegimePEA5Y          = "pea_closed_5y" // PEA / PEA-PME withdrawal after 5 years
	RegimeAssuranceVie   = "assurance_vie"
	RegimeAssuranceVie8Y = "assurance_vie_8y"
	RegimePER            = "per"
	RegimeNone           = "none"
)

// Notes keys (i18n, shared with the UI)
const (
	NotePFU             = "analysis.tax.pfu"
	NoteLossOffset      = "analysis.tax.loss_offset"
	NotePEAUnder5Y      = "analysis.tax.pea_under_5y" // includes: the withdrawal closes the plan
	NotePEAOver5Y       = "analysis.tax.pea_over_5y"
	NoteAVUnder8Y       = "analysis.tax.av_under_8y"
	NoteAVOver8Y        = "analysis.tax.av_over_8y" // includes the 4 600 € allowance
	NotePERLocked       = "analysis.tax.per_locked"
	NoteCrypto          = "analysis.tax.crypto"
	NoteEstimate        = "analysis.tax.estimate"
	NoteOpenedAtUnknown = "analysis.tax.opened_at_unknown"
)

// Rates and thresholds
const (
	IncomeTaxRate     = 0.128 // PFU income tax part
	SocialChargesRate = 0.172 // prélèvements sociaux
	AV8YIncomeTaxRate = 0.075 // life insurance after 8 years (premiums ≤ 150 k€)
	AV8YAllowance     = 4600.0
	DefaultFeeRate    = 0.001 // 0.1 %
	DefaultFeeMin     = 1.0
)

// Errors
var (
	ErrNoPosition       = errors.New("no-position")
	ErrInvalidQuantity  = errors.New("invalid-quantity")
	ErrPriceUnavailable = errors.New("price-unavailable")
)

// Fees is a broker fee schedule: max(Min, Rate × amount). The zero value means the defaults.
type Fees struct {
	Rate float64
	Min  float64
}

// Estimate returns the fee estimate of a trade amount (0 for a zero amount)
func (f Fees) Estimate(amount float64) float64 {
	if amount <= 0 {
		return 0
	}
	if f.Rate == 0 && f.Min == 0 {
		f = Fees{Rate: DefaultFeeRate, Min: DefaultFeeMin}
	}
	return round2(math.Max(f.Min, f.Rate*amount))
}

// Input describes a sale to simulate
type Input struct {
	Account portfolio.Account
	// AssetType adds the crypto-asset note (form 2086) to a PFU sale
	AssetType models.AssetType
	// Held is the quantity held, CostBasis the total cost basis of Held (PRU × Held), Price the unit market price
	Held      float64
	CostBasis float64
	Price     float64
	// Quantity to sell (0 = whole position)
	Quantity float64
	// PortfolioValue is the total value (positions + cash) of the scope used for the weights
	PortfolioValue float64
	Fees           Fees
	Today          time.Time
}

// Tax is the tax estimate of a sale (contract tax object)
type Tax struct {
	Regime        string   `json:"regime"`
	TaxableGain   float64  `json:"taxable_gain"`
	IncomeTax     float64  `json:"income_tax"`
	SocialCharges float64  `json:"social_charges"`
	Total         float64  `json:"total"`
	NotesKeys     []string `json:"notes_keys"`
}

// Result is the outcome of a simulated sale (contract response)
type Result struct {
	Quantity     float64 `json:"-"`
	Proceeds     float64 `json:"proceeds"`
	FeesEstimate float64 `json:"fees_estimate"`
	CostBasis    float64 `json:"cost_basis"`
	RealizedPnl  float64 `json:"realized_pnl"`
	Tax          Tax     `json:"tax"`
	NetProceeds  float64 `json:"net_proceeds"`
	NewWeight    float64 `json:"new_weight"`
}

// Simulate estimates a sale
func Simulate(in Input) (Result, error) {
	if in.Held <= 0 {
		return Result{}, ErrNoPosition
	}
	if in.Quantity < 0 || in.Quantity > in.Held*(1+1e-9) {
		return Result{}, ErrInvalidQuantity
	}
	if in.Price <= 0 {
		return Result{}, ErrPriceUnavailable
	}
	q := in.Quantity
	if q == 0 || q > in.Held {
		q = in.Held
	}
	proceeds := q * in.Price
	cost := CostOf(in.CostBasis, in.Held, q)
	fees := in.Fees.Estimate(proceeds)
	pnl := proceeds - fees - cost
	tax := Taxes(in.Account, pnl, in.Today)
	if in.AssetType == models.AssetCrypto && tax.Regime == RegimePFU {
		tax.NotesKeys = append(tax.NotesKeys, NoteCrypto)
	}

	res := Result{
		Quantity:     q,
		Proceeds:     round2(proceeds),
		FeesEstimate: fees,
		CostBasis:    round2(cost),
		RealizedPnl:  round2(pnl),
		Tax:          tax,
		NetProceeds:  round2(proceeds - fees - tax.Total),
	}
	// the proceeds stay in the portfolio as cash, the fees and the tax leave it
	remaining := (in.Held - q) * in.Price
	if total := in.PortfolioValue - fees - tax.Total; total > 0 {
		res.NewWeight = round6(remaining / total)
	}
	return res, nil
}

// CostOf returns the cost basis relieved by selling q out of held at the average cost (whole basis for the whole
// position, no rounding residue)
func CostOf(costBasis, held, q float64) float64 {
	if held <= 0 || q <= 0 {
		return 0
	}
	if q >= held {
		return costBasis
	}
	return costBasis * q / held
}

// Taxes estimates the tax on a realized gain (net of fees) withdrawn from an account
func Taxes(account portfolio.Account, gain float64, today time.Time) Tax {
	t := Tax{Regime: Regime(account, today), NotesKeys: []string{}}
	_, known := seniority(account, today)

	switch t.Regime {
	case RegimePFU:
		t.NotesKeys = append(t.NotesKeys, NotePFU)
	case RegimePEA:
		t.NotesKeys = append(t.NotesKeys, NotePEAUnder5Y)
	case RegimePEA5Y:
		t.NotesKeys = append(t.NotesKeys, NotePEAOver5Y)
	case RegimeAssuranceVie:
		t.NotesKeys = append(t.NotesKeys, NoteAVUnder8Y)
	case RegimeAssuranceVie8Y:
		t.NotesKeys = append(t.NotesKeys, NoteAVOver8Y)
	case RegimePER:
		t.NotesKeys = append(t.NotesKeys, NotePERLocked)
	}
	if !known && (isPEA(account.Type) || account.Type == models.AccountTypeAssuranceVie) {
		t.NotesKeys = append(t.NotesKeys, NoteOpenedAtUnknown)
	}
	t.NotesKeys = append(t.NotesKeys, NoteEstimate)

	if gain <= 0 {
		if t.Regime == RegimePFU {
			t.NotesKeys = append(t.NotesKeys, NoteLossOffset)
		}
		return t
	}

	switch t.Regime {
	case RegimePFU, RegimePEA, RegimeAssuranceVie:
		t.TaxableGain = gain
		t.IncomeTax = round2(gain * IncomeTaxRate)
		t.SocialCharges = round2(gain * SocialChargesRate)
	case RegimePEA5Y:
		t.TaxableGain = gain
		t.SocialCharges = round2(gain * SocialChargesRate)
	case RegimeAssuranceVie8Y:
		t.TaxableGain = gain
		t.IncomeTax = round2(math.Max(0, gain-AV8YAllowance) * AV8YIncomeTaxRate)
		t.SocialCharges = round2(gain * SocialChargesRate)
	}
	t.TaxableGain = round2(t.TaxableGain)
	t.Total = round2(t.IncomeTax + t.SocialCharges)
	return t
}

// Regime returns the tax regime of a withdrawal from an account
func Regime(account portfolio.Account, today time.Time) string {
	years, known := seniority(account, today)
	switch account.Type {
	case models.AccountTypePEA, models.AccountTypePEAPME:
		if known && years >= 5 {
			return RegimePEA5Y
		}
		return RegimePEA
	case models.AccountTypeAssuranceVie:
		if known && years >= 8 {
			return RegimeAssuranceVie8Y
		}
		return RegimeAssuranceVie
	case models.AccountTypePER:
		return RegimePER
	case models.AccountTypeSavings, models.AccountTypeBank:
		return RegimeNone
	default: // cto, brokerage, exchange, wallet, other
		return RegimePFU
	}
}

// IsWrapper indicates whether trades inside the account are tax-free as long as nothing is withdrawn
// (PEA, PEA-PME, life insurance arbitrage, PER)
func IsWrapper(t models.AccountType) bool {
	return isPEA(t) || t == models.AccountTypeAssuranceVie || t == models.AccountTypePER
}

func isPEA(t models.AccountType) bool {
	return t == models.AccountTypePEA || t == models.AccountTypePEAPME
}

// seniority returns the number of full years since the opening of the account
func seniority(account portfolio.Account, today time.Time) (int, bool) {
	if account.OpenedAt == nil {
		return 0, false
	}
	opened, day := portfolio.Day(*account.OpenedAt), portfolio.Day(today)
	years := day.Year() - opened.Year()
	if opened.AddDate(years, 0, 0).After(day) {
		years--
	}
	return years, true
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round6(v float64) float64 { return math.Round(v*1e6) / 1e6 }
