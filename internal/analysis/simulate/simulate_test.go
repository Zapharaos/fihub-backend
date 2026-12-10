package simulate

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var today = time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)

func account(t models.AccountType, openedYearsAgo int) portfolio.Account {
	a := portfolio.Account{Type: t}
	if openedYearsAgo >= 0 {
		o := today.AddDate(-openedYearsAgo, 0, 0)
		a.OpenedAt = &o
	}
	return a
}

func TestFees(t *testing.T) {
	assert.Equal(t, 0.0, Fees{}.Estimate(0))
	assert.Equal(t, 1.0, Fees{}.Estimate(500))  // min
	assert.Equal(t, 2.0, Fees{}.Estimate(2000)) // 0.1 %
	assert.Equal(t, 5.0, Fees{Rate: 0.005, Min: 0}.Estimate(1000))
	assert.Equal(t, 0.0, Fees{Rate: 0, Min: 0.0}.Estimate(-1))
}

func TestSeniority(t *testing.T) {
	o := time.Date(2021, 12, 11, 0, 0, 0, 0, time.UTC)
	y, ok := seniority(portfolio.Account{OpenedAt: &o}, today)
	assert.True(t, ok)
	assert.Equal(t, 4, y, "one day before the anniversary")
	o = time.Date(2021, 12, 10, 23, 0, 0, 0, time.UTC)
	y, _ = seniority(portfolio.Account{OpenedAt: &o}, today)
	assert.Equal(t, 5, y, "anniversary day")
	_, ok = seniority(portfolio.Account{}, today)
	assert.False(t, ok)
}

func TestRegime(t *testing.T) {
	tests := []struct {
		name string
		acc  portfolio.Account
		want string
	}{
		{"cto", account(models.AccountTypeCTO, 1), RegimePFU},
		{"brokerage", account(models.AccountTypeBrokerage, -1), RegimePFU},
		{"exchange", account(models.AccountTypeExchange, -1), RegimePFU},
		{"pea young", account(models.AccountTypePEA, 3), RegimePEA},
		{"pea unknown opening", account(models.AccountTypePEA, -1), RegimePEA},
		{"pea old", account(models.AccountTypePEA, 5), RegimePEA5Y},
		{"pea-pme old", account(models.AccountTypePEAPME, 7), RegimePEA5Y},
		{"av young", account(models.AccountTypeAssuranceVie, 7), RegimeAssuranceVie},
		{"av old", account(models.AccountTypeAssuranceVie, 8), RegimeAssuranceVie8Y},
		{"per", account(models.AccountTypePER, 2), RegimePER},
		{"savings", account(models.AccountTypeSavings, 2), RegimeNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, Regime(tt.acc, today))
		})
	}
}

func TestTaxes(t *testing.T) {
	tests := []struct {
		name                     string
		acc                      portfolio.Account
		gain                     float64
		regime                   string
		incomeTax, social, total float64
		notes                    []string
	}{
		{"cto gain", account(models.AccountTypeCTO, 1), 500, RegimePFU, 64, 86, 150, []string{NotePFU, NoteEstimate}},
		{"cto loss", account(models.AccountTypeCTO, 1), -200, RegimePFU, 0, 0, 0, []string{NotePFU, NoteEstimate, NoteLossOffset}},
		{"cto zero", account(models.AccountTypeCTO, 1), 0, RegimePFU, 0, 0, 0, []string{NotePFU, NoteEstimate, NoteLossOffset}},
		{"pea < 5y", account(models.AccountTypePEA, 2), 1000, RegimePEA, 128, 172, 300, []string{NotePEAUnder5Y, NoteEstimate}},
		{"pea unknown", account(models.AccountTypePEA, -1), 1000, RegimePEA, 128, 172, 300,
			[]string{NotePEAUnder5Y, NoteOpenedAtUnknown, NoteEstimate}},
		{"pea >= 5y", account(models.AccountTypePEA, 6), 1000, RegimePEA5Y, 0, 172, 172, []string{NotePEAOver5Y, NoteEstimate}},
		{"pea >= 5y loss", account(models.AccountTypePEA, 6), -10, RegimePEA5Y, 0, 0, 0, []string{NotePEAOver5Y, NoteEstimate}},
		{"av < 8y", account(models.AccountTypeAssuranceVie, 3), 1000, RegimeAssuranceVie, 128, 172, 300, []string{NoteAVUnder8Y, NoteEstimate}},
		{"av >= 8y under allowance", account(models.AccountTypeAssuranceVie, 9), 4000, RegimeAssuranceVie8Y, 0, 688, 688, []string{NoteAVOver8Y, NoteEstimate}},
		{"av >= 8y over allowance", account(models.AccountTypeAssuranceVie, 9), 10000, RegimeAssuranceVie8Y, 405, 1720, 2125, []string{NoteAVOver8Y, NoteEstimate}},
		{"per", account(models.AccountTypePER, 3), 1000, RegimePER, 0, 0, 0, []string{NotePERLocked, NoteEstimate}},
		{"savings", account(models.AccountTypeSavings, 3), 1000, RegimeNone, 0, 0, 0, []string{NoteEstimate}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tax := Taxes(tt.acc, tt.gain, today)
			assert.Equal(t, tt.regime, tax.Regime)
			assert.InDelta(t, tt.incomeTax, tax.IncomeTax, 1e-9)
			assert.InDelta(t, tt.social, tax.SocialCharges, 1e-9)
			assert.InDelta(t, tt.total, tax.Total, 1e-9)
			assert.Equal(t, tt.notes, tax.NotesKeys)
			if tt.gain <= 0 {
				assert.Zero(t, tax.TaxableGain)
			}
		})
	}
}

func TestCostOf(t *testing.T) {
	assert.Equal(t, 0.0, CostOf(1000, 0, 1))
	assert.Equal(t, 0.0, CostOf(1000, 10, 0))
	assert.Equal(t, 1000.0, CostOf(1000, 10, 10))
	assert.Equal(t, 1000.0, CostOf(1000, 10, 12))
	assert.InDelta(t, 400.0, CostOf(1000, 10, 4), 1e-9)
}

func TestSimulate(t *testing.T) {
	cto := account(models.AccountTypeCTO, 1)
	tests := []struct {
		name    string
		in      Input
		want    Result
		wantErr error
	}{
		{
			name: "contract example: whole position in a CTO",
			in:   Input{Account: cto, Held: 10, CostBasis: 1000, Price: 150.2, PortfolioValue: 10000, Fees: Fees{Rate: 0, Min: 2}},
			want: Result{Quantity: 10, Proceeds: 1502, FeesEstimate: 2, CostBasis: 1000, RealizedPnl: 500,
				Tax:         Tax{Regime: RegimePFU, TaxableGain: 500, IncomeTax: 64, SocialCharges: 86, Total: 150, NotesKeys: []string{NotePFU, NoteEstimate}},
				NetProceeds: 1350, NewWeight: 0},
		},
		{
			name: "partial sale at PRU, new weight",
			in:   Input{Account: cto, Held: 10, CostBasis: 1000, Price: 200, Quantity: 4, PortfolioValue: 10000, Fees: Fees{Rate: 0, Min: 1}},
			// proceeds 800, cost 400, pnl 399, tax 119.7, remaining 1200 / (10000 − 1 − 119.7)
			want: Result{Quantity: 4, Proceeds: 800, FeesEstimate: 1, CostBasis: 400, RealizedPnl: 399,
				Tax:         Tax{Regime: RegimePFU, TaxableGain: 399, IncomeTax: 51.07, SocialCharges: 68.63, Total: 119.7, NotesKeys: []string{NotePFU, NoteEstimate}},
				NetProceeds: 679.3, NewWeight: 0.121466},
		},
		{
			name: "loss: no tax",
			in:   Input{Account: cto, Held: 5, CostBasis: 1000, Price: 100, PortfolioValue: 5000},
			want: Result{Quantity: 5, Proceeds: 500, FeesEstimate: 1, CostBasis: 1000, RealizedPnl: -501,
				Tax:         Tax{Regime: RegimePFU, NotesKeys: []string{NotePFU, NoteEstimate, NoteLossOffset}},
				NetProceeds: 499, NewWeight: 0},
		},
		{
			name: "pea over 5 years: social charges only",
			in:   Input{Account: account(models.AccountTypePEA, 6), Held: 10, CostBasis: 1000, Price: 200, PortfolioValue: 4000, Fees: Fees{Rate: 0, Min: 0.0001}},
			want: Result{Quantity: 10, Proceeds: 2000, FeesEstimate: 0, CostBasis: 1000, RealizedPnl: 1000,
				Tax:         Tax{Regime: RegimePEA5Y, TaxableGain: 1000, SocialCharges: 172, Total: 172, NotesKeys: []string{NotePEAOver5Y, NoteEstimate}},
				NetProceeds: 1828, NewWeight: 0},
		},
		{
			name: "crypto in a CTO",
			in:   Input{Account: cto, AssetType: models.AssetCrypto, Held: 1, CostBasis: 100, Price: 200, PortfolioValue: 200, Fees: Fees{Rate: 0, Min: 0.0001}},
			want: Result{Quantity: 1, Proceeds: 200, CostBasis: 100, RealizedPnl: 100,
				Tax:         Tax{Regime: RegimePFU, TaxableGain: 100, IncomeTax: 12.8, SocialCharges: 17.2, Total: 30, NotesKeys: []string{NotePFU, NoteEstimate, NoteCrypto}},
				NetProceeds: 170},
		},
		{name: "no position", in: Input{Account: cto, Held: 0, Price: 1}, wantErr: ErrNoPosition},
		{name: "oversell", in: Input{Account: cto, Held: 1, Price: 1, Quantity: 2}, wantErr: ErrInvalidQuantity},
		{name: "negative", in: Input{Account: cto, Held: 1, Price: 1, Quantity: -1}, wantErr: ErrInvalidQuantity},
		{name: "no price", in: Input{Account: cto, Held: 1}, wantErr: ErrPriceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.in.Today = today
			got, err := Simulate(tt.in)
			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
