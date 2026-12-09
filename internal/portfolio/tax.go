package portfolio

import (
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// The tax helpers are an aid to fill the French forms, not tax advice. Their amounts are expected in EUR: run the
// engine with Base "EUR" (every amount converted at the rate of the day of the operation).

// CryptoExemptionThreshold is the yearly total of crypto-asset disposals under which the gains are exempt (EUR)
var CryptoExemptionThreshold = decimal.NewFromInt(305)

// CryptoDisposal is a taxable disposal of crypto-assets against fiat money (form 2086, global portfolio method)
type CryptoDisposal struct {
	Disposal
	// PortfolioValue is the global value of the crypto-asset portfolio at the disposal (line 212); it is raised
	// to the proceeds when the valuation is lower (missing prices), see ValueAdjusted
	PortfolioValue decimal.Decimal
	ValueAdjusted  bool
	// AcquisitionTotal is the total acquisition price of the portfolio (line 218) and ImputedBefore the fractions of
	// it already imputed on the previous disposals (line 219); NetAcquisition = AcquisitionTotal − ImputedBefore (220)
	AcquisitionTotal decimal.Decimal
	ImputedBefore    decimal.Decimal
	NetAcquisition   decimal.Decimal
	// Fraction is the share of the net acquisition price imputed on this disposal: NetAcquisition × Proceeds / PortfolioValue
	Fraction decimal.Decimal
	// Gain is the gain (loss when negative): (Proceeds − Fees) − Fraction
	Gain decimal.Decimal
}

// Crypto2086 is the yearly summary of form 2086
type Crypto2086 struct {
	Year      int
	Disposals []CryptoDisposal
	// CryptoExchanges is the number of crypto-to-crypto disposals of the year (not taxable)
	CryptoExchanges int
	TotalProceeds   decimal.Decimal
	TotalFees       decimal.Decimal
	TotalGain       decimal.Decimal
	// Exempt is true when the total proceeds of the year do not exceed 305 €
	Exempt bool
}

// Crypto2086Report computes form 2086 for a year with the global portfolio method (art. 150 VH bis CGI):
//
//	PV = (C − fees) − A_net × C / V
//
// where C is the gross proceeds of the disposal, V the global value of the crypto-asset portfolio at the disposal,
// and A_net the total acquisition price of the portfolio (purchases in fiat money, fees included) minus the
// fractions already imputed on the previous disposals. Every disposal since the first one is replayed so that the
// imputed fractions of the previous years are known.
//   - Only the disposals against fiat money are taxable: crypto-to-crypto exchanges change neither A nor the
//     imputed fractions (they are counted in CryptoExchanges).
//   - Only the purchases paid in fiat money (and incoming transfers with a declared fiat price) increase A;
//     staking rewards and airdrops have no acquisition price.
//
// isCrypto selects the crypto-assets.
func Crypto2086Report(year int, disposals []Disposal, acquisitions []Acquisition, isCrypto func(assetID uuid.UUID) bool) Crypto2086 {
	type event struct {
		date        time.Time
		acquisition *Acquisition
		disposal    *Disposal
	}
	var events []event
	for i := range acquisitions {
		a := &acquisitions[i]
		if isCrypto(a.AssetID) && IsFiat(a.Currency) {
			events = append(events, event{date: Day(a.Date), acquisition: a})
		}
	}
	for i := range disposals {
		d := &disposals[i]
		if isCrypto(d.AssetID) {
			events = append(events, event{date: Day(d.Date), disposal: d})
		}
	}
	// acquisitions of a day before its disposals
	sort.SliceStable(events, func(i, j int) bool {
		if !events[i].date.Equal(events[j].date) {
			return events[i].date.Before(events[j].date)
		}
		return events[i].acquisition != nil && events[j].acquisition == nil
	})

	report := Crypto2086{Year: year, Disposals: []CryptoDisposal{}}
	total, imputed := decimal.Zero, decimal.Zero
	for _, ev := range events {
		if ev.date.Year() > year {
			break
		}
		if ev.acquisition != nil {
			total = total.Add(ev.acquisition.Amount)
			continue
		}
		d := *ev.disposal
		if !IsFiat(d.Currency) {
			if ev.date.Year() == year {
				report.CryptoExchanges++
			}
			continue
		}
		if !d.Proceeds.IsPositive() {
			continue
		}
		cd := CryptoDisposal{Disposal: d, PortfolioValue: d.CryptoPortfolioValue, AcquisitionTotal: total, ImputedBefore: imputed}
		if cd.PortfolioValue.LessThan(d.Proceeds) {
			cd.PortfolioValue, cd.ValueAdjusted = d.Proceeds, true
		}
		cd.NetAcquisition = decimal.Max(decimal.Zero, total.Sub(imputed))
		cd.Fraction = cd.NetAcquisition.Mul(d.Proceeds).Div(cd.PortfolioValue)
		cd.Gain = d.Proceeds.Sub(d.Fees).Sub(cd.Fraction)
		imputed = imputed.Add(cd.Fraction)
		if ev.date.Year() == year {
			report.Disposals = append(report.Disposals, cd)
			report.TotalProceeds = report.TotalProceeds.Add(d.Proceeds)
			report.TotalFees = report.TotalFees.Add(d.Fees)
			report.TotalGain = report.TotalGain.Add(cd.Gain)
		}
	}
	report.Exempt = report.TotalProceeds.LessThanOrEqual(CryptoExemptionThreshold)
	return report
}

// Securities2074 is the yearly summary of the securities held in an ordinary securities account (CTO, form 2074)
type Securities2074 struct {
	Year      int
	Disposals []Disposal
	Proceeds  decimal.Decimal
	Gains     decimal.Decimal // sum of the positive results
	Losses    decimal.Decimal // sum of the negative results (positive amount)
	Net       decimal.Decimal // Gains − Losses
	Dividends decimal.Decimal // gross dividends
	Interest  decimal.Decimal
}

// Securities2074Report lists the disposals of the year selected by include with their result at the PRU
// (proceeds − fees − quantity × PRU, see Run) and sums the gross dividends and interest of the year.
func Securities2074Report(year int, disposals []Disposal, incomes []IncomeEvent, include func(accountID, assetID uuid.UUID) bool) Securities2074 {
	report := Securities2074{Year: year, Disposals: []Disposal{}}
	for _, d := range disposals {
		if d.Date.Year() != year || !include(d.AccountID, d.AssetID) {
			continue
		}
		report.Disposals = append(report.Disposals, d)
		report.Proceeds = report.Proceeds.Add(d.Proceeds)
		if d.Realized.IsPositive() {
			report.Gains = report.Gains.Add(d.Realized)
		} else {
			report.Losses = report.Losses.Sub(d.Realized)
		}
	}
	for _, in := range incomes {
		if in.Date.Year() != year || !include(in.AccountID, in.AssetID) {
			continue
		}
		switch in.Type {
		case models.DIVIDEND:
			report.Dividends = report.Dividends.Add(in.Amount)
		case models.INTEREST:
			report.Interest = report.Interest.Add(in.Amount)
		}
	}
	report.Net = report.Gains.Sub(report.Losses)
	return report
}

// Deposit ceilings (EUR)
var (
	// PEACeiling is the deposit ceiling of a PEA
	PEACeiling = decimal.NewFromInt(150000)
	// PEAPMECeiling is the deposit ceiling of a PEA-PME (shared with the PEA: 225 000 € in total)
	PEAPMECeiling = decimal.NewFromInt(225000)
)

// WrapperInfo is the information displayed for a tax wrapper (outside the yearly tax computation)
type WrapperInfo struct {
	AccountID uuid.UUID
	Name      string
	Type      models.AccountType
	OpenedAt  *time.Time
	// MilestoneDate is the date of the tax milestone: 5 years for a PEA / PEA-PME, 8 years for a life insurance
	MilestoneYears   int
	MilestoneDate    *time.Time
	MilestoneReached bool
	// Deposits and Withdrawals are the external flows since the opening (EUR)
	Deposits    decimal.Decimal
	Withdrawals decimal.Decimal
	// Ceiling is the deposit ceiling (PEA, PEA-PME), Remaining = Ceiling − Deposits (never negative)
	Ceiling   *decimal.Decimal
	Remaining *decimal.Decimal
}

// WrapperReport returns the information of the PEA, PEA-PME, life insurance and PER accounts
func WrapperReport(accounts []Account, flows map[uuid.UUID]FlowTotals, today time.Time) []WrapperInfo {
	out := []WrapperInfo{}
	for _, a := range accounts {
		info := WrapperInfo{AccountID: a.ID, Name: a.Name, Type: a.Type, OpenedAt: a.OpenedAt}
		switch a.Type {
		case models.AccountTypePEA:
			c := PEACeiling
			info.MilestoneYears, info.Ceiling = 5, &c
		case models.AccountTypePEAPME:
			c := PEAPMECeiling
			info.MilestoneYears, info.Ceiling = 5, &c
		case models.AccountTypeAssuranceVie:
			info.MilestoneYears = 8
		case models.AccountTypePER:
		default:
			continue
		}
		f := flows[a.ID]
		info.Deposits, info.Withdrawals = f.Inflows, f.Outflows
		if a.OpenedAt != nil && info.MilestoneYears > 0 {
			m := Day(*a.OpenedAt).AddDate(info.MilestoneYears, 0, 0)
			info.MilestoneDate = &m
			info.MilestoneReached = !Day(today).Before(m)
		}
		if info.Ceiling != nil {
			remaining := decimal.Max(decimal.Zero, info.Ceiling.Sub(info.Deposits))
			info.Remaining = &remaining
		}
		out = append(out, info)
	}
	return out
}
